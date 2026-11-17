package bridge

import (
	"encoding/json"
	"testing"

	"agentgo/internal/agent"
	"agentgo/internal/interactive"
)

// A question card has to carry the whole question. ask_user pauses with only the prompt text as its "arguments", and
// the card (and the resume that rebuilds the question from the card) used to lose the options and the multiple /
// free-text flags, so a question with choices showed up as a bare text box.
func TestPendingQuestionKeepsItsChoices(t *testing.T) {
	rt := boot(t)
	q := &interactive.QuestionPayload{
		Tool: "ask_user", Prompt: "Which format?", FreeText: true, QuestionID: "q1",
		Choices: []interactive.Choice{{ID: "word", Label: "Word"}, {ID: "md", Label: "Markdown"}},
	}
	m := rt.registerPending("s1", "make the minutes", &agent.PendingApproval{
		InterruptID: "i1", ApprovalID: "i1", ToolName: "ask_user", Arguments: q.Prompt, Question: q,
	})
	if m.Type != "question" || m.Content != q.Prompt {
		t.Fatalf("not a question card: type=%q content=%q", m.Type, m.Content)
	}
	var got interactive.QuestionPayload
	if err := json.Unmarshal([]byte(m.Arguments), &got); err != nil {
		t.Fatalf("the card's arguments are not the question: %q (%v)", m.Arguments, err)
	}
	if len(got.Choices) != 2 || got.Choices[0].ID != "word" || got.Choices[1].Label != "Markdown" || !got.FreeText {
		t.Errorf("the question lost its options: %+v", got)
	}
}
