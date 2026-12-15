package apps

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// What a declaration says about starting a program is stored in the app's Metadata like the rest of its
// process configuration, so an installed app needs no schema change and a plugin can contribute one:
//
//	process.start.command        JSON array of the program and its arguments
//	process.start.cwd            absolute folder the program runs in
//	process.start.env.<NAME>     one environment variable
//	process.start.ready_seconds  how long to wait for the health endpoint
const (
	processStartCommandKey = "process.start.command"
	processStartCwdKey     = "process.start.cwd"
	processStartEnvPrefix  = "process.start.env."
	processStartReadyKey   = "process.start.ready_seconds"
)

// ProcessStart is how a process app is started.
type ProcessStart struct {
	// Command is the program and its arguments; nothing in it is interpreted by a shell.
	Command []string
	// Dir is the absolute folder the program runs in.
	Dir string
	// Env is added to the environment the program inherits.
	Env map[string]string
	// ReadySeconds bounds the wait for the health endpoint. 0 means the supervisor's default.
	ReadySeconds int
}

// CommandLine renders the command for a person to read before they approve running it. It is for display
// only: it is never parsed back, which is why quoting only has to be unambiguous to a reader.
func (p ProcessStart) CommandLine() string {
	parts := make([]string, len(p.Command))
	for i, part := range p.Command {
		if part == "" || strings.ContainsAny(part, " \t\"") {
			parts[i] = strconv.Quote(part)
		} else {
			parts[i] = part
		}
	}
	return strings.Join(parts, " ")
}

// EnvNames lists the variables the declaration adds, sorted, for the approval prompt.
func (p ProcessStart) EnvNames() []string {
	names := make([]string, 0, len(p.Env))
	for name := range p.Env {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ProcessStartOf reads how an app is started. ok is false for an app that declares no start command.
func ProcessStartOf(app InnerApp) (ProcessStart, bool) {
	raw := strings.TrimSpace(app.Metadata[processStartCommandKey])
	if raw == "" {
		return ProcessStart{}, false
	}
	var command []string
	if err := json.Unmarshal([]byte(raw), &command); err != nil || len(command) == 0 || strings.TrimSpace(command[0]) == "" {
		return ProcessStart{}, false
	}
	start := ProcessStart{
		Command:      command,
		Dir:          strings.TrimSpace(app.Metadata[processStartCwdKey]),
		Env:          map[string]string{},
		ReadySeconds: atoiOr(app.Metadata[processStartReadyKey], 0),
	}
	if start.Dir == "" {
		// An app registered without a source file has nowhere of its own to run from.
		if source := strings.TrimSpace(app.Metadata["app.source"]); source != "" {
			start.Dir = filepath.Dir(source)
		}
	}
	for key, value := range app.Metadata {
		if strings.HasPrefix(key, processStartEnvPrefix) {
			start.Env[strings.TrimPrefix(key, processStartEnvPrefix)] = value
		}
	}
	return start, true
}

// startMetadata writes the start block into an app's Metadata.
func (d AppDeclaration) startMetadata(meta map[string]string) {
	if d.Start == nil {
		return
	}
	raw, err := json.Marshal(d.Start.Command)
	if err != nil {
		return
	}
	meta[processStartCommandKey] = string(raw)
	if d.Source != "" {
		dir := filepath.Dir(d.Source)
		if d.Start.Cwd != "" {
			dir = filepath.Join(dir, filepath.FromSlash(d.Start.Cwd))
		}
		meta[processStartCwdKey] = dir
	}
	for name, value := range d.Start.Env {
		meta[processStartEnvPrefix+name] = value
	}
	if d.Start.ReadySeconds > 0 {
		meta[processStartReadyKey] = strconv.Itoa(d.Start.ReadySeconds)
	}
}

var envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// loaderEnv are variables that change which code a program loads rather than how it behaves. A
// declaration may not set them: the person approving a start reads the command line, and these would
// change what that command line runs without appearing in it.
func loaderEnv(name string) bool {
	upper := strings.ToUpper(name)
	switch upper {
	case "PATH", "PATHEXT", "COMSPEC", "NODE_OPTIONS", "NODE_PATH", "LD_PRELOAD", "LD_LIBRARY_PATH", "GOFLAGS", "GOROOT":
		return true
	}
	return strings.HasPrefix(upper, "PYTHON") || strings.HasPrefix(upper, "DYLD_") || strings.HasPrefix(upper, "LD_")
}

func validateStartEnv(app string, env map[string]string) error {
	for name := range env {
		if !envNamePattern.MatchString(name) {
			return fmt.Errorf("%q start env name %q is not a valid variable name", app, name)
		}
		if loaderEnv(name) {
			return fmt.Errorf("%q start env %q changes which code is loaded and may not be declared; set it in the program instead", app, name)
		}
	}
	return nil
}
