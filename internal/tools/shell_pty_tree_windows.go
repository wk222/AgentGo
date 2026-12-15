//go:build windows

package tools

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"agentgo/internal/processutil"
)

// killPTYTree ends a terminal session's program and everything it started.
//
// A terminal session has no shellcmd process tree (the pty owns the process), so
// this uses taskkill /T. Killing only the direct child is not enough: `cmd /c more`
// leaves `more` running, still attached to a console nobody reads, which is how a
// stopped session was found still alive minutes later.
func killPTYTree(proc *os.Process) {
	if proc == nil {
		return
	}
	pid := strconv.Itoa(proc.Pid)
	exe := filepath.Join(systemRoot(), "System32", "taskkill.exe")
	cmd := exec.Command(exe, "/PID", pid, "/T", "/F")
	processutil.HideWindow(cmd)
	if err := cmd.Run(); err != nil {
		// taskkill fails when the process is already gone, which is the common case
		// for a short program. Fall back to the direct kill so nothing is left to
		// chance.
		_ = proc.Kill()
	}
	// No Wait here: the session's own wait goroutine owns cmd.Wait, and calling it
	// twice on one process makes the second one return "already waited".
}

func systemRoot() string {
	if root := os.Getenv("SystemRoot"); root != "" {
		return root
	}
	return `C:\Windows`
}
