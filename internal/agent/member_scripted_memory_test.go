package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"agentgo/internal/memory"
)

// An app or tool member makes one fixed call and answers with what comes back: looking up memories for its call
// marker finds nothing, and its answer (a data dump) is not worth remembering. An agent member keeps its memory.
func TestScriptedMembersRunWithoutTheMemoryMiddleware(t *testing.T) {
	store, err := memory.NewSQLiteStore(":memory:")
	require.NoError(t, err)
	defer store.DB().Close()
	r := newPipelineTestRunner(t)
	r.memMW = NewMemoryMiddleware(memory.NewPipeline(store))

	count := func(ctx context.Context) int {
		hs, err := r.BuildADKHandlers(ctx, nil)
		require.NoError(t, err)
		return countOfType(handlerTypeNames(hs), "MemoryMiddleware")
	}
	require.Equal(t, 1, count(context.Background()), "the main agent keeps its memory")
	agentRun := withMember(context.Background(), memberIdentity{Parent: "p", ID: "m1", Name: "复核员", Chain: []string{"m1"}})
	require.Equal(t, 1, count(agentRun), "an agent member keeps its memory")
	scriptedRun := withMember(context.Background(), memberIdentity{Parent: "p", ID: "m2", Name: "取数（工具）", Chain: []string{"m2"}, Scripted: true})
	require.Equal(t, 0, count(scriptedRun), "a scripted member has nothing to recall or remember")
}

func TestAMemberRunKnowsItIsScriptedFromItsDefinition(t *testing.T) {
	require.True(t, SubagentDef{Kind: SubagentKindTool}.Scripted())
	require.True(t, SubagentDef{Kind: SubagentKindApp}.Scripted())
	require.False(t, SubagentDef{}.Scripted())
}
