package computeruse

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type raiseSub struct {
	*fakeSub
	raised []string
	err    error
}

func (r *raiseSub) RaiseWindow(title string) error {
	r.raised = append(r.raised, title)
	return r.err
}

func TestUIFocusWithAWindowBringsItToTheFront(t *testing.T) {
	sub := &raiseSub{fakeSub: newFake(1920, 1080)}
	c := uiCtl(sub, &fakeUI{nodes: sampleNodes()})
	res, err := c.Do(context.Background(), Request{Action: "ui_focus", Window: "fake", Name: "Title"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sub.raised) != 1 || sub.raised[0] != "fake" || !strings.Contains(res.Text, "now in front") {
		t.Fatalf("raised=%v text=%s", sub.raised, res.Text)
	}
}

func TestUIFocusWithOnlyAWindowJustRaisesIt(t *testing.T) {
	sub := &raiseSub{fakeSub: newFake(1920, 1080)}
	c := uiCtl(sub, &fakeUI{nodes: sampleNodes()})
	res, err := c.Do(context.Background(), Request{Action: "ui_focus", Window: "fake"})
	if err != nil || !strings.Contains(res.Text, "in front") || len(sub.raised) != 1 {
		t.Fatalf("res=%v err=%v raised=%v", res, err, sub.raised)
	}
	sub.err = errors.New("foreground lock")
	if _, err := c.Do(context.Background(), Request{Action: "ui_focus", Window: "fake"}); err == nil {
		t.Fatal("a refused raise with nothing else to do must be an error, not a success")
	}
	if _, err := c.Do(context.Background(), Request{Action: "ui_press", Window: "fake"}); err == nil {
		t.Fatal("ui_press still needs an element")
	}
}

func TestARefusedRaiseIsReportedNotHidden(t *testing.T) {
	sub := &raiseSub{fakeSub: newFake(1920, 1080), err: errors.New("foreground lock")}
	c := uiCtl(sub, &fakeUI{nodes: sampleNodes()})
	res, err := c.Do(context.Background(), Request{Action: "ui_focus", Window: "fake", Name: "Title"})
	if err != nil {
		t.Fatalf("the control was focused, so this is not a failure: %v", err)
	}
	if !strings.Contains(res.Text, "could not be brought to the front") || !strings.Contains(res.Text, "foreground lock") {
		t.Fatalf("the model must be told the window is not in front: %s", res.Text)
	}
}

func TestOnlyUIFocusRaisesAndOnlyWithAWindow(t *testing.T) {
	sub := &raiseSub{fakeSub: newFake(1920, 1080)}
	c := uiCtl(sub, &fakeUI{nodes: sampleNodes()})
	for _, req := range []Request{
		{Action: "ui_focus", Name: "Title"},
		{Action: "ui_press", Window: "fake", Name: "Save"},
		{Action: "ui_set_value", Window: "fake", Name: "Title", Value: "x"},
	} {
		if _, err := c.Do(context.Background(), req); err != nil {
			t.Fatal(err)
		}
	}
	if len(sub.raised) != 0 {
		t.Fatalf("windows were raised without being asked: %v", sub.raised)
	}
}
