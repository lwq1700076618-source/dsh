package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const agentVersion = "2.0.0"

type Config struct {
	Topic    string `json:"topic"`
	Key      string `json:"key"`
	BaseURL  string `json:"base_url"`
	LogFile  string `json:"log_file"`
	LockFile string `json:"lock_file"`
	SeenFile string `json:"seen_file"`
	Shell    string `json:"shell"`
	PathEnv  string `json:"path_env"`
}

func defaultConfigPath() string {
	if p := os.Getenv("DSH_AGENT_CONFIG"); p != "" {
		return p
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		// module layout: <moddir>/bin/dsh-agent, config at <moddir>/config.json
		p := filepath.Join(dir, "..", "config.json")
		if _, err := os.Stat(p); err == nil {
			return p
		}
		p = filepath.Join(dir, "config.json")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "/data/adb/modules/dsh-phone-agent/config.json"
}

func loadConfig() (Config, string, error) {
	path := defaultConfigPath()
	cfg := Config{
		BaseURL:  "https://ntfy.sh",
		LogFile:  "/data/local/tmp/dsh-agent.log",
		LockFile: "/data/local/tmp/dsh-agent.lock",
		SeenFile: "/data/local/tmp/dsh-agent.seen",
		Shell:    "/system/bin/sh",
		PathEnv:  "/system/bin:/system/xbin:/sbin:/data/adb/ksu/bin",
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, path, fmt.Errorf("read config: %w", err)
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, path, fmt.Errorf("parse config: %w", err)
	}
	cfg.Topic = strings.TrimSpace(cfg.Topic)
	cfg.Key = strings.TrimSpace(cfg.Key)
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://ntfy.sh"
	}
	if cfg.Topic == "" || cfg.Key == "" || strings.Contains(cfg.Topic, "YOUR_") || strings.Contains(cfg.Key, "YOUR_") {
		return cfg, path, errors.New("config still has placeholders or is empty (edit config.json)")
	}
	if cfg.LogFile == "" {
		cfg.LogFile = "/data/local/tmp/dsh-agent.log"
	}
	if cfg.LockFile == "" {
		cfg.LockFile = "/data/local/tmp/dsh-agent.lock"
	}
	if cfg.SeenFile == "" {
		cfg.SeenFile = "/data/local/tmp/dsh-agent.seen"
	}
	if cfg.Shell == "" {
		cfg.Shell = "/system/bin/sh"
	}
	if cfg.PathEnv == "" {
		cfg.PathEnv = "/system/bin:/system/xbin:/sbin:/data/adb/ksu/bin"
	}
	return cfg, path, nil
}

type Agent struct {
	cfg      Config
	log      *Logger
	res      *Resolver
	client   *http.Client
	pool     *x509.CertPool
	seen     *SeenStore
}

func newAgent(cfg Config, log *Logger) *Agent {
	pool := rootPool()
	res := newResolver(log, pool)
	return &Agent{
		cfg:    cfg,
		log:    log,
		res:    res,
		client: newHTTPClient(res, pool),
		pool:   pool,
		seen:   newSeenStore(cfg.SeenFile),
	}
}

func main() {
	cfg, cfgPath, err := loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[dsh-agent] config error (%s): %v\n", cfgPath, err)
		os.Exit(1)
	}
	log := newLogger(cfg.LogFile)
	defer log.Close()
	log.Printf("standalone agent v%s starting (pid %d, config %s)", agentVersion, os.Getpid(), cfgPath)

	unlock, err := acquireInstanceLock(cfg.LockFile)
	if err != nil {
		log.Printf("another instance is already running (lock %s): %v", cfg.LockFile, err)
		return
	}
	defer unlock()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	a := newAgent(cfg, log)
	a.run(ctx)
	log.Printf("agent stopped")
}

func (a *Agent) run(ctx context.Context) {
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		connected, err := a.streamCommands(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			a.log.Printf("stream ended: %v", err)
		} else {
			a.log.Printf("stream closed")
		}
		if connected {
			backoff = 2 * time.Second
		} else if backoff < 15*time.Second {
			backoff += 2 * time.Second
		}
		a.log.Printf("reconnect in %s", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
	}
}

type ntfyEvent struct {
	ID         string          `json:"id"`
	Event      string          `json:"event"`
	Topic      string          `json:"topic"`
	Message    string          `json:"message"`
	Attachment *ntfyAttachment `json:"attachment"`
}

type ntfyAttachment struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Size int64  `json:"size"`
}

func (a *Agent) streamCommands(ctx context.Context) (bool, error) {
	u := a.cfg.BaseURL + "/" + a.cfg.Topic + "-cmd/json"
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("User-Agent", "dsh-agent/"+agentVersion)
	req.Header.Set("Accept", "application/x-ndjson, application/json")
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := a.client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return false, fmt.Errorf("ntfy status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	a.log.Printf("connected to ntfy, listening for commands")
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev ntfyEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if ev.Event != "message" || ev.Message == "" {
			continue
		}
		a.handleRaw(ev.Message)
	}
	if err := sc.Err(); err != nil {
		return true, err
	}
	return true, nil
}

type outerMsg struct {
	P   string `json:"p"`
	Sig string `json:"sig"`
	ID  string `json:"id"`
}

type innerMsg struct {
	ID   string         `json:"id"`
	Tool string         `json:"tool"`
	Args map[string]any `json:"args"`
	TS   int64          `json:"ts"`
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return fmt.Sprintf("%x", h)
}

