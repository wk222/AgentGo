package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"agentgo/internal/spill"
	"agentgo/internal/tools"
)

// A command's result is one line of JSON: {"stdout": "...", "stderr": "...", "exit_code": N}. A live run of a
// coding task showed what that did to the spill: a failing `go test ./...` of 662 KB went to the conversation
// whole, because the spill looked for lines in an object that has none. These tests use that shape.

type countingSpillStore struct {
	spill.Store
	saves int
	err   error
}

func (c *countingSpillStore) Save(ctx context.Context, sessionID, toolCallID, toolName string, raw []byte) (*spill.SpillRecord, error) {
	if c.err != nil {
		return nil, c.err
	}
	c.saves++
	return c.Store.Save(ctx, sessionID, toolCallID, toolName, raw)
}

func newCountingSpill(t *testing.T) (*SpillMiddleware, *countingSpillStore) {
	t.Helper()
	inner, err := BuildDefaultSpillStore(t.TempDir())
	require.NoError(t, err)
	store := &countingSpillStore{Store: inner}
	mw, err := NewSpillMiddleware(store)
	require.NoError(t, err)
	return mw, store
}

// offloadResult runs the middleware over one tool result, found by the name of the call that made it.
func offloadResult(t *testing.T, mw *SpillMiddleware, tool, content string) string {
	t.Helper()
	msgs := []*schema.Message{
		schema.UserMessage("run it"),
		schema.AssistantMessage("", []schema.ToolCall{{ID: "call_1", Function: schema.FunctionCall{Name: tool, Arguments: "{}"}}}),
		{Role: schema.Tool, ToolCallID: "call_1", Content: content},
	}
	_, out, err := mw.BeforeModelRewriteState(context.Background(), &adk.TypedChatModelAgentState[*schema.Message]{Messages: msgs}, nil)
	require.NoError(t, err)
	return out.Messages[len(out.Messages)-1].Content
}

func numberedLines(n int, format string) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, format+"\n", i)
	}
	return b.String()
}

// commandResult is what the shell tool answers, key for key (TestTheShellToolsResultHasTheShapeTheSpillReads
// keeps this honest).
func commandResult(stdout, stderr string, exit int) string {
	raw, _ := json.Marshal(struct {
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
		ExitCode int    `json:"exit_code"`
	}{stdout, stderr, exit})
	return string(raw)
}

func TestTheShellToolsResultHasTheShapeTheSpillReads(t *testing.T) {
	// The command only prints a file, so that cmd, PowerShell and sh all run it the same way.
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "big.txt"), []byte(numberedLines(3000, "line %d")), 0o644))
	reg := tools.NewRegistry()
	require.NoError(t, tools.RegisterWorkspaceBoundTools(reg, root))
	command := "cat big.txt"
	if runtime.GOOS == "windows" {
		command = "type big.txt"
	}
	args, _ := json.Marshal(map[string]string{"command": command})
	raw, err := reg.InvokeJSON(context.Background(), "execute_bash", string(args))
	if err != nil {
		t.Skipf("no shell to run the command here: %v", err)
	}
	require.Equal(t, 1, strings.Count(raw, "\n")+1, "the result is expected on one physical line; if the tool changed, this test and the spill no longer describe the live defect")
	require.Greater(t, len(raw), defaultSpillMaxBytes, "the command did not print 3000 lines; its result: %s", raw)
	var shell struct {
		Stdout   string `json:"stdout"`
		ExitCode int    `json:"exit_code"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &shell))
	require.Contains(t, shell.Stdout, "line 3000")

	mw, store := newCountingSpill(t)
	got := offloadResult(t, mw, "execute_bash", raw)
	assert.Contains(t, got, "[Offloaded to spill store: spill_", "a 3000-line command output went to the model whole")
	assert.Less(t, len(got), len(raw)/4)
	assert.Equal(t, 1, store.saves)

	var after struct {
		Stdout   string `json:"stdout"`
		ExitCode int    `json:"exit_code"`
	}
	require.NoError(t, json.Unmarshal([]byte(got), &after), "the preview must still be the JSON object the model was promised")
	assert.Equal(t, shell.ExitCode, after.ExitCode)
	assert.Contains(t, after.Stdout, "line 1")

	id := regexp.MustCompile(`spill_[0-9a-f]+`).FindString(got)
	require.NotEmpty(t, id)
	page, err := store.Fetch(context.Background(), id, spill.FetchOptions{OffsetLine: 2999, LimitLines: 2})
	require.NoError(t, err)
	assert.Contains(t, page.Content, "line 2999", "the whole of stdout, one line per line, is what the model can page through")
	assert.GreaterOrEqual(t, page.TotalLines, 3000)
}

func TestAnOffloadedCommandResultKeepsTheRestOfTheObject(t *testing.T) {
	mw, _ := newCountingSpill(t)
	stdout, err := json.Marshal(numberedLines(2000, "ok   \tpkg/%d\t0.04s"))
	require.NoError(t, err)
	raw := `{"stdout":` + string(stdout) + `,"stderr":"warn: a\u003cb \u0026 c\u003ed\n","exit_code":3,"message":"done"}`

	got := offloadResult(t, mw, "execute_bash", raw)

	assert.Contains(t, got, `"stderr":"warn: a\u003cb \u0026 c\u003ed\n","exit_code":3,"message":"done"}`, "the fields that were not moved changed")
	assert.True(t, strings.HasPrefix(got, `{"stdout":"`))
	assert.Contains(t, got, "[Offloaded to spill store: spill_")
	assert.Less(t, len(got), 3000)
}

