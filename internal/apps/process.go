package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// A process app is a program that runs on its own and exposes an HTTP interface. It is the fourth kind
// after workflow, agent and ui, and it exists because some capabilities should not live inside this
// process: a program that drives WeChat's UI automation, or needs Excel, or must hold a device lock,
// belongs in its own executable. What this runtime needs from it is a way to ask what it can do and a
// way to ask it to do something.
//
// The contract is deliberately small and in the app's own terms. This runtime does not impose a schema
// for the payload: the app already decided what a dispatch looks like, and a second schema in the middle
// would be a second place to be wrong. What it does impose is that discovery comes before calling, and
// that every call is bounded - which are the two things a middle layer is actually for.

// ProcessConfig is what a process app declares about its HTTP surface. It lives in the app's Metadata
// rather than in new columns so an existing install needs no migration, and so a plugin can contribute
// one without a schema change.
type ProcessConfig struct {
	// Discover is a GET endpoint that returns what the app can do: its targets, limits, allowed values.
	// The model reads it before calling anything. An app without discovery is still usable, but the model
	// then has to guess, which is what discovery exists to avoid.
	Discover string
	// Health is a cheap GET used to tell "not running" from "running but failing". Optional.
	Health string
	// Actions maps an action name to how to call it.
	Actions map[string]ProcessAction
	// TimeoutSeconds bounds one call. 0 means 120: these are real programs doing real work, and a
	// capability that drives another UI legitimately takes longer than an HTTP microservice.
	TimeoutSeconds int
	// MaxResponseBytes caps what is returned to the model. 0 means 64 KiB.
	MaxResponseBytes int
}

// ProcessAction is one callable endpoint of a process app.
type ProcessAction struct {
	// Method is GET or POST. Default POST.
	Method string
	// Path is appended to the app's base URL.
	Path string
	// WaitParam names a query parameter for "block until finished, up to N seconds". A process app that
	// queues work needs this: without it the model gets "queued" and has to poll, which doubles the
	// number of tool calls for every dispatch.
	WaitParam string
	// DefaultWait is the wait requested when the caller does not choose one. 0 means no wait parameter is
	// sent at all.
	DefaultWait int
	// Description is what the model reads to choose this action.
	Description string
	// Risk, Mutating, ReadOnly and DryRunParam are what the app declared about the consequences of the
	// call. They are not enforced by this file - the call itself is forwarded either way - but the
	// approval layer reads them through Policy, so that a person is asked before an action that cannot be
	// undone and not before one that only reads.
	Risk        string
	Mutating    bool
	ReadOnly    bool
	DryRunParam string
}

// processActionAttrSuffixes are the attributes an action can carry after its own key, in
// process.action.<name><suffix>. They are listed rather than guessed from a dot because an action name
// may contain one. Every attribute written by AppDeclaration.ToInnerApp must be here: one that is missing
// is read back as an action called "<name>.<attr>" and fails the whole app at load.
var processActionAttrSuffixes = []string{".description", ".risk", ".mutating", ".read_only", ".dry_run_param"}

// EffectiveMutating reports whether the action should be treated as changing something outside the app.
//
// An explicit statement wins, in either direction. Without one, anything but a GET is assumed to change
// something: a declaration can only err towards asking, and the cost of one needless question is small
// beside the cost of a message sent to the wrong group.
func (a ProcessAction) EffectiveMutating() bool {
	if a.Mutating {
		return true
	}
	if a.ReadOnly {
		return false
	}
	return !strings.EqualFold(a.Method, http.MethodGet)
}

// EffectiveRisk is the declared risk, raised to medium for an action that changes something: a
// declaration that calls a mutating action "low" is wrong, and the approval layer must not inherit the
// mistake. An undeclared or unrecognised risk is low for a read and medium for a change.
func (a ProcessAction) EffectiveRisk() string {
	risk := strings.ToLower(strings.TrimSpace(a.Risk))
	switch risk {
	case "low", "medium", "high", "critical":
	default:
		risk = ""
	}
	if a.EffectiveMutating() && (risk == "" || risk == "low") {
		return "medium"
	}
	if risk == "" {
		return "low"
	}
	return risk
}

