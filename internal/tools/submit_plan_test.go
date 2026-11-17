package tools

import (
	"context"
	"strings"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"

	"agentgo/internal/interactive"
)

func TestCheckPlanRefusesAnEmptyOrOversizedPlanOnly(t *testing.T) {
	cases := []struct {
		name string
		in   submitPlanInput
		said string // what the model has to be able to act on; "" = accepted
	}{
		{"a plan", submitPlanInput{Title: "整理纪要", Plan: "## 目标\n整理会议纪要", Files: []string{"会议记录.txt"}}, ""},
		{"no title is fine", submitPlanInput{Plan: "1. 读记录\n2. 写纪要"}, ""},
		{"nothing", submitPlanInput{Title: "x"}, "empty"},
		{"only blanks", submitPlanInput{Plan: " \n\t "}, "empty"},
		{"exactly at the limit", submitPlanInput{Plan: strings.Repeat("字", maxPlanChars)}, ""},
		{"one over the limit", submitPlanInput{Plan: strings.Repeat("字", maxPlanChars+1)}, "too long"},
	}
	for _, c := range cases {
		out, refused := checkPlan(c.in)
		if refused != (c.said != "") {
			t.Errorf("%s: refused = %v, want %v", c.name, refused, c.said != "")
			continue
		}
		if refused && (out.Status != "rejected" || !strings.Contains(out.Message, c.said)) {
			t.Errorf("%s: got %+v, want a rejection that says %q", c.name, out, c.said)
		}
	}
}

// The plan is a question for everything in the host that handles pauses; only its kind tells it apart.
func TestAPlanIsAQuestionTheHostCanRoute(t *testing.T) {
	var many []string
	for i := 0; i < maxPlanFiles+5; i++ {
		many = append(many, "文件.txt")
	}
	q := planPayload(submitPlanInput{Title: "  整理纪要 ", Plan: "\n## 步骤\n1. 读\n2. 写\n ", Files: append([]string{" 会议记录.txt ", "", "  "}, many...)})
	if q.Tool != "ask_user" || q.Kind != interactive.KindPlan {
		t.Errorf("tool/kind = %q/%q, want a plan question", q.Tool, q.Kind)
	}
	if q.Title != "整理纪要" || q.Prompt != "## 步骤\n1. 读\n2. 写" {
		t.Errorf("title/plan were not trimmed: %q / %q", q.Title, q.Prompt)
	}
	if len(q.Files) != maxPlanFiles || q.Files[0] != "会议记录.txt" {
		t.Errorf("files = %d entries starting with %q, want %d, blanks dropped and trimmed", len(q.Files), q.Files[0], maxPlanFiles)
	}
	if !q.FreeText || q.QuestionID == "" {
		t.Errorf("a plan takes free-text feedback and needs an id: %+v", q)
	}
	// A host with no card of its own for plans still gets a button that approves it: the choice's id is the exact answer
	// the tool reads as approval.
	if len(q.Choices) != 1 || q.Choices[0].ID != PlanApprovedAnswer || q.Choices[0].Label == "" {
		t.Errorf("a plan offers one choice, the approval: %+v", q.Choices)
	}
	if got := planOutcome(q.Choices[0].ID); got.Status != "approved" {
		t.Errorf("choosing the offered approval did not approve the plan: %+v", got)
	}
	if other := planPayload(submitPlanInput{Plan: "x"}); other.QuestionID == q.QuestionID {
		t.Error("two plans share one question id")
	}
}

// Only the exact approval approves; anything else the person wrote is feedback the model has to act on.
func TestOnlyTheExactApprovalApprovesThePlan(t *testing.T) {
	for _, a := range []string{PlanApprovedAnswer, " approve\n"} {
		if got := planOutcome(a); got.Status != "approved" {
			t.Errorf("%q: status = %q, want approved", a, got.Status)
		}
	}
	got := planOutcome("第二步先问我要不要加附件")
	if got.Status != "changes_requested" || !strings.Contains(got.Message, "第二步先问我要不要加附件") {
		t.Errorf("feedback must come back to the model word for word: %+v", got)
	}
	if got := planOutcome("approve it, but add a risk section"); got.Status != "changes_requested" {
		t.Errorf("a sentence that merely starts with approve approved the plan: %+v", got)
	}
	for _, empty := range []string{"", "  ", "{}"} {
		if got := planOutcome(empty); got.Status != "changes_requested" || strings.Contains(got.Message, "approved") {
			t.Errorf("%q: an empty answer is no approval: %+v", empty, got)
		}
	}
}

// A static tool is shown directly and never deferred behind tool search; the model's tool list drops everything that is
// neither static nor dynamically allowed, which is what hid this tool before it was declared.
func TestSubmitPlanIsStaticSoItIsNeverDeferred(t *testing.T) {
	if !IsStaticTool(SubmitPlanTool) {
		t.Fatal("submit_plan is not a static tool: no mode shows it to the model")
	}
	r := NewRegistry()
	if err := registerSubmitPlan(r); err != nil {
		t.Fatal(err)
	}
	if got := r.GetDynamicToolsForMode(nil); len(got) != 0 {
		t.Errorf("submit_plan is offered through tool search (%d dynamic tools)", len(got))
	}
}

// The model sends JSON; the registered tool has to take exactly what the schema promises. A plan pauses the run (the
// call has no result until the person decides); a plan that cannot be handed over comes straight back.
func TestSubmitPlanIsAToolTheModelCanCall(t *testing.T) {
	r := NewRegistry()
	if err := registerSubmitPlan(r); err != nil {
		t.Fatal(err)
	}
	got := r.GetStaticToolsForMode(map[string]bool{SubmitPlanTool: true})
	if len(got) != 1 {
		t.Fatalf("want the one registered tool, got %d", len(got))
	}
	call, ok := got[0].(einotool.InvokableTool)
	if !ok {
		t.Fatalf("%T is not callable", got[0])
	}
	out, err := call.InvokableRun(context.Background(), `{"title":"整理纪要","plan":"  "}`)
	if err != nil || !strings.Contains(out, `"status":"rejected"`) {
		t.Fatalf("an empty plan should be refused in the tool result: %q, %v", out, err)
	}
	out, err = call.InvokableRun(context.Background(), `{"title":"整理纪要","plan":"1. 读记录\n2. 写纪要","files":["会议记录.txt"]}`)
	if err == nil {
		t.Fatalf("a plan has to pause the run for the person's decision, but it returned %q", out)
	}
}
