package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"
)

func writeVerifyFile(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestVerificationCommandDetectsGoAndNarrowsTarget(t *testing.T) {
	root := t.TempDir()
	writeVerifyFile(t, root, "go.mod", "module example.com/x\n")
	writeVerifyFile(t, root, "internal/pkg/x.go", "package pkg\n")
	kind, cmd, err := verificationCommand(root, "auto", "internal/pkg/x.go", "")
	if err != nil || kind != "test" || cmd != "go test ./internal/pkg" {
		t.Fatalf("kind=%q cmd=%q err=%v", kind, cmd, err)
	}
	_, cmd, err = verificationCommand(root, "lint", "internal/pkg", "")
	if err != nil || cmd != "go vet ./internal/pkg" {
		t.Fatalf("cmd=%q err=%v", cmd, err)
	}
	_, cmd, err = verificationCommand(root, "test", "./internal/...", "")
	if err != nil || cmd != "go test ./internal/..." {
		t.Fatalf("recursive package pattern cmd=%q err=%v", cmd, err)
	}
}

func TestVerificationCommandRejectsAnInvalidGoTarget(t *testing.T) {
	root := t.TempDir()
	writeVerifyFile(t, root, "go.mod", "module example.com/x\n")
	if _, _, err := verificationCommand(root, "test", "../outside;rm", ""); err == nil || !strings.Contains(err.Error(), "invalid Go verification target") {
		t.Fatalf("invalid target must not widen to the whole project: %v", err)
	}
}

func TestVerificationCommandUsesNodeScripts(t *testing.T) {
	root := t.TempDir()
	writeVerifyFile(t, root, "package.json", `{"scripts":{"build":"tsc","lint":"eslint ."}}`)
	kind, cmd, err := verificationCommand(root, "auto", "", "")
	if err != nil || kind != "build" || cmd != "npm run build" {
		t.Fatalf("kind=%q cmd=%q err=%v", kind, cmd, err)
	}
	if _, _, err := verificationCommand(root, "test", "", ""); err == nil || !strings.Contains(err.Error(), `no "test" script`) {
		t.Fatalf("missing script must be explicit: %v", err)
	}
}

func TestVerificationCommandRequiresExplicitCommandForCommandKind(t *testing.T) {
	if _, _, err := verificationCommand(t.TempDir(), "command", "", ""); err == nil {
		t.Fatal("kind command without command must fail")
	}
	kind, cmd, err := verificationCommand(t.TempDir(), "command", "", "echo ok")
	if err != nil || kind != "command" || cmd != "echo ok" {
		t.Fatalf("kind=%q cmd=%q err=%v", kind, cmd, err)
	}
}

func TestVerificationSummaryQuotesFailureLines(t *testing.T) {
	s := verificationSummary("noise\n--- FAIL: TestX (0.01s)\nmore", "", 1)
	if !strings.Contains(s, "exit code 1") || !strings.Contains(s, "--- FAIL: TestX") {
		t.Fatalf("summary=%q", s)
	}
	if got := verificationSummary("", "", 0); !strings.Contains(got, "passed") {
		t.Fatalf("success summary=%q", got)
	}
	if got := verificationSummary("", "foo.go:3: error: broken", 2); !strings.Contains(got, "error: broken") {
		t.Fatalf("compiler error summary=%q", got)
	}
}

func TestCodeVerifyToolReturnsStructuredOutput(t *testing.T) {
	r := NewRegistry()
	if err := registerCodeVerify(r, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	tl, ok := r.Get("code_verify")
	if !ok {
		t.Fatal("code_verify is not registered")
	}
	out, err := tl.(einotool.InvokableTool).InvokableRun(context.Background(), `{"kind":"command","command":"echo verify-ok"}`)
	if err != nil {
		t.Fatal(err)
	}
	var decoded codeVerifyOutput
	if err := json.Unmarshal([]byte(out), &decoded); err != nil {
		t.Fatalf("output is not structured JSON: %q: %v", out, err)
	}
	if decoded.ExitCode != 0 || decoded.Command != "echo verify-ok" || !strings.Contains(decoded.Stdout, "verify-ok") || decoded.Summary == "" {
		t.Fatalf("decoded=%+v raw=%s", decoded, out)
	}
}
