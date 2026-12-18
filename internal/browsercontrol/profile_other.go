//go:build !windows

package browsercontrol

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// A running Chromium browser leaves <profile>/SingletonLock, a symlink whose
// target is "<host>-<pid>"; it is stale when that process is gone.
func osProfileInUse(profile string) bool {
	target, err := os.Readlink(filepath.Join(profile, "SingletonLock"))
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(target[strings.LastIndexByte(target, '-')+1:])
	if err != nil {
		return true
	}
	return syscall.Kill(pid, 0) == nil
}

func osKillProcessTree(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}
