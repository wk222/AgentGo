//go:build windows

package hostui

import (
	"syscall"
	"unsafe"
)

// ShowFatalDialog shows a modal error box (MessageBoxW exists on Windows 7 and later).
// The desktop builds have no console, so without it a failed start looks like the
// program silently not opening.
func ShowFatalDialog(title, text string) {
	t, errTitle := syscall.UTF16PtrFromString(title)
	m, errText := syscall.UTF16PtrFromString(text)
	if errTitle != nil || errText != nil {
		return
	}
	const iconError, topmost = 0x10, 0x40000
	_, _, _ = syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(
		0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), iconError|topmost)
}
