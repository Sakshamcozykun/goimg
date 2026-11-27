//go:build windows

package goimg

import "sync/atomic"

func installCtrlC(running *atomic.Bool) (func(), error) {
	_ = running
	return func() {}, nil
}
