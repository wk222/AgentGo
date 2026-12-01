package engine

import (
	"context"
	"testing"
)

func toolResults(s *collectSink) []Event {
	var got []Event
	for _, e := range s.ev {
		if e.Type == EventToolResult {
			got = append(got, e)
		}
	}
	return got
}

func runWith(t *testing.T, fn func(em Emitter)) *collectSink {
	t.Helper()
	r := NewRouter()
	r.Register(funcEngine{id: "e", run: func(_ context.Context, _ RunRequest, em Emitter) (RunResult, error) {
		fn(em)
		return RunResult{}, nil
	}})
	s := &collectSink{}
	r.Run(context.Background(), RunRequest{Input: "x"}, s)
	return s
}

// The summary rides on the tool_result event as payload.summary, next to the output it describes.
func TestToolResultEventCarriesTheSummary(t *testing.T) {
	s := runWith(t, func(em Emitter) {
		EmitToolResult(em, "1", "code_grep", "3 matches in 2 files", "3 处匹配，分布在 2 个文件", false)
	})
	got := toolResults(s)
	if len(got) != 1 {
		t.Fatalf("tool results = %d", len(got))
	}
	p := got[0].Payload
	if p["summary"] != "3 处匹配，分布在 2 个文件" || p["output"] != "3 matches in 2 files" || p["name"] != "code_grep" || p["is_error"] != false {
		t.Fatalf("payload = %+v", p)
	}
}

// Without a summary the payload is what it always was: no summary key at all, so a consumer that checks for the
// key, or compares payloads, sees no difference.
func TestToolResultWithoutASummaryHasNoSummaryKey(t *testing.T) {
	s := runWith(t, func(em Emitter) {
		em.ToolResult("1", "t", "ok", false)
		EmitToolResult(em, "2", "t", "ok", "", false)
	})
	got := toolResults(s)
	if len(got) != 2 {
		t.Fatalf("tool results = %d", len(got))
	}
	for i, e := range got {
		if _, has := e.Payload["summary"]; has {
			t.Errorf("event %d: an empty summary must not appear: %+v", i, e.Payload)
		}
	}
}

// An emitter that cannot carry a summary still gets the result: it loses the summary and nothing else.
type plainEmitter struct {
	Emitter
	results []string
}

func (p *plainEmitter) ToolResult(id, name, output string, isError bool) {
	p.results = append(p.results, id+" "+name+" "+output)
}

func TestAnEmitterWithoutTheExtensionStillGetsTheResult(t *testing.T) {
	p := &plainEmitter{}
	EmitToolResult(p, "1", "code_view", "text", "共 12 行", false)
	if len(p.results) != 1 || p.results[0] != "1 code_view text" {
		t.Fatalf("results = %q", p.results)
	}
}

// A failed call is reported with its flag, summary or not: the person must be able to tell it failed.
func TestToolResultEventKeepsTheFailureFlagNextToASummary(t *testing.T) {
	s := runWith(t, func(em Emitter) {
		EmitToolResult(em, "1", "t", "ERROR: x", "something", true)
	})
	got := toolResults(s)
	if len(got) != 1 || got[0].Payload["is_error"] != true {
		t.Fatalf("payload = %+v", got[0].Payload)
	}
}
