//go:build !windows

package browsercontrol

import "os/exec"

// bindToParentLifetime has no portable equivalent outside Windows; the browser
// is closed by Session.Close and a stale one is released by ReleaseProfile.
func bindToParentLifetime(*exec.Cmd) error { return nil }
