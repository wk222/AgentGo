package agent

import (
	"bytes"
	"context"
	"log"
	"strings"
	"sync/atomic"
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

// countingEngine counts the memory lookups (the prompt context the middleware asks for before each model call) a run makes and passes them on to the real engine.
type countingEngine struct {
	memory.Engine
	recalls atomic.Int32
}

func (c *countingEngine) ContextPrompt(ctx context.Context, sessionID string) (string, error) {
	c.recalls.Add(1)
	return c.Engine.ContextPrompt(ctx, sessionID)
}

// The whole member run, not just the handler list: a tool member's run makes no memory lookup (no "[memory] DEGRADE"
// line either), while an agent member's run on the same runner still does. It does not depend on another test.
func TestAToolMemberRunMakesNoMemoryLookupButAnAgentMembersRunStillDoes(t *testing.T) {
	store, err := memory.NewSQLiteStore(":memory:")
	require.NoError(t, err)
	defer store.DB().Close()
	eng := &countingEngine{Engine: memory.NewPipeline(store)}

	g := newAppMemberRig(t, false)
	g.runner.memMW = NewMemoryMiddleware(eng)
	ctx := context.Background()

	var logs bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(prev) })

	toolMember, err := g.reg.Upsert(ctx, SubagentDef{Name: "取数工具", Enabled: true, Kind: SubagentKindTool, Tool: "probe_data", Args: `{"dataset":"d"}`})
	require.NoError(t, err)
	report, _, err := g.runner.runSubagent(ctx, g.cfg, "mgr-mem-tool", toolMember, `{}`, "")
	require.NoError(t, err)
	require.Contains(t, report, "67.5%", "the member still did its call")
	require.Equal(t, int32(0), eng.recalls.Load(), "a tool member's run must not look anything up")
	require.NotContains(t, logs.String(), "[memory] DEGRADE")

	up := newFakeUpstream(t, func(string) map[string]any {
		return map[string]any{"role": "assistant", "content": "复核完成"}
	})
	cfg := LLMSettings{APIBase: up.srv.URL + "/v1", APIKey: "test", Model: "member"}
	agentMember, err := g.reg.Upsert(ctx, SubagentDef{Name: "复核员", SystemPrompt: "复核数字", Enabled: true})
	require.NoError(t, err)
	report, _, err = g.runner.runSubagent(ctx, cfg, "mgr-mem-agent", agentMember, "核对一下", "")
	require.NoError(t, err)
	require.True(t, strings.Contains(report, "复核完成"), report)
	require.Greater(t, eng.recalls.Load(), int32(0), "an agent member keeps its memory")
}