func TestACommandResultIsOffloadedOnce(t *testing.T) {
	mw, store := newCountingSpill(t)
	raw := commandResult(numberedLines(2000, "--- FAIL: TestCase%d"), "", 1)

	first := offloadResult(t, mw, "execute_bash", raw)
	second := offloadResult(t, mw, "execute_bash", first)

	assert.Equal(t, first, second)
	assert.Equal(t, 1, store.saves, "the same output was written to disk again on the next model call")
}

// Each of these is over the size at which the spill looks at an output, so that "left alone" is the decision of
// the field logic and not of the size gate.
func TestOnlyCommandOutputFieldsAreLookedInto(t *testing.T) {
	big := numberedLines(2000, "    func%d() {}")
	fileRead, err := json.Marshal(map[string]string{"path": "a.go", "content": big})
	require.NoError(t, err)
	cases := map[string]string{
		"a file read whose text is the bulk": string(fileRead),
		"stdout that is not text":            `{"stdout":12345,"message":"` + strings.Repeat("x", 7000) + `"}`,
		"a list":                             "[" + commandResult(big, "", 0) + "]",
		"damaged json":                       commandResult(big, "", 0)[:20_000],
		"text after the object":              commandResult(big, "", 0) + " trailing",
		"stdout of a single long line":       commandResult(strings.Repeat("x", 100_000), "", 0),
		"a command that printed little":      commandResult("done\n", "", 0),
	}
	mw, store := newCountingSpill(t)
	for name, raw := range cases {
		assert.Equal(t, raw, offloadResult(t, mw, "execute_bash", raw), name)
	}
	assert.Zero(t, store.saves)
}

func TestStderrAndStdoutAreOffloadedSeparately(t *testing.T) {
	mw, store := newCountingSpill(t)
	raw := commandResult(numberedLines(1500, "out %d"), numberedLines(1500, "err %d"), 2)

	got := offloadResult(t, mw, "execute_bash", raw)

	assert.Equal(t, 2, store.saves)
	assert.Equal(t, 2, strings.Count(got, "[Offloaded to spill store: spill_"))
}

// A test run of thousands of lines: the model has to learn from the preview what failed and where to read on.
func failingTestRun() (text string, failureLines map[int]string) {
	var b strings.Builder
	failureLines = map[int]string{}
	line := 0
	add := func(format string, args ...any) {
		line++
		fmt.Fprintf(&b, format+"\n", args...)
	}
	for i := 0; i < 4000; i++ {
		switch i {
		case 1500:
			failureLines[line+1] = "--- FAIL: TestListInsert (0.00s)"
			add("--- FAIL: TestListInsert (0.00s)")
			add("    list_test.go:21: want [a b c], got [a b b]")
			add("FAIL")
			add("FAIL\tgods/lists/arraylist\t0.051s")
		case 3000:
			failureLines[line+1] = "panic: runtime error: index out of range [3] with length 3"
			add("panic: runtime error: index out of range [3] with length 3")
			add("goroutine 18 [running]:")
		}
		add("ok  \tgods/pkg%d\t0.01s", i)
	}
	return b.String(), failureLines
}

