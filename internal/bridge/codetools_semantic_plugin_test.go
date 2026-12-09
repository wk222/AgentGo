package bridge

import (
	"context"
	"testing"
)

func TestSemanticIndexToolIsOptIn(t *testing.T) {
	t.Setenv("AGENTGO_CODE_SEMANTIC_INDEX", "0")
	_, offReg, _ := newCodetoolsService(t, t.TempDir())
	for _, bt := range offReg.GetAllTools() {
		info, _ := bt.Info(context.Background())
		if info != nil && info.Name == "code_semantic_search" {
			t.Fatal("code_semantic_search registered while AGENTGO_CODE_SEMANTIC_INDEX=0")
		}
	}

	t.Setenv("AGENTGO_CODE_SEMANTIC_INDEX", "1")
	_, onReg, _ := newCodetoolsService(t, t.TempDir())
	registryTool(t, onReg, "code_semantic_search")
}
