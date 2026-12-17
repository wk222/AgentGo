//go:build windows

package computeruse

import (
	"fmt"
	"image"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procIsIconic    = user32.NewProc("IsIconic")
	procPrintWindow = user32.NewProc("PrintWindow")
)

// pwRenderFullContent asks DWM for the window's composed content, which is what
// makes GPU-drawn windows (browsers, Electron, UWP) come out and not black.
const pwRenderFullContent = 2

// CaptureWindow prints the window into a bitmap with PrintWindow, so the image
// is the window's own content whatever sits on top of it.
func (s winSubstrate) CaptureWindow(title string) (*WindowShot, error) {
	ensureDPIAware()
	hwnd, name, err := resolveWindow(title)
	if err != nil {
		return nil, err
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		return nil, NewError(CodeInvalidArguments, "the window %q is minimized and has no picture; restore it first (ui_focus, or alt+tab)", name)
	}
	var wr winRect
	if ok, _, e := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr))); ok == 0 {
		return nil, NewError(CodeCaptureFailed, "GetWindowRect for %q failed: %v", name, e)
	}
	w, h := int(wr.Right-wr.Left), int(wr.Bottom-wr.Top)
	if w <= 0 || h <= 0 || w > 16384 || h > 16384 {
		return nil, NewError(CodeCaptureFailed, "the window %q has no usable size (%dx%d)", name, w, h)
	}
	img, err := printWindow(hwnd, w, h)
	if err != nil {
		return nil, NewError(CodeCaptureFailed, "%v", err)
	}
	rect := image.Rect(int(wr.Left), int(wr.Top), int(wr.Right), int(wr.Bottom))
	// GetWindowRect includes the invisible resize border Windows 10 and 11 add
	// around a window (a maximized one overhangs the display by it). Keep only
	// what is drawn, so the picture matches what the person sees.
	if vis := visibleBounds(hwnd); !vis.Empty() && vis.In(rect) {
		img = cropCopy(img, vis.Sub(rect.Min))
		rect = vis
	}
	return &WindowShot{Title: name, Img: img, Rect: rect, OnTop: windowOnTop(hwnd, rect)}, nil
}

var procDwmGetWindowAttribute = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmGetWindowAttribute")

const dwmwaExtendedFrameBounds = 9

// visibleBounds is the window's drawn rectangle on the display, or the empty
// rectangle when DWM cannot say.
func visibleBounds(hwnd uintptr) image.Rectangle {
	if procDwmGetWindowAttribute.Find() != nil {
		return image.Rectangle{}
	}
	var r winRect
	if hr, _, _ := procDwmGetWindowAttribute.Call(hwnd, dwmwaExtendedFrameBounds, uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r)); hr != 0 {
		return image.Rectangle{}
	}
	return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
}

// cropCopy returns r of img as an image of its own, with origin (0,0).
func cropCopy(img *image.RGBA, r image.Rectangle) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := 0; y < r.Dy(); y++ {
		src := img.Pix[(r.Min.Y+y)*img.Stride+4*r.Min.X : (r.Min.Y+y)*img.Stride+4*r.Max.X]
		copy(out.Pix[y*out.Stride:], src)
	}
	return out
}

func printWindow(hwnd uintptr, w, h int) (*image.RGBA, error) {
	screen, _, _ := procGetDC.Call(0)
	if screen == 0 {
		return nil, fmt.Errorf("GetDC(screen) failed")
	}
	defer procReleaseDC.Call(0, screen)
	mem, _, _ := procCreateCompatibleDC.Call(screen)
	if mem == 0 {
		return nil, fmt.Errorf("CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(mem)
	bmp, _, _ := procCreateCompatibleBitmap.Call(screen, uintptr(w), uintptr(h))
	if bmp == 0 {
		return nil, fmt.Errorf("CreateCompatibleBitmap(%dx%d) failed", w, h)
	}
	defer procDeleteObject.Call(bmp)

	old, _, _ := procSelectObject.Call(mem, bmp)
	ok, _, _ := procPrintWindow.Call(hwnd, mem, pwRenderFullContent)
	procSelectObject.Call(mem, old)
	if ok == 0 {
		return nil, fmt.Errorf("PrintWindow failed: the window does not support being printed")
	}
	bi := bitmapInfo{header: bitmapInfoHeader{
		size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), width: int32(w), height: -int32(h),
		planes: 1, bitCount: 32, compression: biRGB,
	}}
	buf := make([]byte, w*h*4)
	lines, _, e := procGetDIBits.Call(mem, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bi)), dibRGBColors)
	if int32(lines) == 0 {
		return nil, fmt.Errorf("GetDIBits failed: %v", e)
	}
	for i := 0; i+3 < len(buf); i += 4 { // BGRA -> RGBA in place, opaque
		buf[i], buf[i+2] = buf[i+2], buf[i]
		buf[i+3] = 0xFF
	}
	return &image.RGBA{Pix: buf, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}, nil
}

// windowOnTop reports whether the window lies wholly on the primary display and
// is the window found at its centre and at four points inset from its corners.
// The sampled points are what a click would hit; a covered one means a click
// through the window's picture could land on something else.
func windowOnTop(hwnd uintptr, r image.Rectangle) bool {
	sw, _, _ := procGetSystemMetrics.Call(smCxScreen)
	sh, _, _ := procGetSystemMetrics.Call(smCyScreen)
	if r.Min.X < 0 || r.Min.Y < 0 || r.Max.X > int(sw) || r.Max.Y > int(sh) {
		return false
	}
	w, h := r.Dx(), r.Dy()
	for _, p := range []image.Point{
		{r.Min.X + w/2, r.Min.Y + h/2},
		{r.Min.X + w/4, r.Min.Y + h/4}, {r.Min.X + 3*w/4, r.Min.Y + h/4},
		{r.Min.X + w/4, r.Min.Y + 3*h/4}, {r.Min.X + 3*w/4, r.Min.Y + 3*h/4},
	} {
		if rootWindowAt(p.X, p.Y) != hwnd {
			return false
		}
	}
	return true
}

func rootWindowAt(x, y int) uintptr {
	var hwnd uintptr
	if unsafe.Sizeof(uintptr(0)) == 8 { // POINT is passed by value packed into one register
		hwnd, _, _ = procWindowFromPoint.Call(uintptr(uint32(int32(x))) | uintptr(uint32(int32(y)))<<32)
	} else {
		hwnd, _, _ = procWindowFromPoint.Call(uintptr(int32(x)), uintptr(int32(y)))
	}
	if hwnd == 0 {
		return 0
	}
	if root, _, _ := procGetAncestor.Call(hwnd, gaRoot); root != 0 {
		return root
	}
	return hwnd
}

// PointInWindow reports whether the topmost window at (x,y) is the named one.
func (winSubstrate) PointInWindow(title string, x, y float64) (bool, error) {
	hwnd, _, err := resolveWindow(title)
	if err != nil {
		return false, err
	}
	return rootWindowAt(int(x), int(y)) == hwnd, nil
}

// ForegroundTitle is the title of the window keyboard input goes to.
func (winSubstrate) ForegroundTitle() string {
	return windowTitle(uintptr(windows.GetForegroundWindow()))
}

var (
	_ WindowCapturer   = winSubstrate{}
	_ WindowPointProbe = winSubstrate{}
	_ ForegroundNamer  = winSubstrate{}
)
