package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
)

// The summary middleware runs upstream of the spine, which is what bounds the request, so what it counts is what
// the middleware stack leaves in the messages. A failing test run can print 600 KB; if that is still whole when the
// summary counts the conversation, a summary of 220 000 tokens is started at the next model call. It saves
// nothing (the output sits in the recent part the summary keeps), and it runs into its time limit. That was
// every live run of a coding task whose first test run failed noisily.

// theSpillAndSummaryMiddleware returns the two middlewares of the stack, in the order the stack runs them.
func theSpillAndSummaryMiddleware(t *testing.T, base *compactionTestModel) []adk.TypedChatModelAgentMiddleware[*schema.Message] {
	t.Helper()
	ctx := WithSessionID(context.Background(), "sess-giant")
	stack, err := BuildTypedMiddlewareStack[*schema.Message](ctx, base, t.TempDir(), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var found []adk.TypedChatModelAgentMiddleware[*schema.Message]
	for _, mw := range stack {
		switch mw.(type) {
		case *SpillMiddleware, *resilientSummary[*schema.Message]:
			found = append(found, mw)
		}
	}
	if len(found) != 2 {
		t.Fatalf("the stack has %d of the spill and summary middlewares, want both", len(found))
	}
	return found
}

func TestSpillRunsBeforeSummarization(t *testing.T) {
	found := theSpillAndSummaryMiddleware(t, &compactionTestModel{})
	if _, ok := found[0].(*SpillMiddleware); !ok {
		t.Fatalf("the stack runs %T before the spill middleware; the summary would count output the spill has not offloaded", found[0])
	}
}

// The first version of this test fed the middlewares plain text and passed, while every live run still started
// the summary: the shell tool does not answer in plain text but in one line of JSON, and the spill did not see
// lines in that. A fixture has to be the shape the tool really returns (see spill_command_output_test.go).
func TestAGiantToolOutputStartsNoSummary(t *testing.T) {
	var out strings.Builder
	for i := 0; i < 12000; i++ {
		fmt.Fprintf(&out, "    binaryheap_test.go:97: Heap property invalidated. prev: %d current: %d\n", i, i/2)
	}
	if out.Len() < 600_000 {
		t.Fatalf("the test output is %d bytes, not the size of the failure it stands for", out.Len())
	}
	shapes := []struct{ name, content string }{
		{"plain text", out.String()},
		{"the JSON line a command answers", commandResult(out.String(), "", 1)},
	}
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			failing := &compactionTestModel{failure: errors.New("the summary model is not reachable")}
			found := theSpillAndSummaryMiddleware(t, failing)
			state := &adk.ChatModelAgentState{Messages: []*schema.Message{
				schema.SystemMessage("base"),
				schema.UserMessage("Several tests in this library fail. Find out why and fix the code, not the tests."),
				schema.AssistantMessage("", []schema.ToolCall{{ID: "c1", Function: schema.FunctionCall{Name: "execute_bash", Arguments: `{"command":"go test ./..."}`}}}),
				schema.ToolMessage(shape.content, "c1"),
			}}
			ctx := WithSessionID(context.Background(), "sess-giant")
			var err error
			for _, mw := range found {
				if ctx, state, err = mw.BeforeModelRewriteState(ctx, state, &adk.ModelContext{}); err != nil {
					t.Fatal(err)
				}
			}
			if failing.calls != 0 {
				t.Fatalf("a summary was started over a tool output that is offloaded anyway (%d model call)", failing.calls)
			}
			if got := state.Messages[3].Content; len(got) > 20_000 {
				t.Fatalf("the tool output is still %d bytes in the conversation", len(got))
			}
		})
	}
}
