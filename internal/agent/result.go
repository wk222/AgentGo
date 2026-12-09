package agent

import (
	"agentgo/internal/governance"
	"agentgo/internal/interactive"
)

// RunResult is the outcome of a ReAct turn (sync or stream).
type RunResult struct {
	Content         string
	PendingApproval *PendingApproval
	UsedTools       bool
}

// PendingApproval mirrors governance.RunPause / tool.Interrupt for bridge DTO mapping.
type PendingApproval struct {
	ApprovalID  string // governance queue id when tool approval
	InterruptID string // Eino checkpoint interrupt id for ResumeWithParams
	ToolName    string
	Arguments   string
	// Kind says what is being resumed, for a pause that is not a paused tool call. It
	// becomes the pending run's ResumeKind (see core.Resumer) and leaves ToolName empty.
	// A pause that really is a tool call leaves this empty and resumes through its
	// checkpoint; a pause that only asks a question about what to do next has no
	// checkpoint to return to, and calling it a tool name was the old way of saying so.
	Kind     string
	Question *interactive.QuestionPayload
	Patch    *governance.FilePatchIntent
}
