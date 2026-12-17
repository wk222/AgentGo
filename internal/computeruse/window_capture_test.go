package computeruse

import (
	"context"
	"errors"
	"image"
	"strings"
	"testing"
)

// winSub is a display with one window on it.
type winSub struct {
	*fakeSub
	shot *WindowShot
	err  error
}

func (s *winSub) CaptureWindow(title string) (*WindowShot, error) {
	if !strings.Contains(strings.ToLower(s.shot.Title), strings.ToLower(title)) {
		return nil, NewError(CodeInvalidArguments, "no visible window has a title containing %q", title)
	}
	return s.shot, s.err
}

func windowOn(sub *fakeSub, rect image.Rectangle, onTop bool) *winSub {
	return &winSub{fakeSub: sub, shot: &WindowShot{
		Title: "Notes - Editor", Img: solid(rect.Dx(), rect.Dy(), grey), Rect: rect, OnTop: onTop,
	}}
}

func TestWindowScreenshotGivesAZoomToClickThrough(t *testing.T) {
	sub := newFake(1920, 1080)
	c := newCtl(windowOn(sub, image.Rect(400, 200, 1000, 600), true))
	res, err := c.Do(context.Background(), Request{Action: "screenshot", Window: "notes"})
	if err != nil {
		t.Fatal(err)
	}
	if res.ZoomID == "" || len(res.PNG) == 0 || !strings.Contains(res.Text, res.ZoomID) {
		t.Fatalf("a window in front must come with a zoom_id: %+v", res)
	}
	if w, h := pngSize(t, res.PNG); w != 600 || h != 400 {
		t.Fatalf("image is %dx%d, want the window's own 600x400", w, h)
	}
	// The window's top-left pixel is the screen point (400,200) (plus half a pixel).
	if _, err := c.Do(context.Background(), Request{Action: "click", ZoomID: res.ZoomID, X: fp(0), Y: fp(0)}); err != nil {
		t.Fatal(err)
	}
	if got := sub.last(); got != "click left 400,200 x1" {
		t.Fatalf("click landed at %q", got)
	}
	// Every action returns a fresh display screenshot and drops old zooms, so the window is taken again.
	if res, err = c.Do(context.Background(), Request{Action: "screenshot", Window: "notes"}); err != nil {
		t.Fatal(err)
	}
	// Its centre maps to the centre of the window on the display.
	if _, err := c.Do(context.Background(), Request{Action: "click", ZoomID: res.ZoomID, X: fp(300), Y: fp(200)}); err != nil {
		t.Fatal(err)
	}
	if got := sub.last(); got != "click left 700,400 x1" {
		t.Fatalf("click landed at %q", got)
	}
}

func TestACoveredWindowCanBeReadButNotClicked(t *testing.T) {
	c := newCtl(windowOn(newFake(1920, 1080), image.Rect(400, 200, 1000, 600), false))
	res, err := c.Do(context.Background(), Request{Action: "screenshot", Window: "notes"})
	if err != nil {
		t.Fatal(err)
	}
	if res.ZoomID != "" || len(res.PNG) == 0 || !strings.Contains(res.Text, "cannot be clicked") {
		t.Fatalf("a covered window must not offer click coordinates: %+v", res)
	}
}

func TestWindowScreenshotErrors(t *testing.T) {
	c := newCtl(windowOn(newFake(1920, 1080), image.Rect(0, 0, 100, 100), true))
	if _, err := c.Do(context.Background(), Request{Action: "screenshot", Window: "nothing like it"}); codeOf(t, err) != CodeInvalidArguments {
		t.Fatalf("unknown title: %v", err)
	}
	failing := windowOn(newFake(1920, 1080), image.Rect(0, 0, 100, 100), true)
	failing.err = errors.New("print failed")
	if _, err := newCtl(failing).Do(context.Background(), Request{Action: "screenshot", Window: "notes"}); err == nil {
		t.Fatal("a capture error was swallowed")
	}
	// A substrate without the ability says so instead of silently taking the whole display.
	_, err := newCtl(newFake(1920, 1080)).Do(context.Background(), Request{Action: "screenshot", Window: "notes"})
	if codeOf(t, err) != CodeUnsupported {
		t.Fatalf("got %v", err)
	}
}

func TestScreenshotWithoutWindowStaysTheDisplay(t *testing.T) {
	c := newCtl(windowOn(newFake(1920, 1080), image.Rect(0, 0, 100, 100), true))
	res, err := c.Do(context.Background(), Request{Action: "screenshot"})
	if err != nil || res.ZoomID != "" {
		t.Fatalf("err=%v res=%+v", err, res)
	}
	if w, _ := pngSize(t, res.PNG); w != 1456 {
		t.Fatalf("the display screenshot is %d px wide", w)
	}
}
