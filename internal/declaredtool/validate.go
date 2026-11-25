package declaredtool

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"agentgo/internal/governance"
)

// Validation is where this feature is made safe or not. Everything below runs when the declaration
// loads, not when a call is made, because a declaration that cannot be trusted must never become a
// tool the model can see: by then the model has already been told the tool exists and will keep trying
// to use it.
//
// The rules are not style preferences. Each one closes a way a person (or a copied file) could give the
// model a capability the approval policy does not know how to govern.

// reservedPrefixes are name prefixes that already mean something to this runtime. A declared tool
// starting with one would be mistaken for a built-in by whatever looks at the prefix.
var reservedPrefixes = []string{"mcp:", "re_", "browser_", "code_", "shell_", "memory_", "office_", "computer_"}

// Validate checks one declaration in isolation. Cross-checks that need the registry (name collisions
// with built-in tools) happen in Register, where the registry is available.
func (t DeclaredTool) Validate() error {
	name := strings.TrimSpace(t.Name)
	if name == "" {
		return fmt.Errorf("tool has no name")
	}
	if name != t.Name {
		return fmt.Errorf("tool name %q has surrounding spaces", t.Name)
	}
	for _, prefix := range reservedPrefixes {
		if strings.HasPrefix(name, prefix) {
			// Not because the prefix is magic, but because a declared tool that looks built-in will be
			// treated as built-in by anything that classifies by name, including people reading an
			// audit log.
			return fmt.Errorf("tool name %q uses the reserved prefix %q; declared tools keep their own namespace", name, prefix)
		}
	}
	if strings.TrimSpace(t.Description) == "" {
		// The description is the entire interface a model has. A tool without one works and is never
		// called, which is the worst kind of broken: nothing reports an error.
		return fmt.Errorf("tool %q has no description; the model chooses by description, so an empty one makes it unusable", name)
	}
	if t.Parameters != nil {
		if kind, ok := t.Parameters["type"]; !ok || kind != "object" {
			return fmt.Errorf("tool %q parameters must be a JSON Schema object (\"type\": \"object\")", name)
		}
	}

	risk, err := t.riskLevel()
	if err != nil {
		return err
	}
	// A declared tool that changes something and claims to be LOW risk would be approved silently by a
	// policy that trusts the declaration. This is the one rule that must never be relaxed: the whole
	// approval model rests on the risk being honest.
	if t.Mutating && (risk == governance.RiskLow || risk == "") {
		return fmt.Errorf("tool %q is mutating, so it must declare risk medium or higher; a mutating tool that claims LOW would be approved without asking", name)
	}

	if !t.Backend.Valid() {
		return fmt.Errorf("tool %q has backend %q; use %q or %q", name, t.Backend, BackendHTTP, BackendCommand)
	}
	switch t.Backend {
	case BackendHTTP:
		if t.Command != nil {
			return fmt.Errorf("tool %q is backend http but also declares command", name)
		}
		return t.validateHTTP()
	case BackendCommand:
		if t.HTTP != nil {
			return fmt.Errorf("tool %q is backend command but also declares http", name)
		}
		return t.validateCommand()
	}
	return nil
}

// riskLevel parses the risk label. An absent risk is LOW, matching how tools.Declare treats "".
func (t DeclaredTool) riskLevel() (governance.RiskLevel, error) {
	raw := strings.ToUpper(strings.TrimSpace(t.Risk))
	switch raw {
	case "":
		return governance.RiskLow, nil
	case "LOW":
		return governance.RiskLow, nil
	case "MEDIUM":
		return governance.RiskMedium, nil
	case "HIGH":
		return governance.RiskHigh, nil
	case "CRITICAL":
		return governance.RiskCritical, nil
	}
	return "", fmt.Errorf("tool %q has risk %q; use low, medium, high or critical", t.Name, t.Risk)
}

// RiskOrLow is the parsed risk, for callers that have already validated.
func (t DeclaredTool) RiskOrLow() governance.RiskLevel {
	risk, err := t.riskLevel()
	if err != nil {
		return governance.RiskLow
	}
	return risk
}