func TestThePreviewOfACommandKeepsTheLinesThatSayWhatFailed(t *testing.T) {
	text, failures := failingTestRun()
	mw, store := newCountingSpill(t)

	got := offloadResult(t, mw, "execute_bash", commandResult(text, "", 1))

	var shown struct {
		Stdout string `json:"stdout"`
	}
	require.NoError(t, json.Unmarshal([]byte(got), &shown))
	assert.Less(t, len(got), 4000)
	assert.Contains(t, shown.Stdout, "list_test.go:21: want [a b c], got [a b b]")
	assert.Contains(t, shown.Stdout, "FAIL\tgods/lists/arraylist")
	assert.Contains(t, shown.Stdout, "panic: runtime error: index out of range")
	assert.Contains(t, shown.Stdout, "look like failures")
	assert.Contains(t, shown.Stdout, "gods/pkg3999", "the end of the output is shown")

	// The number in front of a line is the one fetch_spill_content reads it at.
	id := regexp.MustCompile(`spill_[0-9a-f]+`).FindString(got)
	require.NotEmpty(t, id)
	for number, want := range failures {
		assert.Contains(t, shown.Stdout, fmt.Sprintf("%6d | %s", number, want))
		page, err := store.Fetch(context.Background(), id, spill.FetchOptions{OffsetLine: number, LimitLines: 1})
		require.NoError(t, err)
		assert.Contains(t, page.Content, want, "line %d of the stored output is not the one the preview names", number)
	}
}

func TestAPreviewSaysWhenThereAreMoreFailuresThanItShows(t *testing.T) {
	mw, _ := newCountingSpill(t)
	got := offloadResult(t, mw, "execute_bash", commandResult(numberedLines(300, "--- FAIL: TestCase%d"), "", 1))

	assert.Contains(t, got, fmt.Sprintf("(%d, the first %d shown)", 300-commandHeadLines-commandTailLines, commandSignalLines))
	// What is shown of the omitted part is the signal lines and, after the last, the lines that follow it.
	assert.Equal(t, commandSignalLines+commandSignalContext, strings.Count(got, `--- FAIL: TestCase`)-commandHeadLines-commandTailLines)
}

func TestAReportOfNoFailuresIsNotAFailure(t *testing.T) {
	mw, _ := newCountingSpill(t)
	var b strings.Builder
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&b, "checked file %d: 0 errors, failures: 0, no errors found\n", i)
	}
	got := offloadResult(t, mw, "execute_bash", commandResult(b.String(), "", 0))

	assert.Contains(t, got, "[Offloaded to spill store: spill_")
	assert.NotContains(t, got, "look like failures")
}

func TestAWindowsOutputPreviewHasNoCarriageReturns(t *testing.T) {
	mw, _ := newCountingSpill(t)
	text := strings.ReplaceAll(numberedLines(2000, "--- FAIL: TestCase%d"), "\n", "\r\n")
	got := offloadResult(t, mw, "execute_bash", commandResult(text, "", 1))

	assert.Contains(t, got, "[Offloaded to spill store: spill_")
	assert.NotContains(t, got, `\r`)
	assert.Contains(t, got, fmt.Sprintf("%d lines", 2000))
}

func TestAnOutputThatCannotBeOffloadedIsReportedOnce(t *testing.T) {
	var logged bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logged)
	defer log.SetOutput(previous)
	spillFailuresSeen.Range(func(k, _ any) bool { spillFailuresSeen.Delete(k); return true })

	mw, store := newCountingSpill(t)
	store.err = errors.New("spill: invalid session directory")
	raw := commandResult(numberedLines(2000, "--- FAIL: TestCase%d"), "", 1)
	plain := numberedLines(2000, "--- FAIL: TestCase%d")

	assert.Equal(t, raw, offloadResult(t, mw, "execute_bash", raw))
	assert.Equal(t, plain, offloadResult(t, mw, "execute_bash", plain))

	assert.Equal(t, 1, strings.Count(logged.String(), "[spill] cannot offload"), "the failure was not reported, or was reported every time: %q", logged.String())
	assert.Contains(t, logged.String(), "invalid session directory")
}
