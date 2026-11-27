//go:build !windows

package goimg

import (
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
)

func installCtrlC(running *atomic.Bool) (func(), error) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		select {
		case <-ch:
			running.Store(false)
		case <-done:
		}
	}()
	return func() {
		signal.Stop(ch)
		close(done)
	}, nil
}