func (t DeclaredTool) validateHTTP() error {
	if t.HTTP == nil {
		return fmt.Errorf("tool %q is backend http but declares no http block", t.Name)
	}
	url := strings.TrimSpace(t.HTTP.URL)
	if url == "" {
		return fmt.Errorf("tool %q has no url", t.Name)
	}
	// Only http(s). A file:// or javascript: URL would make the "it cannot touch the filesystem" claim
	// false, and that claim is why this backend is the safer one.
	lower := strings.ToLower(url)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return fmt.Errorf("tool %q url %q must start with http:// or https://", t.Name, url)
	}
	if strings.ContainsAny(url, " \t\n") {
		return fmt.Errorf("tool %q url contains whitespace", t.Name)
	}
	switch strings.ToUpper(strings.TrimSpace(t.HTTP.Method)) {
	case "", "POST", "GET", "PUT", "PATCH", "DELETE":
	default:
		return fmt.Errorf("tool %q has method %q; use GET, POST, PUT, PATCH or DELETE", t.Name, t.HTTP.Method)
	}
	// A GET that mutates is contradictory, and the HTTP verb is what a receiving service reads.
	if t.Mutating && strings.EqualFold(strings.TrimSpace(t.HTTP.Method), "GET") {
		return fmt.Errorf("tool %q is mutating but uses GET; a mutating call must use POST, PUT, PATCH or DELETE", t.Name)
	}
	if t.HTTP.TimeoutSeconds < 0 {
		return fmt.Errorf("tool %q has a negative timeout", t.Name)
	}
	if t.HTTP.MaxResponseBytes < 0 {
		return fmt.Errorf("tool %q has a negative max_response_bytes", t.Name)
	}
	return nil
}

func (t DeclaredTool) validateCommand() error {
	if t.Command == nil {
		return fmt.Errorf("tool %q is backend command but declares no command block", t.Name)
	}
	program := strings.TrimSpace(t.Command.Program)
	if program == "" {
		return fmt.Errorf("tool %q has no program", t.Name)
	}
	// The program must be resolvable now. A declaration that cannot run would be offered to the model,
	// which would then try it, fail, and retry — the failure belongs here, at load, where it can be
	// reported once.
	if _, err := resolveProgram(program); err != nil {
		return fmt.Errorf("tool %q program %q cannot be found: %w", t.Name, program, err)
	}
	if t.Command.TimeoutSeconds < 0 {
		return fmt.Errorf("tool %q has a negative timeout", t.Name)
	}
	if t.Command.MaxOutputBytes < 0 {
		return fmt.Errorf("tool %q has a negative max_output_bytes", t.Name)
	}
	return nil
}

// resolveProgram finds an executable, or returns an error naming what was tried.
func resolveProgram(program string) (string, error) {
	// A path with a separator is used as given; a bare name goes through PATH.
	if strings.ContainsAny(program, `/\`) || filepath.IsAbs(program) {
		info, err := os.Stat(program)
		if err != nil {
			return "", err
		}
		if info.IsDir() {
			return "", fmt.Errorf("%s is a directory", program)
		}
		return program, nil
	}
	return exec.LookPath(program)
}

// ValidateManifest checks every declaration and returns the ones that cannot be used, keyed by name,
// plus a list of names that are declared twice. It does not stop at the first problem: a person fixing
// a file wants to see all of them.
func ValidateManifest(tools []DeclaredTool) (problems map[string]string, duplicates []string) {
	problems = map[string]string{}
	seen := map[string]struct{}{}
	for _, t := range tools {
		name := strings.TrimSpace(t.Name)
		if _, dup := seen[name]; dup && name != "" {
			duplicates = append(duplicates, name)
			continue
		}
		if name != "" {
			seen[name] = struct{}{}
		}
		if t.Disabled {
			// A disabled declaration is not validated beyond its name: it is not offered, so a stale
			// body cannot break the app. It is still reported if it cannot be parsed, which happens
			// before this point.
			continue
		}
		if err := t.Validate(); err != nil {
			problems[name] = err.Error()
		}
	}
	return problems, duplicates
}
