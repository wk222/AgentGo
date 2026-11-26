package apps

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// An app can describe itself in its own directory, so connecting a program to this runtime is a file the
// program's author writes rather than a registry entry someone types into a dialog.
//
// The file is called agentgo-app.json and lives beside the program. Scanning a set of directories for it
// is what turns "there is a useful program on this machine" into "the agent can use it" without editing
// Go, and it keeps the declaration with the thing it describes: a declaration in a central file goes
// stale the moment the app moves, and nobody notices until an agent calls it.
const AppManifestFileName = "agentgo-app.json"

// AppDeclaration is what agentgo-app.json contains.
type AppDeclaration struct {
	// SchemaVersion is the format version. A future bump can migrate rather than guess.
	SchemaVersion int `json:"schema_version,omitempty"`
	// Name is the app's identity in this runtime. It must be stable: an audit row and a workflow node
	// both refer to it.
	Name string `json:"name"`
	// Description is what the model reads to decide whether this app can help.
	Description string `json:"description,omitempty"`
	// Kind is process for an external program that exposes HTTP. The other kinds need no file: a workflow
	// app is a definition this runtime already holds, and a ui app is a bundle it serves.
	Kind string `json:"kind"`
	// BaseURL is the app's origin, e.g. http://127.0.0.1:17890.
	BaseURL string `json:"base_url,omitempty"`
	// Discover is a GET endpoint that returns what the app can do.
	Discover string `json:"discover,omitempty"`
	// Health is a cheap GET that tells "not running" from "running but failing".
	Health string `json:"health,omitempty"`
	// Actions declares what may be called. An action not in this list is refused rather than forwarded:
	// forwarding would let the model reach any path the app exposes, including the ones it keeps for its
	// own UI.
	Actions []AppActionDeclaration `json:"actions,omitempty"`
	// TimeoutSeconds bounds one call.
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
	// MaxResponseBytes caps what is returned to the model.
	MaxResponseBytes int `json:"max_response_bytes,omitempty"`
	// Start says how this runtime may start the program itself. Without it the app is only ever used
	// while something else keeps it running.
	Start *AppStart `json:"start,omitempty"`
	// Enabled defaults to true. A declaration present but disabled is still discovered, so the app shows
	// up in a list with a reason instead of vanishing.
	Enabled *bool `json:"enabled,omitempty"`
	// Source is the file this came from; filled in by the loader.
	Source string `json:"-"`
}

// AppActionDeclaration is one callable endpoint.
type AppActionDeclaration struct {
	Name string `json:"name"`
	// Method defaults to POST.
	Method string `json:"method,omitempty"`
	// Path is appended to the app's base URL.
	Path string `json:"path"`
	// Description is what the model reads to choose this action.
	Description string `json:"description,omitempty"`
	// WaitParam names a query parameter meaning "block until finished, up to N seconds". An app that
	// queues work needs it: without it the model gets "queued" and must poll.
	WaitParam string `json:"wait_param,omitempty"`
	// DefaultWait is the wait sent when the caller does not choose one.
	DefaultWait int `json:"default_wait,omitempty"`
	// Risk is this action's risk, in the same vocabulary the policy uses. A dispatch to a real chat group
	// is HIGH; a status read is LOW.
	Risk string `json:"risk,omitempty"`
	// Mutating says the action changes something outside this process.
	Mutating bool `json:"mutating,omitempty"`
	// ReadOnly says a non-GET action only reads. A POST that carries a query in its body is common, so the
	// method alone cannot tell a read from a write; without this word every non-GET action is treated as
	// changing something, because a declaration can only err towards asking.
	ReadOnly bool `json:"read_only,omitempty"`
	// DryRunParam names the field a dry run is expressed with, and is not sent here: it is documented so a
	// person reading the declaration knows which field the app uses for it.
	DryRunParam string `json:"dry_run_param,omitempty"`
}

// AppStart is how the runtime may start a program.
//
// Starting a program runs code that sits on disk, which is the one thing in this file that is not just
// description, so it is deliberately plain: an argument vector (never a shell line, so nothing in it is
// interpreted), a folder that must stay inside the declaration's own, and some environment. A person
// approves each start with the real command line in front of them.
type AppStart struct {
	// Command is the program and its arguments, e.g. ["python", "server.py"].
	Command []string `json:"command"`
	// Cwd is relative to the folder holding agentgo-app.json; empty means that folder. It may not leave it.
	Cwd string `json:"cwd,omitempty"`
	// Env is added to the program's environment.
	Env map[string]string `json:"env,omitempty"`
	// ReadySeconds bounds the wait for the health endpoint after starting. 0 means 20.
	ReadySeconds int `json:"ready_seconds,omitempty"`
}

