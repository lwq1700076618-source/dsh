package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Resolver resolves the ntfy hostname without relying on Termux or on
// /etc/resolv.conf, which Android does not maintain for normal processes.
//
// Order:
//  1. AliDNS DoH sent to 223.5.5.5 / 223.6.6.6 (direct IP, cert checked against
//     dns.alidns.com using our embedded CA bundle) -- works on mobile data and
//     does not depend on /etc/resolv.conf (Android does not maintain it)
//  2. Go's system resolver (works on desktop; useful where AliDNS is blocked)
//  3. /system/bin/ping (uses Android's own resolver) as a last resort
type Resolver struct {
	log      *Logger
	pool     *x509.CertPool
	dialer   *net.Dialer
	forceDOH bool

	mu    sync.Mutex
	cache map[string]cachedIPs
}

type cachedIPs struct {
	ips     []net.IP
	expires time.Time
}

func newResolver(log *Logger, pool *x509.CertPool) *Resolver {
	return &Resolver{
		log:      log,
		pool:     pool,
		dialer:   &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second},
		forceDOH: os.Getenv("DSH_AGENT_FORCE_DOH") == "1",
		cache:    make(map[string]cachedIPs),
	}
}

func (r *Resolver) invalidate(host string) {
	r.mu.Lock()
	delete(r.cache, host)
	r.mu.Unlock()
}

func (r *Resolver) Lookup(ctx context.Context, host string) ([]net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	r.mu.Lock()
	if c, ok := r.cache[host]; ok && time.Now().Before(c.expires) {
		ips := append([]net.IP(nil), c.ips...)
		r.mu.Unlock()
		return ips, nil
	}
	r.mu.Unlock()

	var ips []net.IP
	var source string

	if got, err := r.dohLookup(ctx, host); err == nil && len(got) > 0 {
		ips, source = got, "alidns-doh"
	} else if err != nil {
		r.log.Printf("doh lookup %s failed: %v", host, err)
	}
	if len(ips) == 0 {
		if !r.forceDOH {
			if got, err := r.systemLookup(ctx, host); err == nil && len(got) > 0 {
				ips, source = got, "system"
			}
		}
	}
	if len(ips) == 0 && !r.forceDOH {
		if got, err := r.pingLookup(ctx, host); err == nil && len(got) > 0 {
			ips, source = got, "system-ping"
		}
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("could not resolve %s", host)
	}
	r.mu.Lock()
	r.cache[host] = cachedIPs{ips: append([]net.IP(nil), ips...), expires: time.Now().Add(5 * time.Minute)}
	r.mu.Unlock()
	r.log.Printf("resolve %s -> %v (%s)", host, ips, source)
	return ips, nil
}

func (r *Resolver) systemLookup(ctx context.Context, host string) ([]net.IP, error) {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(cctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, a.IP)
	}
	return out, nil
}

type dohAnswer struct {
	Status int `json:"Status"`
	Answer []struct {
		Type int    `json:"type"`
		Data string `json:"data"`
	} `json:"Answer"`
}

// dohLookup sends a DNS-over-HTTPS query to AliDNS. We connect to a fixed IP
// and verify the certificate for dns.alidns.com, so no bootstrap DNS is needed.
func (r *Resolver) dohLookup(ctx context.Context, host string) ([]net.IP, error) {
	var all []net.IP
	var lastErr error
	for _, qtype := range []string{"A", "AAAA"} {
		for _, endpointIP := range []string{"223.5.5.5", "223.6.6.6"} {
			ips, err := r.dohQuery(ctx, endpointIP, host, qtype)
			if err != nil {
				lastErr = err
				continue
			}
			all = append(all, ips...)
		}
		if len(all) > 0 {
			break
		}
	}
	if len(all) == 0 {
		if lastErr == nil {
			lastErr = fmt.Errorf("no DNS answer for %s", host)
		}
		return nil, lastErr
	}
	return all, nil
}

func (r *Resolver) dohQuery(ctx context.Context, endpointIP, host, qtype string) ([]net.IP, error) {
	target := endpointIP
	tr := &http.Transport{
		DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			return r.dialer.DialContext(dctx, "tcp", net.JoinHostPort(target, "443"))
		},
		TLSClientConfig:       &tls.Config{RootCAs: r.pool, MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2:     false,
		ResponseHeaderTimeout: 5 * time.Second,
		Proxy:                 nil,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 6 * time.Second}
	u := "https://dns.alidns.com/resolve?name=" + url.QueryEscape(host) + "&type=" + qtype
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/dns-json")
	req.Header.Set("User-Agent", "dsh-agent/2")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("doh %s status %d", endpointIP, resp.StatusCode)
	}
	var ans dohAnswer
	if err := json.Unmarshal(body, &ans); err != nil {
		return nil, fmt.Errorf("doh %s bad json: %w", endpointIP, err)
	}
	var out []net.IP
	for _, a := range ans.Answer {
		if (qtype == "A" && a.Type != 1) || (qtype == "AAAA" && a.Type != 28) {
			continue
		}
		if ip := net.ParseIP(strings.TrimSpace(a.Data)); ip != nil {
			out = append(out, ip)
		}
	}
	return out, nil
}

var pingAddrRe = regexp.MustCompile(`\(([0-9a-fA-F:.]+)\)`)

func (r *Resolver) pingLookup(ctx context.Context, host string) ([]net.IP, error) {
	for _, bin := range []string{"/system/bin/ping", "/system/bin/ping6"} {
		if _, err := os.Stat(bin); err != nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		cmd := exec.CommandContext(cctx, bin, "-c", "1", "-W", "2", host)
		out, _ := cmd.CombinedOutput()
		cancel()
		m := pingAddrRe.FindSubmatch(out)
		if len(m) == 2 {
			if ip := net.ParseIP(string(m[1])); ip != nil {
				return []net.IP{ip}, nil
			}
		}
	}
	return nil, fmt.Errorf("ping lookup unavailable")
}

// DialContext resolves hostnames through r.Lookup and dials the first IP.
// This is plugged into the HTTP transport used for ntfy and for DoH.
func (r *Resolver) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); ip != nil {
		return r.dialer.DialContext(ctx, network, addr)
	}
	ips, err := r.Lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for _, ip := range ips {
		nw := "tcp4"
		if ip.To4() == nil {
			nw = "tcp6"
		}
		conn, err := r.dialer.DialContext(ctx, nw, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	r.invalidate(host)
	if lastErr == nil {
		lastErr = fmt.Errorf("no usable address for %s", host)
	}
	return nil, lastErr
}

func newHTTPClient(r *Resolver, pool *x509.CertPool) *http.Client {
	tr := &http.Transport{
		DialContext:           r.DialContext,
		TLSClientConfig:       &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2:     false,
		ResponseHeaderTimeout: 20 * time.Second,
		IdleConnTimeout:       60 * time.Second,
		DisableCompression:    true,
		Proxy:                 nil,
	}
	return &http.Client{Transport: tr}
}
