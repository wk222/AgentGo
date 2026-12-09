package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool/utils"
)

type codeVerifyInput struct {
	Kind           string `json:"kind,omitempty" jsonschema:"description=auto, test, build, lint, or command; default auto"`
	Target         string `json:"target,omitempty" jsonschema:"description=Optional workspace-relative package, directory, or file used to narrow verification"`
	Command        string `json:"command,omitempty" jsonschema:"description=Explicit verification command; requires kind command. Prefer generated project commands when possible"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"description=Optional time limit in seconds; same default and maximum as execute_bash"`
}

type codeVerifyOutput struct {
	Kind       string `json:"kind"`
	Target     string `json:"target,omitempty"`
	Command    string `json:"command"`
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Summary    string `json:"summary"`
}

func registerCodeVerify(r *Registry, workspaceRoot string) error {
	root := workspaceRoot
	t, err := utils.InferTool("code_verify",
		"Run a structured project verification command and report command, exit code, duration, bounded output, and the first failure lines. Use this after code edits instead of ad hoc shell commands when possible. kind auto detects Go, Node, Rust, or Python; test/build/lint select that verification; command runs an explicit verification command. HIGH RISK because verification executes project commands — requires user approval. "+shellKindNote()+shellTimeoutNote(),
		func(ctx context.Context, in codeVerifyInput) (codeVerifyOutput, error) {
			ws := workspaceRootFor(ctx, root)
			kind, cmd, err := verificationCommand(ws, in.Kind, in.Target, in.Command)
			if err != nil {
				return codeVerifyOutput{}, err
			}
			started := time.Now()
			out, err := execBash(ctx, ws, cmd, in.TimeoutSeconds)
			if err != nil {
				return codeVerifyOutput{}, err
			}
			out.Stdout = boundedVerificationOutput(out.Stdout)
			out.Stderr = boundedVerificationOutput(out.Stderr)
			return codeVerifyOutput{
				Kind: kind, Target: in.Target, Command: cmd, ExitCode: out.ExitCode,
				DurationMS: time.Since(started).Milliseconds(), Stdout: out.Stdout, Stderr: out.Stderr,
				Summary: verificationSummary(out.Stdout, out.Stderr, out.ExitCode),
			}, nil
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}

var verifyTargetRe = regexp.MustCompile(`^[A-Za-z0-9_./@+-]+$`)

func verificationCommand(root, kind, target, explicit string) (string, string, error) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == "" {
		kind = "auto"
	}
	explicit = strings.TrimSpace(explicit)
	if explicit != "" {
		if kind != "command" && kind != "auto" {
			return "", "", fmt.Errorf("command is only accepted with kind command")
		}
		return "command", explicit, nil
	}
	if kind == "command" {
		return "", "", fmt.Errorf("kind command requires command")
	}
	if kind != "auto" && kind != "test" && kind != "build" && kind != "lint" {
		return "", "", fmt.Errorf("unknown verification kind %q", kind)
	}

	ecosystem := detectVerificationEcosystem(root)
	switch ecosystem {
	case "go":
		if kind == "auto" {
			kind = "test"
		}
		var err error
		target, err = normalizeGoVerifyTarget(root, target)
		if err != nil {
			return "", "", err
		}
		if target == "" {
			target = "./..."
		}
		verb := kind
		if kind == "lint" {
			verb = "vet"
		}
		return kind, "go " + verb + " " + target, nil
	case "node":
		scripts := nodeScripts(root)
		if kind == "auto" {
			for _, k := range []string{"test", "build", "lint"} {
				if scripts[k] {
					kind = k
					break
				}
			}
		}
		if !scripts[kind] {
			return "", "", fmt.Errorf("package.json has no %q script; use kind command with the exact verification command", kind)
		}
		if kind == "test" {
			return kind, "npm test", nil
		}
		return kind, "npm run " + kind, nil
	case "rust":
		if kind == "auto" {
			kind = "test"
		}
		if kind == "lint" {
			return kind, "cargo clippy", nil
		}
		return kind, "cargo " + kind, nil
	case "python":
		if kind == "auto" || kind == "test" {
			return "test", "python -m pytest", nil
		}
		if kind == "build" {
			return kind, "python -m compileall .", nil
		}
		return "", "", fmt.Errorf("no standard Python lint command is configured; use kind command")
	}
	return "", "", fmt.Errorf("could not detect a Go, Node, Rust, or Python project in the workspace; use kind command with the exact verification command")
}

func detectVerificationEcosystem(root string) string {
	for _, check := range []struct{ file, eco string }{
		{"go.mod", "go"}, {"package.json", "node"}, {"Cargo.toml", "rust"}, {"pyproject.toml", "python"}, {"requirements.txt", "python"},
	} {
		if st, err := os.Stat(filepath.Join(root, check.file)); err == nil && !st.IsDir() {
			return check.eco
		}
	}
	return ""
}

func normalizeGoVerifyTarget(root, target string) (string, error) {
	target = strings.TrimSpace(strings.ReplaceAll(target, "\\", "/"))
	if target == "" || target == "." {
		return "", nil
	}
	if !verifyTargetRe.MatchString(target) || hasDotDotPathSegment(target) {
		return "", fmt.Errorf("invalid Go verification target %q: use a workspace-relative package, directory, or file without shell punctuation or '..' path traversal", target)
	}
	// Keep Go's recursive package wildcard before any filesystem probing. On
	// Windows a trailing "..." is normalized away as trailing dots, so Stat can
	// otherwise turn ./internal/... into ./internal.
	if target == "..." || strings.HasSuffix(target, "/...") {
		if strings.HasPrefix(target, "./") {
			return target, nil
		}
		return "./" + target, nil
	}
	if abs, err := filepath.Abs(filepath.Join(root, filepath.FromSlash(target))); err == nil {
		if st, statErr := os.Stat(abs); statErr == nil {
			rel, relErr := filepath.Rel(root, abs)
			if relErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				if !st.IsDir() {
					rel = filepath.Dir(rel)
				}
				rel = filepath.ToSlash(rel)
				if rel == "." {
					return "./...", nil
				}
				return "./" + rel, nil
			}
		}
	}
	if strings.HasPrefix(target, "./") {
		return target, nil
	}
	return "./" + strings.TrimPrefix(target, "/"), nil
}

