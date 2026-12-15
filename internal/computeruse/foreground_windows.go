//go:build windows

package computeruse

import (
	"fmt"
	"path/filepath"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                       = windows.NewLazySystemDLL("kernel32.dll")
	procGetForegroundWindow        = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId   = user32.NewProc("GetWindowThreadProcessId")
	procGetLastInputInfo           = user32.NewProc("GetLastInputInfo")
	procGetWindowRect              = user32.NewProc("GetWindowRect")
	procGetTickCount64             = kernel32.NewProc("GetTickCount64")
	procQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
)

// ForegroundInfo describes the active OS foreground window, process and input idle time.
type ForegroundInfo struct {
	AppName      string `json:"app_name"`
	WindowTitle  string `json:"window_title"`
	PID          uint32 `json:"pid"`
	IdleSecs     int    `json:"idle_secs"`
	IsFullscreen bool   `json:"is_fullscreen"`
}

type lastInputInfo struct {
	cbSize uint32
	dwTime uint32
}

type winRect struct {
	Left, Top, Right, Bottom int32
}

// SnapshotForeground reads the foreground window title, executable basename,
// fullscreen state and OS keyboard/mouse idle seconds via Win32 APIs.
func SnapshotForeground() (ForegroundInfo, error) {
	ensureDPIAware()
	var info ForegroundInfo
	info.IdleSecs = osIdleSeconds()

	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return info, nil
	}
	info.WindowTitle = readWindowText(hwnd)

	var pid uint32
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	info.PID = pid
	if pid != 0 {
		info.AppName = queryProcessBasename(pid)
	}

	var wr winRect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr))); ok != 0 {
		sw, sh, err := (winSubstrate{}).ScreenSize()
		if err == nil && sw > 0 && sh > 0 {
			w := int(wr.Right - wr.Left)
			h := int(wr.Bottom - wr.Top)
			if wr.Left <= 2 && wr.Top <= 2 && w >= sw-4 && h >= sh-4 {
				info.IsFullscreen = true
			}
		}
	}
	return info, nil
}

func readWindowText(hwnd uintptr) string {
	buf := make([]uint16, 512)
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func queryProcessBasename(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return fmt.Sprintf("pid:%d", pid)
	}
	defer func() { _ = windows.CloseHandle(h) }()

	buf := make([]uint16, 512)
	size := uint32(len(buf))
	ok, _, _ := procQueryFullProcessImageNameW.Call(
		uintptr(h),
		0,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if ok == 0 || size == 0 {
		return ""
	}
	full := string(utf16.Decode(buf[:size]))
	return filepath.Base(full)
}

func osIdleSeconds() int {
	lii := lastInputInfo{cbSize: uint32(unsafe.Sizeof(lastInputInfo{}))}
	ok, _, _ := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&lii)))
	if ok == 0 {
		return 0
	}
	tick, _, _ := procGetTickCount64.Call()
	elapsedMS := uint32(tick) - lii.dwTime
	return int(elapsedMS / 1000)
}
