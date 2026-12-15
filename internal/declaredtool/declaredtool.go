package declaredtool

// A tool that a person can add without writing Go.
//
// Every tool in this runtime goes through tools.Declare, which tells governance what it is: whether it
// mutates the workspace, how risky it is, which plugin contributed it. A declarative tool must go
// through the same gate, or it would be a way to add a capability governance cannot classify — worse
// than not having the feature.
//
// So the format is not "here is some code to run". It is three things a governance layer can reason
// about without reading the implementation:
//
//	what it is called, what it takes, what it returns
//	how risky it is, and whether it changes anything
//	how it runs: an HTTP endpoint or a command
//
// The two backends are deliberately the two things that can be described without executing the
// description. Arbitrary Go cannot be described, so it cannot be declared - a plugin that needs Go
// writes a plugin, and the manifest still cannot load one (see internal/plugin/manifest.go).
//
// Two properties are non-negotiable and are enforced when the declaration loads, not when a call is
// made:
//
//   - a mutating tool must declare a risk of at least MEDIUM. A tool that changes files and claims to
//     be LOW risk would slip past the approval policy that exists for exactly that case.
//   - a command backend must name an executable that exists. A declaration that cannot run is a
//     promise the model will be told about and then fail to use.

// Backend says how a declared tool runs.
type Backend string

const (
	// BackendHTTP sends the arguments as a JSON body to a URL and reads JSON back. It cannot touch the
	// filesystem through this runtime, so it is the safer of the two and the one to reach for first.
	BackendHTTP Backend = "http"
	// BackendCommand runs an executable with arguments as environment variables. It runs as the user,
	// outside any sandbox, so its declared risk and mutating flag are load-bearing.
	BackendCommand Backend = "command"
)

// Valid reports whether b is a backend this build implements.
func (b Backend) Valid() bool { return b == BackendHTTP || b == BackendCommand }

// DeclaredTool is one tool from the manifest.
type DeclaredTool struct {
	// Name is what the model calls. It must match the runtime's tool-name rule and must not collide
	// with a built-in tool: a declaration that shadows one would silently replace working behaviour.
	Name string `json:"name"`
	// Description is what the model reads to decide when to call it. It is the whole interface for a
	// model, so an empty one makes the tool unusable even though it works.
	Description string `json:"description"`
	// Parameters is a JSON Schema object describing the arguments. It is passed to the model as-is, so
	// it has whatever shape the backend expects; only "type": "object" is required.
	Parameters map[string]any `json:"parameters"`
	// Backend says how it runs.
	Backend Backend `json:"backend"`
	// Risk is the baseline: low (default), medium, high, critical. It is the same vocabulary the
	// policy uses, so a declared tool is classified exactly like a built-in one.
	Risk string `json:"risk,omitempty"`
	// Mutating says it changes something outside this process. It affects approval and the read-only
	// canvas, so it is not a hint.
	Mutating bool `json:"mutating,omitempty"`
	// HTTP is required for backend http.
	HTTP *HTTPBackend `json:"http,omitempty"`
	// Command is required for backend command.
	Command *CommandBackend `json:"command,omitempty"`
	// Disabled keeps the declaration in the file without offering the tool.
	Disabled bool `json:"disabled,omitempty"`
	// Note is for the person reading the file later.
	Note string `json:"note,omitempty"`
}

// HTTPBackend describes a tool that talks to an endpoint.
type HTTPBackend struct {
	// URL is where the call goes. It is fixed: the model supplies arguments, not the destination,
	// because a tool whose URL the model chooses is a general-purpose request tool wearing a name.
	URL string `json:"url"`
	// Method defaults to POST. GET is allowed for read-only tools and sends the arguments as a query
	// string.
	Method string `json:"method,omitempty"`
	// Headers are sent as-is. Values may reference ${ENV_VAR}; a literal secret in this file is a
	// secret in a file people copy.
	Headers map[string]string `json:"headers,omitempty"`
	// TimeoutSeconds bounds one call. 0 means 30. A declared tool that hangs is a turn that hangs.
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
	// ResultPath selects a field of the JSON response to return, as a dotted path ("data.text"). Empty
	// returns the whole body. It exists because most endpoints wrap the useful part in an envelope, and
	// handing the model the envelope wastes its context on metadata.
	ResultPath string `json:"result_path,omitempty"`
	// MaxResponseBytes caps what is returned to the model. 0 means 64 KiB. A tool that returns a
	// megabyte fills the context window with one call.
	MaxResponseBytes int `json:"max_response_bytes,omitempty"`
}

// CommandBackend describes a tool that runs a program.
type CommandBackend struct {
	// Program is the executable. A bare name is resolved on PATH.
	Program string `json:"program"`
	// Args are fixed arguments. Each may reference ${arg_name} to substitute a model-supplied
	// argument, and ${ENV_VAR} for the environment.
	Args []string `json:"args,omitempty"`
	// TimeoutSeconds bounds one run. 0 means 60.
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
	// MaxOutputBytes caps stdout, which is what the model sees. Stderr is appended up to a tenth of it,
	// so a failing command still explains itself. 0 means 32 KiB.
	MaxOutputBytes int `json:"max_output_bytes,omitempty"`
}
