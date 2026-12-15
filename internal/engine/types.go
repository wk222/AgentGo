// Package engine defines AgentGo's unified agent-runtime contracts.
//
// An AgentEngine runs one request (a chat turn, a coding task, ...) and reports
// progress to an EventSink. Frontends (Wails GUI, MCP, headless HTTP) consume the
// same Event stream regardless of which engine produced it.
//
// This package must not import internal/bridge (bridge adapts engines to it).
package engine

import (
	"context"
	"time"
)

// EventType is the kind of a streamed Event.
type EventType string

const (
	EventStatus          EventType = "status"           // lifecycle: started / done / cancelled / error
	EventToken           EventType = "token"            // assistant text delta
	EventReasoning       EventType = "reasoning"        // reasoning/thinking delta
	EventToolCall        EventType = "tool_call"        // tool invocation started
	EventToolResult      EventType = "tool_result"      // tool invocation finished
	EventFileChange      EventType = "file_change"      // file mutated: path/before/after/unified_diff
	EventApprovalRequest EventType = "approval_request" // human approval needed
	EventError           EventType = "error"
	EventDone            EventType = "done" // terminal event, exactly one per run

	// Protocol v1 additions (docs/kernel-plugin-consensus.md §4). A consumer
	// must ignore event types it does not know.
	EventAudioChunk      EventType = "audio_chunk"      // payload.block: audio ContentBlock (media ref, never inline bytes)
	EventCard            EventType = "card"             // payload.block: card ContentBlock rendered by the host
	EventInterrupted     EventType = "interrupted"      // NOT terminal: barge-in/cancel by the user; a single done still follows
	EventInputTranscript EventType = "input_transcript" // payload.text: recognised user speech (partial=true while unfinished)
	EventNotice          EventType = "notice"           // payload.kind + payload.text: something the user should see that is not an answer or a failure (a model call being retried)
)

// Event is the unified progress record.
type Event struct {
	RunID     string         `json:"run_id"`
	SessionID string         `json:"session_id,omitempty"`
	Engine    string         `json:"engine"`
	Seq       int64          `json:"seq"`
	Type      EventType      `json:"type"`
	Payload   map[string]any `json:"payload,omitempty"`
	At        time.Time      `json:"at"`
}

// EventSink receives events. Implementations must be safe for concurrent use
// and must not block for long.
type EventSink interface {
	Emit(Event)
}

// SinkFunc adapts a function to EventSink.
type SinkFunc func(Event)

func (f SinkFunc) Emit(e Event) { f(e) }

// MultiSink fans an event out to several sinks (nil sinks are skipped).
func MultiSink(sinks ...EventSink) EventSink {
	return SinkFunc(func(e Event) {
		for _, s := range sinks {
			if s != nil {
				s.Emit(e)
			}
		}
	})
}

// DiscardSink drops all events.
var DiscardSink EventSink = SinkFunc(func(Event) {})

// RunRequest describes one unit of work.
type RunRequest struct {
	RunID     string // assigned by Router when empty
	Engine    string // engine id; Router default when empty
	SessionID string
	Input     string
	Images    []string
	// Blocks is the protocol-v1 input. When set it is authoritative; the Router
	// fills Input/Images from it for legacy engines, and builds Blocks from
	// Input/Images when it is empty (see NormalizeRequest). New code writes Blocks.
	Blocks    []ContentBlock
	Workspace string // optional cwd override
	// UseSessionProject lets an interactive turn run in the project its session
	// is bound to when Workspace is empty. The bridge still verifies the binding;
	// transports that do not set it keep the active-workspace refusal.
	UseSessionProject bool
	Meta              map[string]any // engine-specific options
	// StartedExtra is merged into the payload of the "started" status event, so a
	// client learns what the turn was filed under (its workspace checkpoint, for
	// one) before the first token arrives. Clients must ignore keys they do not know.
	StartedExtra map[string]any
}

// Message is a final, persisted-style output message.
type Message struct {
	Role       string `json:"role"`
	Type       string `json:"type"` // text | approval | question | aui
	Content    string `json:"content,omitempty"`
	ApprovalID string `json:"approval_id,omitempty"`
	ToolName   string `json:"tool_name,omitempty"`
	Arguments  string `json:"arguments,omitempty"`
	Status     string `json:"status,omitempty"`
	// Patch is the file change an approval is about, as the JSON object the client
	// renders. engine must not import governance, so the bridge passes through
	// whatever it attached instead of this package naming the type.
	Patch any `json:"patch,omitempty"`
	// A2UI fields: the component a turn rendered and the interaction it waits on.
	Component  string `json:"component,omitempty"`
	DataJSON   string `json:"data_json,omitempty"`
	InteractID string `json:"interact_id,omitempty"`
}

