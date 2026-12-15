package agent

import (
	"context"
	"strings"
	"testing"

	"agentgo/internal/coderuntime"
	"github.com/cloudwego/eino/components/tool"
)

// sumObs is an observer that takes summaries (SummaryToolObserver) as well as plain results.
type sumObs struct {
	recObs
}

func (o *sumObs) ToolFinishedWithSummary(id, name, out, summary string, isErr bool) {
	s := "end+summary " + id + " " + name + " " + out + " | " + summary
	if isErr {
		s += " ERR"
	}
	o.lines = append(o.lines, s)
}

// A tool that reports a summary in its context gets it to an observer that can take it, together with the result.
func TestAToolSummaryReachesAnObserverThatTakesSummaries(t *testing.T) {
	obs := &sumObs{}
	ctx := WithToolObserver(context.Background(), obs)

	out, err := wrapAndRun(t, ctx, func(c context.Context, _ string, _ ...tool.Option) (string, error) {
		coderuntime.ReportSummary(c, "3 处匹配，分布在 2 个文件")
		return "3 matches in 2 files", nil
	})
	if err != nil || out != "3 matches in 2 files" {
		t.Fatalf("the model must still get its own text, unchanged: out=%q err=%v", out, err)
	}
	if len(obs.lines) != 2 || obs.lines[1] != "end+summary c1 view 3 matches in 2 files | 3 处匹配，分布在 2 个文件" {
		t.Fatalf("lines = %q", obs.lines)
	}
}

// An observer written before summaries existed keeps getting ToolFinished, and loses only the summary.
func TestAnObserverWithoutSummariesStillGetsTheResult(t *testing.T) {
	obs := &recObs{}
	ctx := WithToolObserver(context.Background(), obs)

	_, err := wrapAndRun(t, ctx, func(c context.Context, _ string, _ ...tool.Option) (string, error) {
		coderuntime.ReportSummary(c, "3 处匹配")
		return "ok", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(obs.lines) != 2 || obs.lines[1] != "end c1 view ok" {
		t.Fatalf("lines = %q", obs.lines)
	}
}

// A call that reports nothing is reported the old way even to an observer that takes summaries.
func TestACallWithoutASummaryIsReportedAsBefore(t *testing.T) {
	obs := &sumObs{}
	ctx := WithToolObserver(context.Background(), obs)

	if _, err := wrapAndRun(t, ctx, func(context.Context, string, ...tool.Option) (string, error) { return "ok", nil }); err != nil {
		t.Fatal(err)
	}
	if len(obs.lines) != 2 || obs.lines[1] != "end c1 view ok" {
		t.Fatalf("lines = %q", obs.lines)
	}
}

// Two calls of one run each keep to their own summary: the slot belongs to the call, not to the run.
func TestSummariesOfTwoCallsOfOneRunDoNotMix(t *testing.T) {
	obs := &sumObs{}
	ctx := WithToolObserver(context.Background(), obs)

	for _, s := range []string{"first", "second"} {
		s := s
		if _, err := wrapAndRun(t, ctx, func(c context.Context, _ string, _ ...tool.Option) (string, error) {
			coderuntime.ReportSummary(c, s)
			return "ok", nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	var ends []string
	for _, l := range obs.lines {
		if strings.HasPrefix(l, "end+summary") {
			ends = append(ends, l[strings.LastIndex(l, "| ")+2:])
		}
	}
	if len(ends) != 2 || ends[0] != "first" || ends[1] != "second" {
		t.Fatalf("summaries = %q", ends)
	}
}
