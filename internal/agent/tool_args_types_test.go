package agent

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"agentgo/internal/governance"
	"agentgo/internal/tools"
)

var declareScalarProbe = sync.OnceFunc(func() {
	tools.Declare(tools.Spec{Name: "scalar_probe", Source: "tool-args-types-test", Static: true, Risk: governance.RiskMedium})
})

// scalarProbeIn has one field of each kind the rewrite reads, and a string field to show that digits in a
// string stay what they are.
type scalarProbeIn struct {
	Label  string  `json:"label"`
	Limit  int     `json:"limit,omitempty"`
	Offset int     `json:"offset,omitempty"`
	Ratio  float64 `json:"ratio,omitempty"`
	Dry    bool    `json:"dry,omitempty"`
}

// scalarProbe is built the way the real tools are (utils.InferTool), so the schema it declares is the one a
// real tool would declare, and it answers with what it decoded.
func scalarProbe(t *testing.T) tool.InvokableTool {
	t.Helper()
	probe, err := utils.InferTool("scalar_probe", "Answers with the arguments it decoded.",
		func(_ context.Context, in scalarProbeIn) (scalarProbeIn, error) { return in, nil })
	require.NoError(t, err)
	return probe
}

func probeEndpoint(probe tool.InvokableTool) adk.InvokableToolCallEndpoint {
	return func(ctx context.Context, args string, opts ...tool.Option) (string, error) {
		return probe.InvokableRun(ctx, args, opts...)
	}
}

// runProbe sends args through the repair step, with the given types known, into the real tool.
func runProbe(t *testing.T, kinds *argKindRegistry, args string) (scalarProbeIn, error) {
	t.Helper()
	fn := wrapHealInvokableEndpointWith(probeEndpoint(scalarProbe(t)), &adk.ToolContext{Name: "scalar_probe"}, kinds)
	out, err := fn(context.Background(), args)
	var got scalarProbeIn
	if err == nil {
		require.NoError(t, json.Unmarshal([]byte(out), &got))
	}
	return got, err
}

func loadedProbeKinds(t *testing.T) *argKindRegistry {
	t.Helper()
	kinds := &argKindRegistry{}
	kinds.load(context.Background(), []tool.BaseTool{scalarProbe(t)})
	return kinds
}

func TestANumberOrFlagWrittenAsAStringIsReadAsWhatTheSchemaDeclares(t *testing.T) {
	got, err := runProbe(t, loadedProbeKinds(t), `{"label":"12345","limit":"102","offset":" -7 ","ratio":"0.5","dry":"True"}`)
	require.NoError(t, err)
	// label is declared as a string, so its digits stay a string; the four others were written as strings and
	// are declared as integer, integer, number and boolean.
	assert.Equal(t, scalarProbeIn{Label: "12345", Limit: 102, Offset: -7, Ratio: 0.5, Dry: true}, got)
}

func TestNothingIsConvertedForATypeThatIsNotKnown(t *testing.T) {
	for name, kinds := range map[string]*argKindRegistry{"no registry": nil, "empty registry": {}} {
		_, err := runProbe(t, kinds, `{"limit":"102"}`)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "limit", name)
	}
	// A tool the registry has not seen under that name is not converted either.
	fn := wrapHealInvokableEndpointWith(probeEndpoint(scalarProbe(t)), &adk.ToolContext{Name: "another_tool"}, loadedProbeKinds(t))
	_, err := fn(context.Background(), `{"limit":"102"}`)
	require.Error(t, err)
}

// What is not exactly a number or a flag is the tool's to refuse. Guessing would turn "1e3" or "007" into
// something the model did not write.
func TestAStringThatIsNotExactlyAScalarIsLeftForTheToolToRefuse(t *testing.T) {
	kinds := loadedProbeKinds(t)
	for _, in := range []string{
		`{"limit":"many"}`, `{"limit":""}`, `{"limit":"1e3"}`, `{"limit":"1.5"}`, `{"limit":"+5"}`, `{"limit":"007"}`,
		`{"limit":"99999999999999999999"}`, `{"limit":"0x10"}`, `{"limit":"1,000"}`,
		`{"ratio":"NaN"}`, `{"ratio":".5"}`, `{"ratio":"Infinity"}`,
		`{"dry":"yes"}`, `{"dry":"1"}`, `{"dry":""}`,
	} {
		assert.Equal(t, in, kinds.coerce("scalar_probe", in), "rewritten: %s", in)
		_, err := runProbe(t, kinds, in)
		assert.Error(t, err, "the tool accepted %s", in)
	}
	// Not a string at all: nothing to convert, and null stays null.
	for _, in := range []string{`{"limit":null}`, `{"limit":[1]}`, `{"dry":{"a":1}}`} {
		assert.Equal(t, in, kinds.coerce("scalar_probe", in), "rewritten: %s", in)
	}
}

