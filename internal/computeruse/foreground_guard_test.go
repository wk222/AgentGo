package computeruse

import (
	"context"
	"strings"
	"testing"
)

type frontSub struct {
	*fakeSub
	front string
}

func (f *frontSub) ForegroundTitle() string { return f.front }

func TestKeysAreRefusedWhenAnotherWindowIsInFront(t *testing.T) {
	sub := &frontSub{fakeSub: newFake(1920, 1080), front: "ChatGPT"}
	c := newCtl(sub)
	for _, req := range []Request{
		{Action: "key", Keys: "ctrl+a", Window: "Notepad"},
		{Action: "type", Text: "hello", Window: "Notepad"},
	} {
		_, err := c.Do(context.Background(), req)
		if codeOf(t, err) != CodeInvalidArguments || !strings.Contains(err.Error(), `"ChatGPT"`) {
			t.Fatalf("%s: got %v", req.Action, err)
		}
	}
	if len(sub.calls) != 0 {
		t.Fatalf("nothing may be sent to the wrong window: %v", sub.calls)
	}
}

func TestKeysGoThroughWhenTheNamedWindowIsInFrontAndSayWhere(t *testing.T) {
	sub := &frontSub{fakeSub: newFake(1920, 1080), front: "Untitled - Notepad"}
	c := newCtl(sub)
	res, err := c.Do(context.Background(), Request{Action: "key", Keys: "ctrl+a", Window: "notepad"})
	if err != nil || sub.last() != "press ctrl+a" {
		t.Fatalf("err=%v calls=%v", err, sub.calls)
	}
	if !strings.Contains(res.Text, `"Untitled - Notepad"`) {
		t.Fatalf("the model is not told where the keys went: %s", res.Text)
	}
}

func TestWithoutAWindowKeysStillGoButNameTheWindow(t *testing.T) {
	sub := &frontSub{fakeSub: newFake(1920, 1080), front: "ChatGPT"}
	res, err := newCtl(sub).Do(context.Background(), Request{Action: "type", Text: "hi"})
	if err != nil || !strings.Contains(res.Text, `window in front: "ChatGPT"`) {
		t.Fatalf("err=%v text=%v", err, res)
	}
}
