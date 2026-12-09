//go:build !windows

package tray

import (
	"log"
	"os"
	"os/signal"
	"syscall"
)

var quit = make(chan struct{}, 1)

// Run blocks until Quit or Ctrl+C (no tray icon outside Windows).
func Run(h Handler) error {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case <-sig:
	case <-quit:
	}
	return nil
}

func SetState(st State) {}

func Notify(title, text string, warn bool) { log.Printf("%s: %s", title, text) }

func Quit() {
	select {
	case quit <- struct{}{}:
	default:
	}
}