// Disabled reports whether the declaration turns the app off.
func (d AppDeclaration) Disabled() bool {
	return d.Enabled != nil && !*d.Enabled
}

// Validate checks the declaration. A process app without a base URL, or an action without a path, would
// be offered to the model and then fail every call, so they are refused at load.
func (d AppDeclaration) Validate() error {
	name := strings.TrimSpace(d.Name)
	if name == "" {
		return fmt.Errorf("no name")
	}
	if name != d.Name {
		return fmt.Errorf("name %q has surrounding spaces", d.Name)
	}
	kind := strings.ToLower(strings.TrimSpace(d.Kind))
	if kind == "" {
		return fmt.Errorf("%q has no kind", name)
	}
	if kind != "process" {
		// Only process apps are described by a file. A workflow or ui app is already registered in this
		// runtime, and a declaration would be a second place for the same fact to live.
		return fmt.Errorf("%q has kind %q; only process apps are declared in %s", name, kind, AppManifestFileName)
	}
	base := strings.TrimSpace(d.BaseURL)
	if base == "" {
		return fmt.Errorf("%q is a process app but declares no base_url", name)
	}
	lower := strings.ToLower(base)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return fmt.Errorf("%q base_url %q must start with http:// or https://", name, base)
	}
	seen := map[string]struct{}{}
	for i, a := range d.Actions {
		an := strings.TrimSpace(a.Name)
		if an == "" {
			return fmt.Errorf("%q action %d has no name", name, i)
		}
		if _, dup := seen[an]; dup {
			return fmt.Errorf("%q declares action %q twice", name, an)
		}
		seen[an] = struct{}{}
		if !strings.HasPrefix(strings.TrimSpace(a.Path), "/") {
			return fmt.Errorf("%q action %q path %q must start with /", name, an, a.Path)
		}
		switch strings.ToUpper(strings.TrimSpace(a.Method)) {
		case "", "GET", "POST", "PUT", "PATCH", "DELETE":
		default:
			return fmt.Errorf("%q action %q has method %q", name, an, a.Method)
		}
		if a.Mutating && strings.EqualFold(strings.TrimSpace(a.Risk), "low") {
			return fmt.Errorf("%q action %q is mutating but declares low risk; a mutating action must be at least medium", name, an)
		}
		if a.Mutating && a.ReadOnly {
			return fmt.Errorf("%q action %q is both mutating and read_only", name, an)
		}
		switch strings.ToLower(strings.TrimSpace(a.Risk)) {
		case "", "low", "medium", "high", "critical":
		default:
			return fmt.Errorf("%q action %q has risk %q; use low, medium, high or critical", name, an, a.Risk)
		}
	}
	return d.validateStart(name)
}

// validateStart refuses a start block that could run something other than what it appears to run.
func (d AppDeclaration) validateStart(name string) error {
	if d.Start == nil {
		return nil
	}
	cmd := d.Start.Command
	if len(cmd) == 0 || strings.TrimSpace(cmd[0]) == "" {
		return fmt.Errorf("%q start has no command; give the program and its arguments as a list, e.g. [\"python\", \"server.py\"]", name)
	}
	for _, part := range cmd {
		if strings.ContainsRune(part, 0) {
			return fmt.Errorf("%q start command contains a NUL byte", name)
		}
	}
	// The command is an argument vector, so a single element holding a whole shell line ("python a.py &&
	// rm x") can only be a mistake: it would be looked up as one program name and never run. Say so now.
	if first := strings.TrimSpace(cmd[0]); len(cmd) == 1 && strings.ContainsAny(first, " \t") && !strings.ContainsAny(first, `\/`) {
		return fmt.Errorf("%q start command %q looks like a shell line; give the program and each argument as separate list items", name, first)
	}
	if d.Start.Cwd != "" {
		clean := filepath.Clean(filepath.FromSlash(d.Start.Cwd))
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return fmt.Errorf("%q start cwd %q must be a folder inside the declaration's own folder", name, d.Start.Cwd)
		}
	}
	if d.Start.ReadySeconds < 0 || d.Start.ReadySeconds > 600 {
		return fmt.Errorf("%q start ready_seconds %d is out of range 0..600", name, d.Start.ReadySeconds)
	}
	return validateStartEnv(name, d.Start.Env)
}

