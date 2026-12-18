package agent

import (
	"strings"
	"testing"
)

func TestSubagentReportKeepsTheChildsOwnText(t *testing.T) {
	got := subagentReport(&RunResult{Content: "方案如下", UsedTools: true})
	if got != "方案如下" {
		t.Fatalf("report = %q, want the child's text untouched", got)
	}
}

// A child that did its work through tools and ended on an empty message must not read as "nothing
// happened": the parent re-dispatched the same task when it did.
func TestSubagentReportExplainsAnEmptyEndAfterToolUse(t *testing.T) {
	got := subagentReport(&RunResult{Content: "  \n", UsedTools: true})
	if !strings.Contains(got, "不要重复派发") {
		t.Fatalf("report = %q, want it to tell the parent not to dispatch again", got)
	}
}

func TestSubagentReportSaysWhenAChildStoppedForApproval(t *testing.T) {
	got := subagentReport(&RunResult{PendingApproval: &PendingApproval{ToolName: "write_file"}})
	if !strings.Contains(got, "write_file") {
		t.Fatalf("report = %q, want the blocked tool named", got)
	}
}

func TestSubagentReportForNothingAtAll(t *testing.T) {
	for _, res := range []*RunResult{nil, {}} {
		if got := subagentReport(res); got != "子智能体没有返回内容。" {
			t.Fatalf("report = %q", got)
		}
	}
}
