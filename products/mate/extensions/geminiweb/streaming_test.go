package geminiweb

import (
	"testing"
	"time"
)

func TestReplyIsCompleteOnlyRejectsACutOffEnvelope(t *testing.T) {
	cases := map[string]bool{
		`{"mate_response":`: false,
		`{"mate_response":"n","content":"","tool_calls":[{"name":`:     false,
		"```json\n{\"mate_response\":\"n\"}":                           false,
		"```json\n{\"mate_response\":\"n\"}\n```":                      true,
		`{"mate_response":"n","content":"ok","tool_calls":[]}`:         true,
		`{"mate_response":"n","content":"C:\Users\x","tool_calls":[]}`: true,
		`plain prose answer`:                                           true,
		`{"mate_response":"n","content":"a" "b"}`:                      false,
	}
	for text, want := range cases {
		if got := replyIsComplete(text); got != want {
			t.Errorf("%q: got %v want %v", text, got, want)
		}
	}
}

func TestPlainRequestsDoNotJudgeCompleteness(t *testing.T) {
	if envelopeComplete(chatRequest{Model: defaultModel}) != nil {
		t.Fatal("a request without tools takes any text")
	}
	if envelopeComplete(testRequest()) == nil {
		t.Fatal("a tool request must be judged")
	}
}

func TestACutOffReplyIsWaitedForLongerWhileThePageIsBusy(t *testing.T) {
	req := generateRequest{Complete: replyIsComplete}
	cut := pageResult{Text: `{"mate_response":`, Done: true}
	busy := cut
	busy.Busy = true
	if replyFinished(req, cut, time.Second) || replyFinished(req, busy, 10*time.Second) {
		t.Fatal("a cut-off reply was accepted while Gemini may still continue it")
	}
	if !replyFinished(req, cut, idleIncompleteGrace) || !replyFinished(req, busy, busyIncompleteGrace) {
		t.Fatal("a reply that never grows must still be handed to the repair path")
	}
	whole := pageResult{Text: `{"mate_response":"n","content":"ok","tool_calls":[]}`, Done: true}
	if !replyFinished(req, whole, 0) || !replyFinished(generateRequest{}, cut, 0) {
		t.Fatal("complete replies and requests without a check finish immediately")
	}
}
