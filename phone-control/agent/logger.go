package main

import (
	"fmt"
	"os"
	"sync"
	"time"
)

var cst = time.FixedZone("CST", 8*3600)

// Logger is a tiny append-only line logger. It is safe for concurrent use.
type Logger struct {
	mu sync.Mutex
	f  *os.File
}

func newLogger(path string) *Logger {
	l := &Logger{}
	if path != "" {
		if st, err := os.Stat(path); err == nil && st.Size() > 1<<20 {
			_ = os.Truncate(path, 0)
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err == nil {
			l.f = f
		}
	}
	return l
}

func (l *Logger) Printf(format string, args ...any) {
	line := fmt.Sprintf("[dsh-agent] %s %s\n", time.Now().In(cst).Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		_, _ = l.f.WriteString(line)
	} else {
		_, _ = os.Stderr.WriteString(line)
	}
}

func (l *Logger) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
}
