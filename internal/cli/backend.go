// Package cli is AgentGo's own command-line client: one-shot runs, an
// interactive chat, and a few inspection commands. It drives the AgentGo brain
// directly (same engine router, governance, memory and plugins as the desktop
// app); it needs no external agent binary.
//
// The package talks to the brain through Backend, so everything above it
// (rendering, the approval loop, the REPL, exit codes) is testable without a
// model.
package cli

import "agentgo/internal/engine"

// Message is one transcript entry returned by a decision or an answer.
type Message struct {
	Role       string
	Type       string // "text" | "approval" | "question" | ...
	Content    string
	ApprovalID string
	ToolName   string
	Arguments  string
	Status     string
}

// Pending reports whether the entry is a pause waiting for the user.
func (m Message) Pending() bool {
	return (m.Type == "approval" || m.Type == "question") && m.Status == "pending"
}

// Result is what resolving an approval or answering a question produced.
type Result struct {
	Messages []Message // what the resumed run said, including any further pause
	Error    string

	live bool // the resumed run's events were already delivered through a sink
}

// Streamer is implemented by backends that can deliver the events of the run a
// decision unblocks (the tool call, its diff, the reply as it is written).
// Without it a continued run shows up only as its final messages.
type Streamer interface {
	ApproveStream(approvalID string, approved bool, sink engine.EventSink) Result
	AnswerStream(questionID, text string, sink engine.EventSink) Result
}

// Forker is implemented by backends that can copy a whole conversation into a
// new one (the original is left as it is) and return the new session's id.
type Forker interface {
	Fork(sessionID string) (string, error)
}

// Inventoryer is implemented by backends that can describe everything the runtime
// can do. It is separate from Backend so a test backend that only needs the chat
// loop does not have to answer it; `agentgo-cli capabilities` says so when the
// backend does not implement it.
type Inventoryer interface {
	// Inventory renders the capability document. format is "json" or "text";
	// withSchemas adds each tool's parameter JSON Schema.
	Inventory(format string, withSchemas bool) (string, error)
}

// Frictioner is implemented by backends that can measure how often the runtime asked
// a person for approval and how long it waited. It is separate from Backend so a test
// backend that only needs the chat loop does not have to answer it; `agentgo-cli
// friction` says so when the backend does not implement it.
type Frictioner interface {
	// Friction renders the approval-friction report. format is "json" or "text";
	// days <= 0 measures everything.
	Friction(format string, days int) (string, error)
}

// SessionInfo is one saved conversation.
type SessionInfo struct {
	ID        string
	Title     string
	UpdatedAt int64
	Messages  int
}

// PluginInfo is one plugin's state.
type PluginInfo struct {
	Name  string
	State string
	Error string
	// Disabled says the plugin is kept out by configuration rather than never having started.
	Disabled bool
}

// PluginDumper is implemented by backends that can describe the whole plugin tree, not just the
// list: what each plugin needs, whether its needs are met, and which manifest is in effect. It is
// separate from Backend so a test backend does not have to answer it.
type PluginDumper interface {
	// PluginDump renders the tree. format is "json" or "text".
	PluginDump(format string) (string, error)
}

// PluginManifestWriter is implemented by backends that can write the plugin manifest. Without it a
// person would have to hand-write the JSON to change the composition, which makes the manifest a
// documented feature nobody uses.
type PluginManifestWriter interface {
	// WritePluginManifest writes the manifest for the plugins this build has, keeping any existing
	// settings and disabled flags. It returns the path written.
	WritePluginManifest() (string, error)
}

// DeclaredToolsWriter is implemented by backends that can write an example tools.json.
type DeclaredToolsWriter interface {
	// WriteDeclaredToolsTemplate writes an example declaration file and returns its path.
	WriteDeclaredToolsTemplate() (string, error)
}

// DeclaredToolsReporter is implemented by backends that can report what the declaration file loaded.
type DeclaredToolsReporter interface {
	// DeclaredToolsStatus reports the file, the tools that loaded, and the ones that did not.
	DeclaredToolsStatus() map[string]any
}

// AppReporter is implemented by backends that can report the app surface: the inner apps this runtime
// knows, and the programs that describe themselves in their own directory.
type AppReporter interface {
	// AppList renders the apps. format is "json" or "text".
	AppList(format string) (string, error)
	// AppScan scans the configured directories for agentgo-app.json and reports what it found without
	// importing anything. Discovering first is what makes "why is my app not there" answerable.
	AppScan() map[string]any
}

// Backend is the brain as the CLI sees it.
type Backend interface {
	// Run executes one turn and streams its events to sink. A turn that stops for
	// a decision returns Pending with the pause among Messages.
	Run(sessionID, input string, sink engine.EventSink) engine.RunResult
	// Approve records the decision on a paused tool call and, when approved,
	// continues the run.
	Approve(approvalID string, approved bool) Result
	// Answer replies to a question the agent asked and continues the run.
	Answer(questionID, text string) Result
	// Cancel stops the session's run in progress.
	Cancel(sessionID string)

	NewSession(title string) (string, error)
	Sessions() ([]SessionInfo, error)
	Plugins() []PluginInfo
	// Pending lists tool calls still waiting for a decision (left behind by runs
	// that ended with nobody to ask).
	Pending() []Message
	Tools() []string
	Close()
}

// Config says how to open the brain.
type Config struct {
	Workspace string // root the agent works in; empty = current directory
	API       string // "responses" streams reasoning summaries; empty = chat/completions
	Verbose   bool   // let the runtime's own log lines reach stderr (default: log file only)
}

// OpenFunc opens a Backend. Production code uses OpenStandalone.
type OpenFunc func(Config) (Backend, error)
