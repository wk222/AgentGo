//go:build windows

package computeruse

import (
	"runtime"
	"time"

	"golang.org/x/sys/windows"
)

var (
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procBringWindowToTop    = user32.NewProc("BringWindowToTop")
	procShowWindow          = user32.NewProc("ShowWindow")
	procAttachThreadInput   = user32.NewProc("AttachThreadInput")
)

const swRestore = 9

// RaiseWindow brings the window whose title contains title to the front and
// returns once it is the window keyboard input reaches, or says why it is not.
// Windows only lets the foreground application hand the foreground to another,
// so this attaches to the current foreground thread's input queue for the call,
// which is the sanctioned way to take part in that hand-over.
func (winSubstrate) RaiseWindow(title string) error {
	hwnd, name, err := resolveWindow(title)
	if err != nil {
		return err
	}
	if uintptr(windows.GetForegroundWindow()) == hwnd {
		return nil
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		procShowWindow.Call(hwnd, swRestore)
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if fg := uintptr(windows.GetForegroundWindow()); fg != 0 {
		fgThread, _ := windows.GetWindowThreadProcessId(windows.HWND(fg), nil)
		if cur := windows.GetCurrentThreadId(); fgThread != 0 && fgThread != cur {
			if ok, _, _ := procAttachThreadInput.Call(uintptr(cur), uintptr(fgThread), 1); ok != 0 {
				defer procAttachThreadInput.Call(uintptr(cur), uintptr(fgThread), 0)
			}
		}
	}
	procBringWindowToTop.Call(hwnd)
	procSetForegroundWindow.Call(hwnd)

	for i := 0; i < 10; i++ {
		if uintptr(windows.GetForegroundWindow()) == hwnd {
			return nil
		}
		time.Sleep(30 * time.Millisecond)
	}
	return NewError(CodeInputFailed, "Windows would not bring %q to the front (%s)", name, frontWindowNote())
}

var _ WindowRaiser = winSubstrate{}