// RunResult is the final outcome of a run.
type RunResult struct {
	RunID    string    `json:"run_id"`
	Engine   string    `json:"engine"`
	Messages []Message `json:"messages,omitempty"`
	Error    string    `json:"error,omitempty"`
	Degraded string    `json:"degraded,omitempty"` // tool-less fallback; not verified task completion
	// Pending is true when the run stopped waiting for approval/answer.
	Pending bool `json:"pending,omitempty"`
	// Reason qualifies how the run ended when that is not an error, e.g.
	// "interrupted" after Router.Interrupt. Set by the Router, not by engines.
	Reason string `json:"reason,omitempty"`
	// DoneExtra is merged into the payload of the single done event. It carries
	// what only the caller knows (a resumed segment saying resume=true). Keys the
	// emitter owns (messages, error, pending, degraded, reason) win over it.
	DoneExtra map[string]any `json:"-"`
}

// AgentEngine executes RunRequests. Cancellation is via ctx; Router owns it.
// An engine reports progress with sink.Emit using the Emitter helper, and
// returns the final result. Engines must NOT emit EventDone themselves.
type AgentEngine interface {
	ID() string
	Run(ctx context.Context, req RunRequest, sink Emitter) (RunResult, error)
}

// Emitter is the engine-facing view of a sink bound to one run; it fills in
// run id, session, engine, seq and timestamp.
type Emitter interface {
	Status(state string, extra map[string]any)
	Token(delta string)
	Reasoning(delta string)
	ToolCall(id, name, args string)
	ToolResult(id, name, output string, isError bool)
	FileChange(path, before, after, unifiedDiff string)
	ApprovalRequest(approvalID, toolName, arguments, prompt string)
	Error(msg string)
}

// BlockEmitter is the protocol-v1 extension of Emitter. It is a separate
// interface on purpose: adding methods to Emitter would break every existing
// implementer (compatibility rule: only add). The Router's emitter implements
// it; engines use EmitBlock / EmitInputTranscript, which degrade to a no-op
// for emitters that do not.
type BlockEmitter interface {
	// Block emits an event carrying a ContentBlock in payload.block
	// (audio_chunk, card, ...). An invalid block becomes an error event.
	Block(t EventType, b ContentBlock)
	// InputTranscript reports recognised user speech for this run.
	InputTranscript(text string, partial bool)
}

// NoticeEmitter is the second optional extension of Emitter (same rule: only add).
type NoticeEmitter interface {
	// Notice tells the user something that is neither answer nor failure. kind names it for programs
	// ("model_retry"); text is what a person reads; extra carries the structured fields (attempt, wait_seconds, ...).
	Notice(kind, text string, extra map[string]any)
}

// EmitNotice emits a notice event; it reports false when em cannot carry notices.
func EmitNotice(em Emitter, kind, text string, extra map[string]any) bool {
	ne, ok := em.(NoticeEmitter)
	if ok {
		ne.Notice(kind, text, extra)
	}
	return ok
}

// SummaryEmitter is the third optional extension of Emitter (same rule: only add).
type SummaryEmitter interface {
	// ToolResultWithSummary is ToolResult plus payload.summary: one line for the person watching, saying what the
	// call found. Consumers that do not know the field ignore it, as they ignore any field they do not know.
	ToolResultWithSummary(id, name, output, summary string, isError bool)
}

// EmitToolResult emits a tool_result event with a summary when there is one and em can carry it; otherwise it
// is the plain ToolResult, so an emitter without the extension loses only the summary.
func EmitToolResult(em Emitter, id, name, output, summary string, isError bool) {
	if se, ok := em.(SummaryEmitter); ok && summary != "" {
		se.ToolResultWithSummary(id, name, output, summary, isError)
		return
	}
	em.ToolResult(id, name, output, isError)
}

// EmitBlock emits a block event; it reports false when em cannot carry blocks.
func EmitBlock(em Emitter, t EventType, b ContentBlock) bool {
	be, ok := em.(BlockEmitter)
	if ok {
		be.Block(t, b)
	}
	return ok
}

// EmitInputTranscript reports recognised speech; false when em cannot carry it.
func EmitInputTranscript(em Emitter, text string, partial bool) bool {
	be, ok := em.(BlockEmitter)
	if ok {
		be.InputTranscript(text, partial)
	}
	return ok
}
