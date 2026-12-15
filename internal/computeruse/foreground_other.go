//go:build !windows

package computeruse

// ForegroundInfo describes the active OS foreground window, process and input idle time.
type ForegroundInfo struct {
	AppName      string `json:"app_name"`
	WindowTitle  string `json:"window_title"`
	PID          uint32 `json:"pid"`
	IdleSecs     int    `json:"idle_secs"`
	IsFullscreen bool   `json:"is_fullscreen"`
}

// SnapshotForeground is currently only implemented on Windows.
func SnapshotForeground() (ForegroundInfo, error) {
	return ForegroundInfo{}, NewError(CodeUnsupported, "foreground inspection is unsupported on this OS")
}
