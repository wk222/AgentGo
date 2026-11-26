package agent

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/spill"
)

const (
	defaultSpillMaxBytes = 6 * 1024
	defaultSpillMaxLines = 50
	previewHeadLines     = 12
	previewTailLines     = 5
)

// pagedReaders are tools that cut their own output to the slice the model asked for and end it with where to
// continue (code_view: 200 numbered lines from an offset). Previewing such an output does not spare the model
// anything: the lines it asked for are the ones in the middle, and it has to call fetch_spill_content to get
// them, one extra step on nearly every file read (measured: 6 of 6 live runs that created an app). They are
// kept whole up to the byte limit given here, which is well above what a normal window comes to; past it they
// are offloaded like any other output.
var pagedReaders = map[string]int{"code_view": 48 * 1024}

// SpillMiddleware intercepts large tool call outputs in the message history, offloads them to a SpillStore,
// and replaces them with a bounded preview and retrieval locator.
type SpillMiddleware struct {
	adk.TypedBaseChatModelAgentMiddleware[*schema.Message]
	store     spill.Store
	fetchTool tool.InvokableTool
	maxBytes  int
	maxLines  int
}

// NewSpillMiddleware creates a spill middleware backed by the given spill store.
func NewSpillMiddleware(store spill.Store) (*SpillMiddleware, error) {
	if store == nil {
		return nil, fmt.Errorf("spill_mw: store is required")
	}
	fetchTool, err := spill.NewFetchSpillTool(store)
	if err != nil {
		return nil, err
	}
	return &SpillMiddleware{
		store:     store,
		fetchTool: fetchTool,
		maxBytes:  defaultSpillMaxBytes,
		maxLines:  defaultSpillMaxLines,
	}, nil
}

func (m *SpillMiddleware) BeforeAgent(ctx context.Context, runCtx *adk.TypedChatModelAgentContext[*schema.Message]) (context.Context, *adk.TypedChatModelAgentContext[*schema.Message], error) {
	if runCtx == nil {
		return ctx, runCtx, nil
	}
	nCtx := *runCtx
	if m.fetchTool != nil {
		nCtx.Tools = append(nCtx.Tools, m.fetchTool)
	}
	return ctx, &nCtx, nil
}

func (m *SpillMiddleware) BeforeModelRewriteState(ctx context.Context, state *adk.TypedChatModelAgentState[*schema.Message], mc *adk.TypedModelContext[*schema.Message]) (context.Context, *adk.TypedChatModelAgentState[*schema.Message], error) {
	if state == nil || len(state.Messages) == 0 {
		return ctx, state, nil
	}

	sessionID := SessionIDFromContext(ctx)
	toolNames := map[string]string{}

	for _, msg := range state.Messages {
		if msg == nil {
			continue
		}
		if msg.Role == schema.Assistant {
			for _, call := range msg.ToolCalls {
				toolNames[call.ID] = call.Function.Name
			}
		}
		if msg.Role != schema.Tool {
			continue
		}
		toolName := msg.Name
		if toolName == "" {
			toolName = toolNames[msg.ToolCallID]
		}
		if m.small(toolName, msg.Content) {
			continue
		}

		if strings.Contains(msg.Content, "[Offloaded to spill store: spill_") {
			continue
		}
		// A preview that is not shorter than the output saves nothing, and
		// writing the file anyway would leave a fresh copy on disk on every
		// model call (the message would still look un-offloaded next time).
		if !spillWouldShrink(msg.Content) {
			// A command's result is one line of JSON whatever it prints; its text fields are
			// offloaded one by one (spill_command_output.go).
			if out, ok := m.offloadCommandFields(ctx, sessionID, msg.ToolCallID, toolName, msg.Content); ok {
				runMeterFrom(ctx).addSpill(len(msg.Content), len(out))
				msg.Content = out
			}
			continue
		}

		toolCallID := msg.ToolCallID
		raw := msg.Content

		record, err := m.store.Save(ctx, sessionID, toolCallID, toolName, []byte(raw))
		if err != nil {
			warnSpillFailure(toolName, err)
			continue
		}

		msg.Content = formatSpillPreview(raw, record)
		runMeterFrom(ctx).addSpill(len(raw), len(msg.Content))
	}

	return ctx, state, nil
}

// small reports whether the output stays in the conversation as it is. A paged reader's output is judged on
// size alone, since its line count is the window the model chose.
func (m *SpillMiddleware) small(toolName, content string) bool {
	if limit, ok := pagedReaders[toolName]; ok {
		return len(content) < max(limit, m.maxBytes)
	}
	return len(content) < m.maxBytes && strings.Count(content, "\n") < m.maxLines
}

// minSpillSaving is the least a spill must spare the model; below it the
// banner and fetch hint cost about as much as they remove.
const minSpillSaving = 512

// spillWouldShrink reports whether the output is replaced by a preview that
// saves at least minSpillSaving bytes. It builds the real preview (with a
// placeholder id of the real length) so the answer cannot disagree with what is
// sent.
//
// Outputs of at most head+tail lines are never previewed: most file reads come
// back as ONE physical line of JSON, and a line-based preview of that either
// does nothing or cuts the file the model asked for in the middle. (Measured:
// cutting such reads to a byte preview tripled tool calls, because the model
// then pages through fetch_spill_content, whose offsets are lines.) A command's
// JSON result is the exception: its stdout is log text, not a file the model
// asked for, and it is previewed field by field (spill_command_output.go).
func spillWouldShrink(raw string) bool {
	if strings.Count(raw, "\n")+1 <= previewHeadLines+previewTailLines {
		return false
	}
	probe := formatSpillPreview(raw, &spill.SpillRecord{
		ID: "spill_000000000000", TotalLines: strings.Count(raw, "\n") + 1, TotalBytes: int64(len(raw)),
	})
	return len(raw)-len(probe) >= minSpillSaving
}

func formatSpillPreview(raw string, record *spill.SpillRecord) string {
	lines := strings.Split(raw, "\n")
	totalLines := len(lines)
	if totalLines <= previewHeadLines+previewTailLines {
		return raw
	}

	head := strings.Join(lines[:previewHeadLines], "\n")
	tail := strings.Join(lines[totalLines-previewTailLines:], "\n")

	var sb bytes.Buffer
	sb.WriteString(head)
	sb.WriteString(fmt.Sprintf("\n\n... [Offloaded to spill store: %s | %d lines, %s total] ...\n",
		record.ID, record.TotalLines, formatByteSize(record.TotalBytes)))
	sb.WriteString(fmt.Sprintf("To inspect specific sections or filter with regex, call fetch_spill_content(spill_id=%q, offset_line=..., limit_lines=...).\n\n", record.ID))
	sb.WriteString(tail)

	return sb.String()
}

func formatByteSize(bytes int64) string {
	if bytes < 1024 {
		return fmt.Sprintf("%d B", bytes)
	}
	if bytes < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(bytes)/1024)
	}
	return fmt.Sprintf("%.2f MB", float64(bytes)/(1024*1024))
}

// BuildDefaultSpillStore initializes the default spill store rooted under dataDir.
func BuildDefaultSpillStore(dataDir string) (spill.Store, error) {
	spillDir := filepath.Join(dataDir, "spills")
	return spill.NewFileSpillStore(spillDir)
}
