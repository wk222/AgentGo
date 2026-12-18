//go:build windows

package browsercontrol

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"agentgo/internal/processutil"
)

// A running Chromium browser keeps <profile>\lockfile open without write
// sharing, so a write open of it fails while the browser is alive.
func osProfileInUse(profile string) bool {
	f, err := os.OpenFile(filepath.Join(profile, "lockfile"), os.O_WRONLY, 0)
	if err == nil {
		_ = f.Close()
		return false
	}
	return !errors.Is(err, fs.ErrNotExist)
}

func osKillProcessTree(pid int) {
	cmd := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	processutil.HideWindow(cmd)
	_ = cmd.Run()
}