func hasDotDotPathSegment(target string) bool {
	for _, part := range strings.Split(target, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

func nodeScripts(root string) map[string]bool {
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	data, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil || json.Unmarshal(data, &pkg) != nil {
		return map[string]bool{}
	}
	out := map[string]bool{}
	for name := range pkg.Scripts {
		out[name] = true
	}
	return out
}

func boundedVerificationOutput(s string) string {
	const limit = 24000
	if len(s) <= limit {
		return s
	}
	keep := limit / 2
	return s[:keep] + fmt.Sprintf("\n...[verification output truncated: %d bytes dropped]...\n", len(s)-2*keep) + s[len(s)-keep:]
}

var verifyFailureLineRe = regexp.MustCompile(`(?i)(^--- FAIL:|^FAIL\b|^panic:|error\[|\berror:|failed|cannot find|undefined:|^# )`)

func verificationSummary(stdout, stderr string, exitCode int) string {
	if exitCode == 0 {
		return "verification passed with exit code 0"
	}
	var lines []string
	for _, stream := range []string{stderr, stdout} {
		for _, line := range strings.Split(stream, "\n") {
			line = strings.TrimSpace(line)
			if line != "" && verifyFailureLineRe.MatchString(line) {
				lines = append(lines, line)
				if len(lines) == 6 {
					break
				}
			}
		}
		if len(lines) == 6 {
			break
		}
	}
	if len(lines) == 0 {
		for _, stream := range []string{stderr, stdout} {
			parts := strings.Fields(stream)
			if len(parts) > 0 {
				lines = append(lines, strings.Join(parts[:min(len(parts), 24)], " "))
				break
			}
		}
	}
	if len(lines) == 0 {
		return fmt.Sprintf("verification failed with exit code %d and no output", exitCode)
	}
	return fmt.Sprintf("verification failed with exit code %d; first failure lines: %s", exitCode, strings.Join(lines, " | "))
}
