package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// viewWindow is shaped like what code_view returns: a header, numbered lines, and where to continue.
func viewWindow(lines, width int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "/work/server.py (lines 1-%d)\n", lines)
	for i := 1; i <= lines; i++ {
		fmt.Fprintf(&b, "%6d\t%s\n", i, strings.Repeat("x", width))
	}
	fmt.Fprintf(&b, "... the file continues; call view again with offset=%d\n", lines)
	return b.String()
}

func spillOf(t *testing.T, name, content string, withCall bool) string {
	t.Helper()
	store, err := BuildDefaultSpillStore(t.TempDir())
	require.NoError(t, err)
	mw, err := NewSpillMiddleware(store)
	require.NoError(t, err)

	msgs := []*schema.Message{schema.UserMessage("read it")}
	tm := &schema.Message{Role: schema.Tool, Name: name, ToolCallID: "call_1", Content: content}
	if withCall {
		tm.Name = ""
		msgs = append(msgs, schema.AssistantMessage("", []schema.ToolCall{{ID: "call_1", Function: schema.FunctionCall{Name: name, Arguments: "{}"}}}))
	}
	msgs = append(msgs, tm)
	_, out, err := mw.BeforeModelRewriteState(context.Background(), &adk.TypedChatModelAgentState[*schema.Message]{Messages: msgs}, nil)
	require.NoError(t, err)
	return out.Messages[len(out.Messages)-1].Content
}

// A default window of 200 lines is more than 50 lines and still comes to a few KB.
func TestAViewWindowStaysWholeInTheConversation(t *testing.T) {
	win := viewWindow(200, 60)
	require.Greater(t, strings.Count(win, "\n"), defaultSpillMaxLines, "the fixture must be over the general line limit")
	assert.Equal(t, win, spillOf(t, "code_view", win, false), "the lines the model asked for were replaced by a preview")
}

func TestAViewResultIsRecognisedByTheCallWhenItCarriesNoName(t *testing.T) {
	win := viewWindow(200, 60)
	assert.Equal(t, win, spillOf(t, "code_view", win, true))
}

func TestAViewWindowPastTheByteLimitIsStillOffloaded(t *testing.T) {
	win := viewWindow(200, 300)
	require.Greater(t, len(win), pagedReaders["code_view"], "the fixture must be over the reader's limit")
	got := spillOf(t, "code_view", win, false)
	assert.Contains(t, got, "[Offloaded to spill store: spill_")
	assert.Less(t, len(got), len(win))
}

func TestOnlyTheReadersThatPageThemselvesAreExempt(t *testing.T) {
	win := viewWindow(200, 60)
	for _, name := range []string{"code_grep", "code_glob", "execute_bash", "web_fetch"} {
		assert.Contains(t, spillOf(t, name, win, false), "[Offloaded to spill store: spill_", "%s output of the same size must still be offloaded", name)
	}
}
