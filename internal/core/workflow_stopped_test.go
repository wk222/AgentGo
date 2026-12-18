package core

import (
	"strings"
	"testing"

	"agentgo/internal/agent"
)

// A workflow step whose agent stopped for the person has not run; handing on its empty text would make it look done.
func TestWorkflowStepFailsWhenItsAgentStoppedForTheUser(t *testing.T) {
	if stoppedForPerson(nil) != nil || stoppedForPerson(&agent.RunResult{Content: "ok"}) != nil {
		t.Fatal("a finished run is not an error")
	}
	err := stoppedForPerson(&agent.RunResult{PendingApproval: &agent.PendingApproval{ToolName: "execute_bash"}})
	if err == nil || !strings.Contains(err.Error(), "execute_bash") {
		t.Fatalf("err = %v", err)
	}
}
