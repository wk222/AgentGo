package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"agentgo/internal/governance"
	"agentgo/internal/tools"
)

var declareSpillE2ETools = sync.OnceFunc(func() {
	tools.Declare(tools.Spec{Name: "run_suite", Source: "spill-e2e-test", Static: true, Mutating: true, Risk: governance.RiskMedium})
})

// suiteResult is what a command tool answers: execute_bash returns the same three fields.
type suiteResult struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
}

func call(id, name, args string) map[string]any {
	return map[string]any{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{
		"id": id, "type": "function", "function": map[string]string{"name": name, "arguments": args},
	}}}
}

// The whole round trip of a noisy command, through the Runner as the desktop drives it: the tool answers with a
// failing test run of 93 KB; the model is sent a preview that names what failed; the model asks for lines the
// preview left out and gets them. The parts were tested one by one; this checks them together, including who
// may read a spill (fetch_spill_content only serves the session that made it).
func TestANoisyCommandIsReadableThroughItsPreviewAndTheSpill(t *testing.T) {
	t.Setenv("AGENTGO_LLM_API", "chat")
	declareSpillE2ETools()
	text, _ := failingTestRun()

	registry := tools.NewRegistry()
	suite, err := utils.InferTool("run_suite", "Runs the test suite.", func(context.Context, struct{}) (suiteResult, error) {
		return suiteResult{Stdout: text, ExitCode: 1}, nil
	})
	require.NoError(t, err)
	registry.AddTool(suite)
	_, db := testRuntimeStore(t, filepath.Join(t.TempDir(), "spill-e2e.db"))
	runner := contextEntryRunner(t, registry, db)

	id := regexp.MustCompile(`spill_[0-9a-f]+`)
	up := newFakeUpstream(t, func(body string) map[string]any {
		switch toolResults(body) {
		case 0:
			return call("call-suite", "run_suite", "{}")
		case 1:
			args, _ := json.Marshal(map[string]any{"spill_id": id.FindString(body), "regex_filter": `pkg2000\b`})
			return call("call-fetch", "fetch_spill_content", string(args))
		default:
			return say("done")
		}
	})
	cfg := LLMSettings{APIBase: up.srv.URL + "/v1", APIKey: "test", Model: "spill-e2e"}

	_, err = runner.Generate(context.Background(), cfg, "sess-spill-e2e", "run the suite and tell me what fails", nil)
	require.NoError(t, err)

	up.mu.Lock()
	bodies := append([]string(nil), up.bodies...)
	up.mu.Unlock()
	// Not require.Len: on failure it would print every request body, 100 KB each.
	require.Equal(t, 3, len(bodies), "want three requests (run the suite, read the preview and fetch, answer); a fourth is a summary of the whole output")

	// The bodies are 100 KB each, so the checks are plain booleans: a failing assert.Contains would print one.
	afterSuite := bodies[1]
	assert.True(t, strings.Contains(afterSuite, "look like failures"), "the model was not told what failed")
	assert.True(t, strings.Contains(afterSuite, "TestListInsert"))
	assert.False(t, strings.Contains(afterSuite, "gods/pkg2000"), "the whole output went to the model")
	assert.Less(t, len(afterSuite), len(text)/2)

	afterFetch := bodies[2]
	assert.False(t, strings.Contains(afterFetch, "unavailable in this session"), "the session that made the spill was refused its own lines")
	assert.True(t, strings.Contains(afterFetch, "gods/pkg2000"), "the line the model asked for did not come back")
}

// Some models write a number as a string: {"limit_lines":"102"}. The tool takes an int, so the call used to fail
// with a decode error, twice in a row in the run this is taken from, before the model tried a bare number. The
// tool's own schema says integer, so a string that spells an integer there is read as that integer.
func TestAModelThatWritesNumbersAsStringsCanStillReadASpill(t *testing.T) {
	t.Setenv("AGENTGO_LLM_API", "chat")
	declareSpillE2ETools()
	text, _ := failingTestRun()

	registry := tools.NewRegistry()
	suite, err := utils.InferTool("run_suite", "Runs the test suite.", func(context.Context, struct{}) (suiteResult, error) {
		return suiteResult{Stdout: text, ExitCode: 1}, nil
	})
	require.NoError(t, err)
	registry.AddTool(suite)
	_, db := testRuntimeStore(t, filepath.Join(t.TempDir(), "spill-strings.db"))
	runner := contextEntryRunner(t, registry, db)

	id := regexp.MustCompile(`spill_[0-9a-f]+`)
	up := newFakeUpstream(t, func(body string) map[string]any {
		switch toolResults(body) {
		case 0:
			return call("call-suite", "run_suite", "{}")
		case 1:
			args, _ := json.Marshal(map[string]any{"spill_id": id.FindString(body), "regex_filter": `pkg2000\b`, "offset_line": "1", "limit_lines": "5"})
			return call("call-fetch", "fetch_spill_content", string(args))
		default:
			return say("done")
		}
	})
	cfg := LLMSettings{APIBase: up.srv.URL + "/v1", APIKey: "test", Model: "spill-strings"}

	_, err = runner.Generate(context.Background(), cfg, "sess-spill-strings", "run the suite and tell me what fails", nil)
	require.NoError(t, err)

	up.mu.Lock()
	bodies := append([]string(nil), up.bodies...)
	up.mu.Unlock()
	require.GreaterOrEqual(t, len(bodies), 3, "the run stopped before the model saw what its fetch returned")

	afterFetch := bodies[2]
	assert.False(t, strings.Contains(afterFetch, "failed to unmarshal"), "the tool refused a number written as a string")
	assert.True(t, strings.Contains(afterFetch, "gods/pkg2000"), "the line the model asked for did not come back")
}
