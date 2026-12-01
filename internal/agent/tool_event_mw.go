package agent

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"

	"agentgo/internal/coderuntime"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
)

// toolCallSeq numbers tool calls whose id the framework did not provide.
var toolCallSeq atomic.Uint64

// ToolCallEventMiddleware emits agent:trace events when a tool call starts and ends,
// so the Wails frontend can display "Calling <tool>..." in the status bar.
type ToolCallEventMiddleware struct {
	adk.BaseChatModelAgentMiddleware
}

// NewToolCallEventMiddleware creates the middleware. It is always enabled.
func NewToolCallEventMiddleware() adk.ChatModelAgentMiddleware {
	return &ToolCallEventMiddleware{}
}

func (m *ToolCallEventMiddleware) WrapInvokableToolCall(
	ctx context.Context,
	endpoint adk.InvokableToolCallEndpoint,
	tc *adk.ToolContext,
) (adk.InvokableToolCallEndpoint, error) {
	toolName, callID := "", ""
	if tc != nil {
		toolName, callID = tc.Name, tc.CallID
	}
	return func(innerCtx context.Context, args string, opts ...tool.Option) (string, error) {
		// ADK does not always supply the model's call id here; observers pair
		// start/finish by id, so one is always guaranteed.
		callID := callID
		if callID == "" {
			callID = traceCallIDFrom(innerCtx)
		}
		if callID == "" {
			callID = compose.GetToolCallID(innerCtx)
		}
		if callID == "" {
			callID = "call_" + strconv.FormatUint(toolCallSeq.Add(1), 10)
		}
		runMeterFrom(innerCtx).addToolCall()
		act := runActivityFrom(innerCtx)
		act.toolStart()
		defer act.toolEnd()
		EmitTrace(innerCtx, "start", "Tool", toolName, toolName)
		obs := toolObserverFrom(innerCtx)
		if obs != nil {
			obs.ToolStarted(callID, toolName, args)
		}
		// The tool may leave a one-line summary of what it found; it comes back through this call's own slot.
		innerCtx, summary := coderuntime.WithSummarySlot(innerCtx)
		result, err := endpoint(innerCtx, args, opts...)
		if err != nil && isPauseSignal(err) {
			// The tool stopped the run to wait for the user (ask_user): a pause,
			// not a failure, so it must not be shown as one.
			EmitTrace(innerCtx, "end", "Tool", toolName, "")
			if obs != nil {
				obs.ToolFinished(callID, toolName, "waiting for your answer", false)
			}
		} else if err != nil {
			EmitTrace(innerCtx, "error", "Tool", toolName, err.Error())
			if obs != nil {
				obs.ToolFinished(callID, toolName, err.Error(), true)
			}
		} else {
			failed := isInBandError(result)
			if failed {
				EmitTrace(innerCtx, "error", "Tool", toolName, firstLine(result))
			} else {
				EmitTrace(innerCtx, "end", "Tool", toolName, "")
			}
			if obs != nil {
				finishTool(obs, callID, toolName, result, summary.Text(), failed)
			}
		}
		return result, err
	}, nil
}

// finishTool reports a finished call. A call with a summary goes through SummaryToolObserver when the observer
// takes it, so the screen gets the result and the summary in one event; otherwise it is the plain ToolFinished.
func finishTool(obs ToolObserver, callID, name, output, summary string, failed bool) {
	if so, ok := obs.(SummaryToolObserver); ok && summary != "" {
		so.ToolFinishedWithSummary(callID, name, output, summary, failed)
		return
	}
	obs.ToolFinished(callID, name, output, failed)
}

// inBandErrorPrefix starts the result of a code tool that failed: the adapter in internal/codetools returns the
// failure as text so that the model can react to it (an error return would end the turn).
const inBandErrorPrefix = "ERROR: "

// isInBandError reports whether a tool result is such a failure. Only the start of the result counts: a file
// that contains the words, or a program's output, does not make a result a failure.
func isInBandError(result string) bool {
	return strings.HasPrefix(result, inBandErrorPrefix)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// isPauseSignal reports whether err is Eino's interrupt signal, which a tool
// returns (wrapped with %w by the tool adapters) to pause the run for human input.
func isPauseSignal(err error) bool {
	_, ok := compose.IsInterruptRerunError(err)
	return ok
}
