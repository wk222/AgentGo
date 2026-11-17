package tools

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/google/uuid"

	"agentgo/internal/interactive"
)

// SubmitPlanTool is the name the model calls. The mode policy offers it in the planning canvas only.
const SubmitPlanTool = "submit_plan"

// PlanApprovedAnswer is what the plan card answers when the user approves. Any other answer is the user's feedback.
const PlanApprovedAnswer = "approve"

// maxPlanChars bounds one submitted plan. A plan the person has to read and approve is a page or two; anything much
// longer is a document. It is also stored with the conversation as the question's prompt.
const maxPlanChars = 20000

// maxPlanFiles bounds the list of key files shown on the plan card.
const maxPlanFiles = 20

type submitPlanInput struct {
	Title string   `json:"title" jsonschema:"description=Short title of the plan (a few words)"`
	Plan  string   `json:"plan" jsonschema:"description=The plan in Markdown: the goal, the steps in order, what will be created or changed, and risks or open points. Only the approach you recommend."`
	Files []string `json:"files,omitempty" jsonschema:"description=Optional: the key files or folders the plan reads or changes"`
}

type submitPlanOutput struct {
	Status  string `json:"status"` // approved, changes_requested or rejected
	Message string `json:"message"`
}

const (
	// planApproved ends the planning turn: this canvas cannot change anything, the host starts the work afterwards.
	planApproved = "The user approved the plan. End your turn with one short sentence: the work itself starts in the next turn, " +
		"outside plan mode. Do not repeat the plan and do not start executing here."
	planNoDecision = "The user did not approve the plan and gave no reason. Ask what should change with ask_user, or end your turn."
)

func planFeedback(text string) string {
	return "The user did not approve the plan yet and wants this changed:\n" + text +
		"\nRevise the plan with that and call submit_plan again with the full revised plan."
}

// checkPlan reports why a plan cannot be handed over, if it cannot.
func checkPlan(in submitPlanInput) (submitPlanOutput, bool) {
	plan := strings.TrimSpace(in.Plan)
	if plan == "" {
		return submitPlanOutput{Status: "rejected", Message: "The plan is empty. Write it in Markdown and call submit_plan again."}, true
	}
	if n := utf8.RuneCountInString(plan); n > maxPlanChars {
		return submitPlanOutput{
			Status:  "rejected",
			Message: fmt.Sprintf("The plan is too long (%d characters, at most %d). Keep only the approach you recommend and call submit_plan again.", n, maxPlanChars),
		}, true
	}
	return submitPlanOutput{}, false
}

// planPayload is the plan as a question waiting for an answer. It is a question for every part of the host that
// handles pauses (Tool is what marks one, also after a checkpoint round trip), told apart by its Kind. A host with a
// card of its own for plans (Mate) shows that; any other shows a question with one choice, the approval, and a free
// text field for what to change, so a plan can be approved everywhere.
func planPayload(in submitPlanInput) interactive.QuestionPayload {
	var files []string
	for _, f := range in.Files {
		if f = strings.TrimSpace(f); f != "" && len(files) < maxPlanFiles {
			files = append(files, f)
		}
	}
	return interactive.QuestionPayload{
		Tool: "ask_user", Kind: interactive.KindPlan,
		Title: strings.TrimSpace(in.Title), Prompt: strings.TrimSpace(in.Plan), Files: files,
		Choices:  []interactive.Choice{{ID: PlanApprovedAnswer, Label: "批准并开始执行"}},
		FreeText: true, QuestionID: uuid.NewString(),
	}
}

// planOutcome turns the user's answer into what the model reads back: only the exact approval approves.
func planOutcome(answer string) submitPlanOutput {
	switch a := strings.TrimSpace(answer); a {
	case PlanApprovedAnswer:
		return submitPlanOutput{Status: "approved", Message: planApproved}
	case "", "{}":
		return submitPlanOutput{Status: "changes_requested", Message: planNoDecision}
	default:
		return submitPlanOutput{Status: "changes_requested", Message: planFeedback(a)}
	}
}

// registerSubmitPlan registers the tool. Like ask_user it pauses the run: the plan shows up as a card, and the call
// returns once the user approves it or says what to change.
func registerSubmitPlan(r *Registry) error {
	t, err := utils.InferTool(SubmitPlanTool,
		"Hand a finished plan to the user and wait for the decision: the call returns once the user approves the plan or says what to change. "+
			"Use it in plan mode (the read-only canvas) when the approach is settled; nothing is executed before the user approves.",
		func(ctx context.Context, in submitPlanInput) (submitPlanOutput, error) {
			if wasInterrupted, _, _ := tool.GetInterruptState[any](ctx); !wasInterrupted {
				if rejected, bad := checkPlan(in); bad {
					return rejected, nil
				}
				payload := planPayload(in)
				interactive.Register(payload)
				return submitPlanOutput{}, tool.Interrupt(ctx, payload)
			}
			if isResume, hasData, answer := tool.GetResumeContext[string](ctx); isResume && hasData {
				return planOutcome(answer), nil
			}
			return planOutcome(""), nil
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}
