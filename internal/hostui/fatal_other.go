//go:build !windows

package hostui

// ShowFatalDialog is a no-op where the process has a terminal to print to.
func ShowFatalDialog(title, text string) {}
