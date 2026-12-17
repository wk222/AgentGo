package computeruse

import (
	"context"
	"image"
	"strings"
	"sync"
	"testing"
)

// coveredApp is a window another window sits on top of: the display never
// changes, the window's own picture does once the app is pressed.
type coveredApp struct {
	*fakeSub
	mu      sync.Mutex
	pressed bool
	react   bool
	onTop   bool
}

func (a *coveredApp) CaptureWindow(string) (*WindowShot, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	img := solid(600, 400, grey)
	if a.pressed && a.react {
		paint(img, image.Rect(50, 50, 250, 150), white)
	}
	return &WindowShot{Title: "Fake App", Img: img, Rect: image.Rect(100, 100, 700, 500), OnTop: a.onTop}, nil
}

func (a *coveredApp) PointInWindow(string, float64, float64) (bool, error) { return a.onTop, nil }

// pressingUI flips the app's state when an element is acted on.
type pressingUI struct {
	*fakeUI
	app *coveredApp
}

func (u *pressingUI) Act(t UITarget, d int, sel UISelector, act UIAction, val string, expect *UINode) (UINode, string, error) {
	n, note, err := u.fakeUI.Act(t, d, sel, act, val, expect)
	if err == nil {
		u.app.mu.Lock()
		u.app.pressed = true
		u.app.mu.Unlock()
	}
	return n, note, err
}

func TestAUIActionOnACoveredWindowIsJudgedOnTheWindowNotTheDisplay(t *testing.T) {
	for _, tc := range []struct {
		name    string
		react   bool
		verdict string
	}{
		{"the app reacts", true, EffectChanged},
		{"the app ignores it", false, EffectNoVisibleDif},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := &coveredApp{fakeSub: newFake(1920, 1080), react: tc.react}
			c := uiCtl(app, &pressingUI{fakeUI: &fakeUI{nodes: sampleNodes()}, app: app})
			res, err := c.Do(context.Background(), Request{Action: "ui_press", Window: "fake", Name: "Save"})
			if err != nil {
				t.Fatal(err)
			}
			e := res.Effect
			if e == nil || e.Verdict != tc.verdict || e.Window != "fake" {
				t.Fatalf("effect = %+v, want %s for window fake", e, tc.verdict)
			}
			if tc.react && (*e.Region != Rect{50, 50, 250, 150} || !strings.Contains(res.Text, `the window "fake"`)) {
				t.Fatalf("region/text: %+v\n%s", e.Region, res.Text)
			}
		})
	}
}

func TestAUIActionWithoutAWindowIsJudgedOnTheDisplay(t *testing.T) {
	app := &coveredApp{fakeSub: newFake(1920, 1080), react: true}
	c := uiCtl(app, &pressingUI{fakeUI: &fakeUI{nodes: sampleNodes()}, app: app})
	res, err := c.Do(context.Background(), Request{Action: "ui_press", Name: "Save"})
	if err != nil || res.Effect == nil || res.Effect.Window != "" {
		t.Fatalf("err=%v effect=%+v", err, res.Effect)
	}
}

func TestPixelFallbackDoesNotClickThroughACoveringWindow(t *testing.T) {
	covered := &coveredApp{fakeSub: newFake(1920, 1080), onTop: false}
	c := uiCtl(covered, &fakeUI{nodes: sampleNodes(), actErr: ErrNoPattern})
	_, err := c.Do(context.Background(), Request{Action: "ui_press", Window: "fake", Name: "Save"})
	if codeOf(t, err) != CodeInvalidArguments || !strings.Contains(err.Error(), "another window covers it") {
		t.Fatalf("got %v", err)
	}
	if len(covered.calls) != 0 {
		t.Fatalf("nothing may be clicked: %v", covered.calls)
	}

	front := &coveredApp{fakeSub: newFake(1920, 1080), onTop: true}
	c = uiCtl(front, &fakeUI{nodes: sampleNodes(), actErr: ErrNoPattern})
	if _, err := c.Do(context.Background(), Request{Action: "ui_press", Window: "fake", Name: "Save"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(front.calls, "|"), "140,70") {
		t.Fatalf("a window in front is clicked as before: %v", front.calls)
	}
}
