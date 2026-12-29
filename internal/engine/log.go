package engine

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// Log keeps the last lines in memory for the UI and mirrors them to a file.
type Log struct {
	mu    sync.Mutex
	lines []string
	max   int
	part  []byte
	file  *os.File
	src   string
}

// NewLog opens (and truncates if large) the log file.
func NewLog(path string) *Log {
	l := &Log{max: 800}
	if fi, err := os.Stat(path); err == nil && fi.Size() > 2<<20 {
		_ = os.Rename(path, path+".1")
	}
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		l.file = f
	}
	return l
}

// Printf adds an app line.
func (l *Log) Printf(format string, a ...any) {
	l.add("app", fmt.Sprintf(format, a...))
}

func (l *Log) add(src, line string) {
	line = strings.TrimRight(line, "\r\n ")
	if line == "" {
		return
	}
	s := time.Now().Format("15:04:05") + " [" + src + "] " + line
	l.mu.Lock()
	l.lines = append(l.lines, s)
	if len(l.lines) > l.max {
		l.lines = append([]string(nil), l.lines[len(l.lines)-l.max:]...)
	}
	f := l.file
	l.mu.Unlock()
	if f != nil {
		f.WriteString(s + "\n")
	}
}

// Close releases the log file; later lines stay in memory only.
func (l *Log) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		l.file.Close()
		l.file = nil
	}
}

// Lines returns a copy of the buffered lines.
func (l *Log) Lines() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...)
}

// Writer returns an io.Writer that tags lines with src (for child processes).
func (l *Log) Writer(src string) *srcWriter { return &srcWriter{l: l, src: src} }

type srcWriter struct {
	mu   sync.Mutex
	l    *Log
	src  string
	part []byte
}

func (w *srcWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.part = append(w.part, p...)
	for {
		i := bytes.IndexByte(w.part, '\n')
		if i < 0 {
			break
		}
		w.l.add(w.src, string(w.part[:i]))
		w.part = w.part[i+1:]
	}
	if len(w.part) > 8192 {
		w.l.add(w.src, string(w.part))
		w.part = nil
	}
	return len(p), nil
}
