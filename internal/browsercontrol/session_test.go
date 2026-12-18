package browsercontrol

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestSessionOwnsItsTabsNotAnAdoptedBrowser(t *testing.T) {
	var mu sync.Mutex
	created := 0
	closed := map[string]int{}
	var wrong string
	f := newFakeBrowser(t, func(m cdpMsg, reply func(any, string), _ func(string, string, any)) {
		mu.Lock()
		defer mu.Unlock()
		var p map[string]any
		_ = json.Unmarshal(m.Params, &p)
		switch m.Method {
		case "Target.createTarget":
			if p["url"] != "https://gemini.google.com/app" {
				wrong = "wrong target URL"
			}
			created++
			reply(map[string]any{"targetId": fmt.Sprintf("target-%d", created)}, "")
		case "Target.attachToTarget":
			if p["flatten"] != true {
				wrong = "session was not flattened"
			}
			reply(map[string]any{"sessionId": "session-" + p["targetId"].(string)}, "")
		case "Target.closeTarget":
			closed[p["targetId"].(string)]++
			reply(map[string]any{"success": true}, "")
		default:
			wrong = "must not close an adopted browser"
			reply(map[string]any{}, "")
		}
	})
	s := &Session{conn: dial(t, f), targets: make(map[string]bool)}
	ctx := context.Background()
	first, page, err := s.NewPage(ctx, "https://gemini.google.com/app")
	if err != nil || first != "target-1" || page != "session-target-1" {
		t.Fatalf("create page: %s %s %v", first, page, err)
	}
	s.ClosePage(ctx, first)
	second, _, err := s.NewPage(ctx, "https://gemini.google.com/app")
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	s.Close()
	mu.Lock()
	defer mu.Unlock()
	if wrong != "" || closed[first] != 1 || closed[second] != 1 || s.Alive() {
		t.Fatalf("lifecycle: %s, closed=%v, alive=%t", wrong, closed, s.Alive())
	}
}

func TestSessionEvaluateDoesNotExposePageExceptionData(t *testing.T) {
	f := newFakeBrowser(t, func(m cdpMsg, reply func(any, string), _ func(string, string, any)) {
		var p struct{ Expression string }
		_ = json.Unmarshal(m.Params, &p)
		if p.Expression == "fail" {
			reply(map[string]any{"exceptionDetails": map[string]any{"text": "private-page-data"}}, "")
		} else {
			reply(map[string]any{"result": map[string]any{"type": "object", "value": map[string]bool{"ready": true}}}, "")
		}
	})
	s := &Session{conn: dial(t, f), targets: make(map[string]bool)}
	defer s.Close()
	var value struct{ Ready bool }
	if err := s.Evaluate(context.Background(), "page-session", "ok", &value); err != nil || !value.Ready {
		t.Fatalf("evaluate: %+v %v", value, err)
	}
	if err := s.Evaluate(context.Background(), "page-session", "fail", &value); err == nil || strings.Contains(err.Error(), "private-page-data") {
		t.Fatal("page exception was accepted or exposed")
	}
}

func TestSessionClosesTargetIfAttachFails(t *testing.T) {
	var mu sync.Mutex
	closed := false
	f := newFakeBrowser(t, func(m cdpMsg, reply func(any, string), _ func(string, string, any)) {
		switch m.Method {
		case "Target.createTarget":
			reply(map[string]any{"targetId": "unattached"}, "")
		case "Target.attachToTarget":
			reply(nil, "attach rejected")
		case "Target.closeTarget":
			mu.Lock()
			closed = true
			mu.Unlock()
			reply(map[string]any{"success": true}, "")
		}
	})
	s := &Session{conn: dial(t, f), targets: make(map[string]bool)}
	defer s.Close()
	if _, _, err := s.NewPage(context.Background(), "https://gemini.google.com/app"); err == nil {
		t.Fatal("attach failure was ignored")
	}
	mu.Lock()
	defer mu.Unlock()
	if !closed {
		t.Fatal("unattached page leaked")
	}
}