// ProcessActionPolicy is what the approval layer needs to decide about one call.
type ProcessActionPolicy struct {
	App         string
	Action      string
	Method      string
	Mutating    bool
	Risk        string
	Description string
	DryRunParam string
}

// ProcessActionPolicyOf reads the consequences of one declared action. ok is false when the app is not a
// process app or does not declare the action; the built-in info and discover actions are not declared
// and report false, which is right: they only read.
func ProcessActionPolicyOf(app InnerApp, action string) (ProcessActionPolicy, bool) {
	if !strings.EqualFold(strings.TrimSpace(app.Kind), "process") {
		return ProcessActionPolicy{}, false
	}
	cfg, _, err := processConfigOf(app)
	if err != nil {
		return ProcessActionPolicy{}, false
	}
	a, ok := cfg.Actions[strings.TrimSpace(action)]
	if !ok {
		return ProcessActionPolicy{}, false
	}
	return ProcessActionPolicy{
		App: app.Name, Action: strings.TrimSpace(action), Method: a.Method,
		Mutating: a.EffectiveMutating(), Risk: a.EffectiveRisk(),
		Description: a.Description, DryRunParam: a.DryRunParam,
	}, true
}

// ProcessBaseURL is the app's origin, e.g. "http://127.0.0.1:17890".
const processBaseURLKey = "process.base_url"

// processConfigOf reads the process configuration out of an app's metadata.
//
// The keys use prefixes so the same Metadata map can hold other things. A missing base URL means the app
// declares no endpoint at all, which is reported rather than silently calling "" and failing with a URL
// parse error the person cannot act on.
func processConfigOf(app InnerApp) (ProcessConfig, string, error) {
	meta := app.Metadata
	base := strings.TrimSpace(meta[processBaseURLKey])
	if base == "" {
		return ProcessConfig{}, "", fmt.Errorf("app %q declares kind process but no %s; nothing to call", app.Name, processBaseURLKey)
	}
	if !strings.HasPrefix(strings.ToLower(base), "http://") && !strings.HasPrefix(strings.ToLower(base), "https://") {
		return ProcessConfig{}, "", fmt.Errorf("app %q has %s = %q; it must start with http:// or https://", app.Name, processBaseURLKey, base)
	}
	cfg := ProcessConfig{
		Discover:         strings.TrimSpace(meta["process.discover"]),
		Health:           strings.TrimSpace(meta["process.health"]),
		Actions:          map[string]ProcessAction{},
		TimeoutSeconds:   atoiOr(meta["process.timeout_seconds"], 0),
		MaxResponseBytes: atoiOr(meta["process.max_response_bytes"], 0),
	}
	// Actions are declared as process.action.<name> = POST /api/dispatch?wait=... with optional attributes
	// in process.action.<name>.<attr>. The attribute suffixes are listed here rather than guessed from a
	// dot, because an action name may contain one and the two cases must not be confused.
	const actionPrefix = "process.action."
	isAttr := func(rest string) bool {
		for _, suffix := range processActionAttrSuffixes {
			if strings.HasSuffix(rest, suffix) {
				return true
			}
		}
		return false
	}
	for key, value := range meta {
		if !strings.HasPrefix(key, actionPrefix) {
			continue
		}
		rest := strings.TrimPrefix(key, actionPrefix)
		if isAttr(rest) {
			continue
		}
		name := strings.TrimSpace(rest)
		if name == "" {
			continue
		}
		action, err := parseProcessAction(value)
		if err != nil {
			return ProcessConfig{}, "", fmt.Errorf("app %q action %q: %w", app.Name, name, err)
		}
		action.Description = strings.TrimSpace(meta[actionPrefix+name+".description"])
		action.Risk = strings.TrimSpace(meta[actionPrefix+name+".risk"])
		action.Mutating = metaTrue(meta[actionPrefix+name+".mutating"])
		action.ReadOnly = metaTrue(meta[actionPrefix+name+".read_only"])
		action.DryRunParam = strings.TrimSpace(meta[actionPrefix+name+".dry_run_param"])
		cfg.Actions[name] = action
	}
	return cfg, base, nil
}