// ToInnerApp turns a declaration into the runtime's app record.
func (d AppDeclaration) ToInnerApp() InnerApp {
	meta := map[string]string{
		processBaseURLKey: strings.TrimSpace(d.BaseURL),
	}
	if d.Discover != "" {
		meta["process.discover"] = strings.TrimSpace(d.Discover)
	}
	if d.Health != "" {
		meta["process.health"] = strings.TrimSpace(d.Health)
	}
	if d.TimeoutSeconds > 0 {
		meta["process.timeout_seconds"] = fmt.Sprintf("%d", d.TimeoutSeconds)
	}
	if d.MaxResponseBytes > 0 {
		meta["process.max_response_bytes"] = fmt.Sprintf("%d", d.MaxResponseBytes)
	}
	meta["app.source"] = d.Source

	exports := make([]string, 0, len(d.Actions))
	for _, a := range d.Actions {
		name := strings.TrimSpace(a.Name)
		exports = append(exports, name)
		meta["process.action."+name] = compactAction(a)
		if a.Description != "" {
			meta["process.action."+name+".description"] = a.Description
		}
		if a.Risk != "" {
			meta["process.action."+name+".risk"] = a.Risk
		}
		if a.Mutating {
			meta["process.action."+name+".mutating"] = "true"
		}
		if a.ReadOnly {
			meta["process.action."+name+".read_only"] = "true"
		}
		if a.DryRunParam != "" {
			meta["process.action."+name+".dry_run_param"] = a.DryRunParam
		}
	}
	d.startMetadata(meta)

	return InnerApp{
		Name:        strings.TrimSpace(d.Name),
		Description: d.Description,
		Kind:        "process",
		Metadata:    meta,
		Exports:     exports,
		// A declaration is an explicit act, so it is enabled unless it says otherwise.
		Enabled: !d.Disabled(),
	}
}

// compactAction renders the "METHOD /path?wait=n" form the process config reads.
func compactAction(a AppActionDeclaration) string {
	method := strings.ToUpper(strings.TrimSpace(a.Method))
	if method == "" {
		method = "POST"
	}
	out := method + " " + strings.TrimSpace(a.Path)
	if a.WaitParam != "" {
		out += "?" + a.WaitParam + "=" + fmt.Sprintf("%d", a.DefaultWait)
	}
	return out
}

// LoadAppDeclaration reads one agentgo-app.json.
func LoadAppDeclaration(path string) (AppDeclaration, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return AppDeclaration{}, err
	}
	var d AppDeclaration
	if err := json.Unmarshal(b, &d); err != nil {
		return AppDeclaration{}, fmt.Errorf("%s: %w", path, err)
	}
	d.Source = path
	return d, nil
}

// DiscoveredApps is what a scan found.
type DiscoveredApps struct {
	Apps []AppDeclaration
	// Problems maps a file path to why it could not be used. Both halves are reported: a declaration that
	// failed must say why, or the person who wrote it has no way to fix it.
	Problems map[string]string
}

// DiscoverApps scans the given directories for agentgo-app.json, one level deep.
//
// One level is deliberate: a declaration lives beside the program it describes, and recursing would find
// the same app through a build directory and through its source, producing two entries for one capability
// and an ambiguous answer to "which one did the agent call".
func DiscoverApps(dirs []string) DiscoveredApps {
	out := DiscoveredApps{Problems: map[string]string{}}
	seen := map[string]string{}
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			// A directory that does not exist is not a problem: the scan list is broad and most of it will
			// be absent on any given machine.
			continue
		}
		candidates := []string{filepath.Join(dir, AppManifestFileName)}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			candidates = append(candidates, filepath.Join(dir, e.Name(), AppManifestFileName))
		}
		for _, candidate := range candidates {
			if _, err := os.Stat(candidate); err != nil {
				continue
			}
			decl, err := LoadAppDeclaration(candidate)
			if err != nil {
				out.Problems[candidate] = err.Error()
				continue
			}
			if err := decl.Validate(); err != nil {
				out.Problems[candidate] = err.Error()
				continue
			}
			// Two declarations for one name would make "which app is this" ambiguous, and the audit would
			// not be able to tell them apart.
			if prev, dup := seen[decl.Name]; dup {
				out.Problems[candidate] = fmt.Sprintf("app %q is already declared by %s", decl.Name, prev)
				continue
			}
			seen[decl.Name] = candidate
			out.Apps = append(out.Apps, decl)
		}
	}
	sort.Slice(out.Apps, func(i, j int) bool { return out.Apps[i].Name < out.Apps[j].Name })
	return out
}
