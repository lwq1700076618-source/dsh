package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

const tmpDir = "/data/local/tmp"

func (a *Agent) buildEnv() []string {
	out := make([]string, 0, len(os.Environ())+3)
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "PATH=") || strings.HasPrefix(e, "HOME=") || strings.HasPrefix(e, "TMPDIR=") {
			continue
		}
		// Never let a stray Termux/other LD_* setting pollute system tools
		// such as am/input/screencap.
		if strings.HasPrefix(e, "LD_LIBRARY_PATH=") || strings.HasPrefix(e, "LD_PRELOAD=") {
			continue
		}
		out = append(out, e)
	}
	out = append(out,
		"PATH="+a.cfg.PathEnv,
		"HOME="+tmpDir,
		"TMPDIR="+tmpDir,
	)
	return out
}

func (a *Agent) runCmdEnv(env []string, timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if env == nil {
		env = a.buildEnv()
	}
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (a *Agent) runCmd(timeout time.Duration, name string, args ...string) (string, error) {
	return a.runCmdEnv(nil, timeout, name, args...)
}

func truncateOut(s string) string {
	if len(s) > 1500 {
		s = s[:1500]
	}
	return strings.TrimRight(s, "\r\n")
}

func (a *Agent) runShell(timeout time.Duration, script string) string {
	out, err := a.runCmd(timeout, a.cfg.Shell, "-c", script)
	out = truncateOut(out)
	if out == "" && err != nil {
		return err.Error()
	}
	return out
}

func (a *Agent) amOK(args ...string) bool {
	_, err := a.runCmd(8*time.Second, "/system/bin/am", args...)
	return err == nil
}

func (a *Agent) inputOK(args ...string) bool {
	_, err := a.runCmd(8*time.Second, "/system/bin/input", args...)
	return err == nil
}

func findSu() string {
	for _, p := range []string{"/data/adb/ksu/bin/su", "/system/bin/su", "/system/xbin/su", "/sbin/su"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("su"); err == nil {
		return p
	}
	return ""
}

func (a *Agent) execTool(inner innerMsg) string {
	tool := inner.Tool
	args := inner.Args
	if args == nil {
		args = map[string]any{}
	}
	switch tool {
	case "ping":
		return "pong " + time.Now().In(cst).Format("15:04:05")
	case "alarm":
		h := argStr(args, "hour", "h")
		m := argStr(args, "minute", "min", "m")
		label := argStr(args, "label", "l")
		if label == "" {
			label = "闹钟"
		}
		if a.amOK("start", "-a", "android.intent.action.SET_ALARM",
			"--ei", "android.intent.extra.alarm.HOUR", h,
			"--ei", "android.intent.extra.alarm.MINUTES", m,
			"--es", "android.intent.extra.alarm.MESSAGE", label,
			"--ez", "android.intent.extra.alarm.SKIP_UI", "true") {
			return fmt.Sprintf("OK 已设闹钟 %s:%s %s", h, m, label)
		}
		return "FAIL alarm"
	case "nav":
		q := argStr(args, "q")
		qe := argStr(args, "q_enc")
		if qe == "" {
			qe = url.QueryEscape(q)
		}
		if a.amOK("start", "-a", "android.intent.action.VIEW",
			"-d", "baidumap://map/direction?destination="+qe+"&mode=driving&src=andr.dsh.agent") {
			return "OK 百度地图导航：" + q
		}
		if a.amOK("start", "-a", "android.intent.action.VIEW", "-d", "geo:0,0?q="+q) {
			return "OK 已打开导航（系统选择）：" + q
		}
		return "FAIL nav"
	case "open":
		pkg := argStr(args, "pkg")
		out, _ := a.runCmd(8*time.Second, "/system/bin/cmd", "package", "resolve-activity", "--brief", pkg)
		comp := ""
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if line != "" && strings.Contains(line, "/") {
				comp = line
			}
		}
		if comp != "" && a.amOK("start", "-n", comp) {
			return "OK 已打开 " + pkg
		}
		if _, err := a.runCmd(8*time.Second, "/system/bin/monkey", "-p", pkg, "-c", "android.intent.category.LAUNCHER", "1"); err == nil {
			return "OK 已打开 " + pkg + " (monkey)"
		}
		return "FAIL open " + pkg
	case "tap":
		x := argStr(args, "x")
		y := argStr(args, "y")
		if a.inputOK("tap", x, y) {
			return fmt.Sprintf("OK 点击 %s,%s", x, y)
		}
		return "FAIL tap"
	case "text":
		s := argStr(args, "s", "text")
		if a.inputOK("text", s) {
			return "OK 已输入"
		}
		return "FAIL text"
	case "key":
		k := argStr(args, "k", "code")
		if a.inputOK("keyevent", k) {
			return "OK 按键 " + k
		}
		return "FAIL key"
	case "shot":
		f := tmpDir + "/dsh-shot.png"
		_ = os.Remove(f)
		_, err := a.runCmdEnv([]string{"PATH=/system/bin"}, 10*time.Second, "/system/bin/screencap", "-p", f)
		if err != nil || fileEmpty(f) {
			_, err = a.runCmd(10*time.Second, "/system/bin/screencap", "-p", f)
		}
		if err == nil && !fileEmpty(f) {
			if err := a.uploadFile(f, "dsh-shot.png", inner.ID+"|shot"); err != nil {
				a.log.Printf("shot upload failed: %v", err)
				return "FAIL shot upload"
			}
			return "OK 截图已回传"
		}
		return "FAIL shot"
	case "shell":
		return a.runShell(15*time.Second, argStr(args, "cmd"))
	case "shell_b64":
		b64 := argStr(args, "cmd_b64")
		cmd, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return "bad base64"
		}
		return a.runShell(15*time.Second, string(cmd))
	case "root", "root_b64":
		cmd := argStr(args, "cmd")
		if tool == "root_b64" {
			b64 := argStr(args, "cmd_b64")
			dec, err := base64.StdEncoding.DecodeString(b64)
			if err != nil {
				return "bad base64"
			}
			cmd = string(dec)
		}
		// The module agent itself already runs as root.
		return a.runShell(15*time.Second, cmd)
	case "ui_dump":
		u := tmpDir + "/dsh-ui.xml"
		_ = os.Remove(u)
		su := findSu()
		if su != "" {
			_, _ = a.runCmd(20*time.Second, su, "-Z", "u:r:shell:s0", "2000", "-c",
				"/system/bin/uiautomator dump --compressed "+u)
		}
		if fileEmpty(u) {
			_, _ = a.runCmd(20*time.Second, "/system/bin/uiautomator", "dump", "--compressed", u)
		}
		if !fileEmpty(u) {
			if err := a.uploadFile(u, "ui.xml", inner.ID+"|ui"); err != nil {
				a.log.Printf("ui upload failed: %v", err)
				return "FAIL ui_dump upload"
			}
			return "OK 界面已回传"
		}
		return "FAIL ui_dump"
	case "notify":
		return a.runShell(8*time.Second,
			"/system/bin/dumpsys notification --noredact 2>/dev/null | grep -E 'android\\.title=|android\\.text=' | sed 's/^ *//' | head -40 | tr '\\n' ';'")
	case "bright":
		v := argStr(args, "v", "level")
		if v != "" {
			if _, err := a.runCmd(8*time.Second, "/system/bin/settings", "put", "system", "screen_brightness", v); err == nil {
				return "OK 亮度已设为 " + v
			}
			return "FAIL bright"
		}
		out, _ := a.runCmd(8*time.Second, "/system/bin/settings", "get", "system", "screen_brightness")
		return "当前亮度=" + strings.TrimSpace(out)
	case "wifi", "bt":
		state := argStr(args, "state")
		mode := "enable"
		if state == "off" {
			mode = "disable"
		}
		if _, err := a.runCmd(8*time.Second, "/system/bin/svc", tool, mode); err == nil {
			return "OK " + tool + " " + mode
		}
		return "FAIL " + tool
	case "dnd":
		state := argStr(args, "state")
		v := "1"
		if state == "off" {
			v = "0"
		}
		if _, err := a.runCmd(8*time.Second, "/system/bin/settings", "put", "global", "zen_mode", v); err == nil {
			return "OK 勿扰=" + v
		}
		return "FAIL dnd"
	case "airplane":
		state := argStr(args, "state")
		v := "1"
		if state == "off" {
			v = "0"
		}
		_, _ = a.runCmd(8*time.Second, "/system/bin/settings", "put", "global", "airplane_mode_on", v)
		_, _ = a.runCmd(8*time.Second, "/system/bin/am", "broadcast", "-a", "android.intent.action.AIRPLANE_MODE", "--ez", "state", "true")
		return "OK 飞行模式=" + v
	case "swipe":
		x1 := argStr(args, "x1")
		y1 := argStr(args, "y1")
		x2 := argStr(args, "x2")
		y2 := argStr(args, "y2")
		ms := argStr(args, "ms")
		if ms == "" {
			ms = "300"
		}
		for i := 0; i < 2; i++ {
			if a.inputOK("swipe", x1, y1, x2, y2, ms) {
				return fmt.Sprintf("OK swipe %s,%s -> %s,%s", x1, y1, x2, y2)
			}
			time.Sleep(400 * time.Millisecond)
		}
		return "FAIL swipe"
	case "back":
		if a.inputOK("keyevent", "4") {
			return "OK back"
		}
		return "FAIL back"
	case "home":
		if a.inputOK("keyevent", "3") {
			return "OK home"
		}
		return "FAIL home"
	case "recents":
		if a.inputOK("keyevent", "187") {
			return "OK recents"
		}
		return "FAIL recents"
	case "camera":
		if a.amOK("start", "-a", "android.media.action.STILL_IMAGE_CAMERA") {
			return "OK 已打开相机"
		}
		return "FAIL camera"
	case "call":
		n := argStr(args, "number")
		if a.amOK("start", "-a", "android.intent.action.CALL", "-d", "tel:"+n) {
			return "OK 拨号 " + n
		}
		return "FAIL call"
	default:
		return "UNKNOWN tool: " + tool
	}
}

func fileEmpty(path string) bool {
	st, err := os.Stat(path)
	return err != nil || st.IsDir() || st.Size() == 0
}