// parseProcessAction reads the compact "METHOD /path?wait=param" form.
//
// The compact form is on purpose: a declaration that needs five lines of JSON for one endpoint is one
// nobody writes correctly by hand, and this runtime already has a place for the verbose version (a JSON
// file, when it becomes worth it).
func parseProcessAction(raw string) (ProcessAction, error) {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return ProcessAction{}, fmt.Errorf("empty declaration")
	}
	action := ProcessAction{Method: http.MethodPost}
	path := fields[0]
	if len(fields) > 1 {
		switch strings.ToUpper(fields[0]) {
		case "GET", "POST", "PUT", "PATCH", "DELETE":
			action.Method = strings.ToUpper(fields[0])
			path = fields[1]
		}
	}
	if !strings.HasPrefix(path, "/") {
		return ProcessAction{}, fmt.Errorf("%q must start with /", path)
	}
	// The query part of the declaration carries the wait parameter name and its default.
	if i := strings.Index(path, "?"); i >= 0 {
		query := path[i+1:]
		path = path[:i]
		for _, pair := range strings.Split(query, "&") {
			key, value, ok := strings.Cut(pair, "=")
			if !ok {
				continue
			}
			key, value = strings.TrimSpace(key), strings.TrimSpace(value)
			if key == "" {
				continue
			}
			// "wait=30" both names the parameter and sets its default.
			action.WaitParam = key
			action.DefaultWait = atoiOr(value, 0)
		}
	}
	action.Path = path
	return action, nil
}

func metaTrue(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func atoiOr(s string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
		return n
	}
	return def
}

// invokeProcess calls a process app.
//
// Three rules, and they are the reason this is not just an HTTP forwarder:
//
// The action must be declared. An action name that is not in the app's list is refused here rather than
// forwarded, because forwarding it would make this runtime a proxy that can reach any path on the app -
// including paths the app exposes for its own UI and never meant an agent to call.
//
// The destination is the app's declared base plus the declared path. The model supplies the payload,
// never the address.
//
// Discovery is available as an action of its own. A model that can read the app's own description of
// itself makes fewer wrong calls than one working from a prompt.
func invokeProcess(ctx context.Context, app InnerApp, req InvokeRequest) InvokeResult {
	cfg, base, err := processConfigOf(app)
	if err != nil {
		return InvokeResult{Error: err.Error(), Kind: "process"}
	}

	action := strings.TrimSpace(req.Action)
	if action == "" {
		action = strings.TrimSpace(req.Capability)
	}
	// "info" and "discover" both mean "tell me what you can do": info is the built-in every app kind
	// answers, discover is the process app's own endpoint.
	if action == "" || action == "info" {
		meta := map[string]any{
			"name": app.Name, "kind": "process", "base_url": base,
			"actions": processActionNames(cfg),
		}
		if cfg.Discover != "" {
			meta["discover"] = cfg.Discover
		}
		if cfg.Health != "" {
			meta["health"] = cfg.Health
		}
		return InvokeResult{Kind: "process", Output: app.Description, Meta: meta}
	}
	// "info" and "discover" are built in: info describes the app without a call, and discover asks the app
	// about itself. Neither is an exported capability the app chose to expose, so neither is subject to the
	// exports list - requiring an app to list "discover" among its own actions would be asking it to
	// declare that it can describe itself.
	if action == "discover" {
		if cfg.Discover == "" {
			return InvokeResult{Error: fmt.Sprintf("app %q declares no discover endpoint", app.Name), Kind: "process"}
		}
		return doProcessCall(ctx, app.Name, cfg, base, ProcessAction{Method: http.MethodGet, Path: cfg.Discover, Description: "discovery"}, "")
	}

	// The exports list narrows what an agent may call. Invoke checks the capability field, but the action
	// resolved above can come from the other field, so the check has to be made on the name that will
	// actually be called: a guard on only one of the two can be walked around with the other.
	if len(app.Exports) > 0 && !exportAllowed(app.Exports, action) {
		return InvokeResult{Error: fmt.Sprintf("action %q not in exports %v", action, app.Exports), Kind: "process"}
	}

	decl, ok := cfg.Actions[action]
	if !ok {
		return InvokeResult{
			Error: fmt.Sprintf("app %q has no action %q; declared: %s", app.Name, action, strings.Join(processActionNames(cfg), ", ")),
			Kind:  "process",
		}
	}

	// The payload is the app's own JSON. Empty means "no body", which a GET needs and a POST usually
	// does not: sending "{}" to an endpoint that treats an empty body differently would be this layer
	// inventing semantics.
	payload := strings.TrimSpace(req.PayloadJSON)
	if payload == "" {
		payload = strings.TrimSpace(req.Input)
	}
	// A body that is not JSON cannot be what a JSON endpoint expects. Forwarding it would turn one clear
	// mistake in the caller into a parse error from the app, which the model then has to decode; saying so
	// here tells it how to fix the call. A GET sends no body, so whatever was put in the input field for it
	// is ignored rather than refused.
	if payload != "" && !strings.EqualFold(decl.Method, http.MethodGet) && !json.Valid([]byte(payload)) {
		return InvokeResult{
			Error: fmt.Sprintf("action %q of app %q takes a JSON body, but the payload is not valid JSON; "+
				"pass the app's own JSON as payload_json (invoke_app_capability) - call discover first to see its shape",
				action, app.Name),
			Kind: "process",
		}
	}
	return doProcessCall(ctx, app.Name, cfg, base, decl, payload)
}

