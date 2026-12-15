//go:build !windows

package tools

import (
	"os"
	"syscall"
)

// killPTYTree ends a terminal session's program and everything it started.
//
// The pty path starts the program directly rather than through a shellcmd process
// tree, so the caller must make sure the program's own group goes with it: the
// program is started in its own process group (see startPTYSession), and killing
// the group takes the whole tree.
func killPTYTree(proc *os.Process) {
	if proc == nil {
		return
	}
	// A negative pid signals the process group on Unix.
	if err := syscall.Kill(-proc.Pid, syscall.SIGKILL); err != nil {
		_ = proc.Kill()
	}
	// No Wait here: the session's own wait goroutine owns cmd.Wait.
}
