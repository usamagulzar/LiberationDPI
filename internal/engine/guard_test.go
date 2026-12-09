package engine

import (
	"testing"
	"time"
)

func newTestEngine() *Engine {
	return &Engine{Log: NewLog(""), Notify: func(string, string, bool) {}, Changed: func() {}}
}

func TestRestartStormIsPaused(t *testing.T) {
	e := newTestEngine()
	for i := 0; i < 5; i++ {
		if err := e.guardApply(); err != nil {
			t.Fatalf("restart %d refused too early: %v", i+1, err)
		}
	}
	if err := e.guardApply(); err == nil {
		t.Fatal("the sixth restart in 30s must be refused")
	}
	if err := e.guardApply(); err == nil {
		t.Fatal("restarts stay paused after a storm")
	}
	e.mu.Lock()
	e.holdUntil = time.Now().Add(-time.Second)
	e.mu.Unlock()
	if err := e.guardApply(); err != nil {
		t.Fatalf("pause must lift after it expires: %v", err)
	}
}
