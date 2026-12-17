package computeruse

import (
	"fmt"
	"image"
	"strings"
)

// WindowShot is one window's own picture, taken from the window rather than
// from the display, so it is complete even when other windows cover it.
type WindowShot struct {
	Title string
	Img   *image.RGBA
	// Rect is where the window sits on the display, in physical pixels. Img is
	// exactly that size, so a point in Img maps linearly onto Rect.
	Rect image.Rectangle
	// OnTop reports that the whole window is on the display and nothing covers
	// the points sampled across it, so a click aimed through Rect lands on it.
	OnTop bool
}

// WindowCapturer is the optional substrate ability behind screenshot with a
// window title. It is separate from Substrate because only some systems have it.
type WindowCapturer interface {
	// CaptureWindow finds the visible top-level window whose title contains
	// title and returns its picture. A minimized window is an error.
	CaptureWindow(title string) (*WindowShot, error)
}

// WindowPointProbe is the optional substrate ability to tell whether the point
// on the display belongs to a window, that is, whether a click there reaches it.
type WindowPointProbe interface {
	// PointInWindow reports whether the topmost window at (x,y) is the one whose
	// title contains title (the foreground window when title is empty).
	PointInWindow(title string, x, y float64) (bool, error)
}

// WindowRaiser is the optional substrate ability to bring a window to the front.
type WindowRaiser interface {
	// RaiseWindow makes the window whose title contains title the one keyboard
	// input reaches, or returns why it could not.
	RaiseWindow(title string) error
}

// ForegroundNamer is the optional substrate ability to name the window that
// keyboard input would reach.
type ForegroundNamer interface {
	ForegroundTitle() string
}

// typedInto guards and describes keyboard input. Keys and text go to whichever
// window is in front, which is not the window a model last looked at when that
// one is covered. When want is set and the front window's title does not contain
// it, nothing may be sent. The returned suffix tells the model where input went.
func (c *Controller) typedInto(want string) (suffix string, e *Error) {
	fn, ok := c.sub.(ForegroundNamer)
	if !ok {
		return "", nil
	}
	title := fn.ForegroundTitle()
	want = strings.TrimSpace(want)
	if want != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(want)) {
		return "", NewError(CodeInvalidArguments,
			"the window in front is %q, not one whose title contains %q, so the keys would go to the wrong window; nothing was sent. Bring %q to the front (a ui_ action cannot, alt+tab or a click on it can), take a screenshot, then try again", title, want, want)
	}
	if title == "" {
		return " The window in front has no title.", nil
	}
	return fmt.Sprintf(" It went to the window in front: %q.", title), nil
}

// windowShot answers screenshot with a window title: the window's picture,
// plus a zoom_id to act through when the window is entirely in view.
func (c *Controller) windowShot(title string) (*Result, error) {
	wc, ok := c.sub.(WindowCapturer)
	if !ok {
		return nil, NewError(CodeUnsupported, "a screenshot of a single window is not available here; take a full screenshot instead")
	}
	shot, err := wc.CaptureWindow(title)
	if err != nil {
		return nil, AsError(err)
	}
	data, w, h, err := renderZoom(shot.Img, shot.Img.Bounds())
	if err != nil {
		return nil, NewError(CodeCaptureFailed, "failed to render the window image: %v", err)
	}
	res := &Result{PNG: data}
	head := fmt.Sprintf("Window %q, %dx%d pixels, taken from the window itself (it is complete even where other windows cover it).", shot.Title, w, h)
	if !shot.OnTop {
		res.Text = head + " It is partly covered, off the display or under another window, so coordinates in this image cannot be clicked, and keys or text you send go to the window in front, not to this one (pass window on key or type to make them refuse when another window is in front). Read it, use ui_* actions with window (they work on a covered window), or bring the window to the front by alt+tab and screenshot again."
		return res, nil
	}
	if c.frame == nil {
		sw, sh, err := c.sub.ScreenSize()
		if err != nil {
			return nil, NewError(CodeCaptureFailed, "reading the display size: %v", err)
		}
		f := newFrame(sw, sh)
		c.frame = &f
	}
	c.zoomSeq++
	res.ZoomID = fmt.Sprintf("zoom-%d", c.zoomSeq)
	if len(c.zooms) >= maxZooms {
		c.zooms = map[string]zoom{}
	}
	c.zooms[res.ZoomID] = zoom{rect: shot.Rect, imgW: w, imgH: h}
	res.Text = head + fmt.Sprintf(" It is in front, so to act on a target in THIS image pass zoom_id %q with x and y in this image's pixels.", res.ZoomID)
	return res, nil
}
