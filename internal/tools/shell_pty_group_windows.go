//go:build windows

package tools

import "github.com/aymanbagabas/go-pty"

// setPTYProcessGroup is a no-op on Windows: the tree is ended with
// `taskkill /T`, which follows the parent-child relation rather than a process
// group, and go-pty's Windows Cmd does not expose Setpgid anyway.
func setPTYProcessGroup(cmd *pty.Cmd) {}
