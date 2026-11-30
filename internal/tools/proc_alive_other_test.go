//go:build !windows

package tools

import (
	"os"
	"syscall"
)

// processAlive reports whether pid names a running process.
func processAlive(pid int) bool {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = proc.Signal(syscall.Signal(0))
	return err == nil
}