// processBuiltinAction reports whether name is answered by this runtime for any process app rather than
// declared by the app: info describes the app without a call, and discover asks the app about itself.
// Neither is a capability the app chose to export, so neither is held to its exports list; requiring an
// app to list "discover" among its own actions would be asking it to declare that it can describe itself.
func processBuiltinAction(name string) bool {
	return name == "info" || name == "discover"
}

func processActionNames(cfg ProcessConfig) []string {
	names := make([]string, 0, len(cfg.Actions)+1)
	for name := range cfg.Actions {
		names = append(names, name)
	}
	names = append(names, "discover")
	return names
}

// doProcessCall performs one bounded request and returns the body.
func doProcessCall(ctx context.Context, appName string, cfg ProcessConfig, base string, action ProcessAction, payload string) InvokeResult {
	timeout := 120 * time.Second
	if cfg.TimeoutSeconds > 0 {
		timeout = time.Duration(cfg.TimeoutSeconds) * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	url := strings.TrimRight(base, "/") + action.Path
	method := action.Method
	if method == "" {
		method = http.MethodPost
	}

	var body io.Reader
	if method != http.MethodGet && payload != "" {
		body = bytes.NewReader([]byte(payload))
	} else if method != http.MethodGet && payload == "" {
		body = bytes.NewReader([]byte("{}"))
	}

	// The wait parameter is what turns "queued" into "done" for an app that does real work. Without it
	// the model has to poll, which doubles the tool calls of every dispatch and makes the outcome depend
	// on how lucky the polling was.
	if action.WaitParam != "" {
		wait := action.DefaultWait
		sep := "?"
		if strings.Contains(url, "?") {
			sep = "&"
		}
		url += sep + action.WaitParam + "=" + strconv.Itoa(wait)
	}

	httpReq, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return InvokeResult{Error: fmt.Sprintf("app %q: %v", appName, err), Kind: "process"}
	}
	if body != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	httpReq.Header.Set("Accept", "application/json")

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return InvokeResult{Error: fmt.Sprintf("app %q: %v", appName, err), Kind: "process"}
	}
	defer resp.Body.Close()

	maxBody := int64(64 << 10)
	if cfg.MaxResponseBytes > 0 {
		maxBody = int64(cfg.MaxResponseBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return InvokeResult{Error: fmt.Sprintf("app %q: reading response: %v", appName, err), Kind: "process"}
	}
	truncated := int64(len(raw)) > maxBody
	if truncated {
		raw = raw[:maxBody]
	}

	out := string(raw)
	if truncated {
		out += "\n… (response truncated to " + strconv.Itoa(int(maxBody)) + " bytes)"
	}

	// A process app's rejection is information, not a failure of this layer: the app already explains
	// which field was wrong and what to do. Passing the status and body through unchanged keeps that
	// explanation intact instead of replacing it with "HTTP 400".
	meta := map[string]any{"action": actionNameOf(action), "status": resp.StatusCode}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return InvokeResult{Error: out, Kind: "process", Meta: meta}
	}
	return InvokeResult{Output: out, Kind: "process", Meta: meta}
}

func actionNameOf(action ProcessAction) string {
	return strings.TrimPrefix(action.Path, "/")
}