func (a *Agent) handleRaw(raw string) {
	var outer outerMsg
	if err := json.Unmarshal([]byte(raw), &outer); err != nil || outer.P == "" || outer.Sig == "" {
		a.log.Printf("drop malformed command envelope")
		return
	}
	expect := sha256Hex(outer.P + a.cfg.Key)
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(outer.Sig)), []byte(expect)) != 1 {
		a.log.Printf("signature mismatch, dropped")
		return
	}
	payload, err := base64.StdEncoding.DecodeString(outer.P)
	if err != nil {
		a.log.Printf("bad base64 payload: %v", err)
		return
	}
	var inner innerMsg
	if err := json.Unmarshal(payload, &inner); err != nil {
		a.log.Printf("bad command json: %v", err)
		return
	}
	if inner.ID == "" {
		inner.ID = outer.ID
	}
	if inner.ID == "" {
		a.log.Printf("command has no id, dropped")
		return
	}
	if outer.ID != "" && inner.ID != outer.ID {
		a.log.Printf("outer/inner id mismatch, using inner %s", inner.ID)
	}
	if a.seen.Has(inner.ID) {
		a.log.Printf("duplicate command %s ignored", inner.ID)
		return
	}
	a.seen.Add(inner.ID)

	now := time.Now().Unix()
	if inner.TS > 0 && now-inner.TS > 300 {
		a.log.Printf("command %s expired (ts=%d now=%d)", inner.ID, inner.TS, now)
		a.postText(inner.ID + "|EXPIRED")
		return
	}

	a.log.Printf("command %s tool=%s", inner.ID, inner.Tool)
	start := time.Now()
	out := a.execTool(inner)
	outForLog := out
	if rs := []rune(outForLog); len(rs) > 60 {
		outForLog = string(rs[:60])
	}
	a.log.Printf("result %s -> %s (%s)", inner.ID, strings.ReplaceAll(outForLog, "\n", " "), time.Since(start).Round(time.Millisecond))
	a.postText(inner.ID + "|" + out)
}

func (a *Agent) postText(msg string) bool {
	u := a.cfg.BaseURL + "/" + a.cfg.Topic + "-res"
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		cctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		req, err := http.NewRequestWithContext(cctx, http.MethodPost, u, strings.NewReader(msg))
		if err == nil {
			req.Header.Set("Content-Type", "text/plain; charset=utf-8")
			req.Header.Set("User-Agent", "dsh-agent/"+agentVersion)
			var resp *http.Response
			resp, err = a.client.Do(req)
			if err == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					cancel()
					return true
				}
				err = fmt.Errorf("status %d", resp.StatusCode)
			}
		}
		cancel()
		lastErr = err
		time.Sleep(time.Second)
	}
	a.log.Printf("REPLY_FAIL (%s)", lastErr)
	return false
}

func (a *Agent) uploadFile(path, filename, message string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	u := a.cfg.BaseURL + "/" + a.cfg.Topic + "-res"
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		cctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		req, err := http.NewRequestWithContext(cctx, http.MethodPut, u, bytes.NewReader(data))
		if err == nil {
			req.Header.Set("Filename", filename)
			req.Header.Set("Message", message)
			req.Header.Set("Content-Type", "application/octet-stream")
			req.Header.Set("User-Agent", "dsh-agent/"+agentVersion)
			var resp *http.Response
			resp, err = a.client.Do(req)
			if err == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					cancel()
					return nil
				}
				err = fmt.Errorf("status %d", resp.StatusCode)
			}
		}
		cancel()
		lastErr = err
		time.Sleep(time.Second)
	}
	return lastErr
}

// SeenStore keeps recent command ids so ntfy replays/reconnects never execute
// a command twice. It persists to a small file across process restarts.
type SeenStore struct {
	mu    sync.Mutex
	path  string
	seen  map[string]struct{}
	order []string
	limit int
}

func newSeenStore(path string) *SeenStore {
	s := &SeenStore{path: path, seen: make(map[string]struct{}), limit: 500}
	if path != "" {
		if data, err := os.ReadFile(path); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				id := strings.TrimSpace(line)
				if id == "" {
					continue
				}
				if _, ok := s.seen[id]; !ok {
					s.seen[id] = struct{}{}
					s.order = append(s.order, id)
				}
			}
			s.trimLocked()
		}
	}
	return s
}

func (s *SeenStore) Has(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.seen[id]
	return ok
}

func (s *SeenStore) Add(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.seen[id]; ok {
		return
	}
	s.seen[id] = struct{}{}
	s.order = append(s.order, id)
	s.trimLocked()
	if s.path == "" {
		return
	}
	data := []byte(strings.Join(s.order, "\n") + "\n")
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err == nil {
		_ = os.Rename(tmp, s.path)
	}
}

func (s *SeenStore) trimLocked() {
	if len(s.order) <= s.limit {
		return
	}
	drop := len(s.order) - s.limit
	for _, id := range s.order[:drop] {
		delete(s.seen, id)
	}
	s.order = append([]string(nil), s.order[drop:]...)
}

func argStr(args map[string]any, keys ...string) string {
	for _, k := range keys {
		v, ok := args[k]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case string:
			return t
		case float64:
			if t == float64(int64(t)) {
				return strconv.FormatInt(int64(t), 10)
			}
			return strconv.FormatFloat(t, 'f', -1, 64)
		case bool:
			return strconv.FormatBool(t)
		default:
			return fmt.Sprint(t)
		}
	}
	return ""
}