func TestArgumentsThatNeedNoChangeArriveByteForByte(t *testing.T) {
	kinds := loadedProbeKinds(t)
	in := "{ \"limit\": 102,\n  \"label\" : \"a & b <c>\", \"dry\": true }"
	assert.Equal(t, in, kinds.coerce("scalar_probe", in))
	got, err := runProbe(t, kinds, in)
	require.NoError(t, err)
	assert.Equal(t, scalarProbeIn{Label: "a & b <c>", Limit: 102, Dry: true}, got)
}

// When a value is rewritten the rest of the text must not change meaning, and a command with && or <> in it
// must not turn into \u0026 in the approval prompt that shows these arguments.
func TestARewriteLeavesTheOtherValuesAsTheyWere(t *testing.T) {
	kinds := loadedProbeKinds(t)
	out := kinds.coerce("scalar_probe", `{"label":"a && b <c> \"q\" é","limit":"5"}`)
	assert.JSONEq(t, `{"label":"a && b <c> \"q\" é","limit":5}`, out)
	assert.Contains(t, out, `a && b <c>`)
	assert.NotContains(t, out, `\u0026`)
}

// The middleware reads the tools its agent runs with before the agent's first call, which is how a tool that
// another middleware adds (fetch_spill_content) gets its types known.
func TestTheMiddlewareLearnsTheToolsOfAnAgentBeforeItRuns(t *testing.T) {
	mw, ok := NewADKToolHealMiddleware().(*ADKToolHealMiddleware)
	require.True(t, ok)

	_, none, err := mw.BeforeAgent(context.Background(), nil)
	require.NoError(t, err)
	assert.Nil(t, none)

	runCtx := &adk.ChatModelAgentContext{Tools: []tool.BaseTool{scalarProbe(t)}}
	_, got, err := mw.BeforeAgent(context.Background(), runCtx)
	require.NoError(t, err)
	assert.Same(t, runCtx, got, "BeforeAgent must hand the agent's context back as it found it")
	assert.Len(t, got.Tools, 1)

	fn, err := mw.WrapInvokableToolCall(context.Background(), probeEndpoint(scalarProbe(t)), &adk.ToolContext{Name: "scalar_probe"})
	require.NoError(t, err)
	out, err := fn(context.Background(), `{"limit":"3"}`)
	require.NoError(t, err)
	assert.JSONEq(t, `{"label":"","limit":3}`, out)
}

// Tools that are registered but only handed to the model later (toolsearch), and the plan-execute path, which
// has no BeforeAgent, are covered by reading the registry when the handlers are built.
func TestTheRegistryOfARunnerIsReadWhenTheHandlersAreBuilt(t *testing.T) {
	declareScalarProbe()
	registry := tools.NewRegistry()
	registry.AddTool(scalarProbe(t))
	r := &Runner{toolReg: registry}

	var heal *ADKToolHealMiddleware
	for _, c := range r.toolExecutionHandlers(context.Background()).calls {
		if m, ok := c.(*ADKToolHealMiddleware); ok {
			heal = m
		}
	}
	require.NotNil(t, heal, "the heal middleware is not in the execution chain")

	fn, err := heal.WrapInvokableToolCall(context.Background(), probeEndpoint(scalarProbe(t)), &adk.ToolContext{Name: "scalar_probe"})
	require.NoError(t, err)
	out, err := fn(context.Background(), `{"limit":"3","dry":"false"}`)
	require.NoError(t, err)
	assert.JSONEq(t, `{"label":"","limit":3}`, out)
}
