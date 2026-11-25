//go:build !windows

package tools

import (
	"syscall"

	"github.com/aymanbagabas/go-pty"
)

// setPTYProcessGroup puts the terminal's program in its own process group, so
// killPTYTree can signal the group and take everything the program started with
// it. Without this, a shell started in the terminal would leave its children
// behind when only the shell was killed.
func setPTYProcessGroup(cmd *pty.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}
