package tools

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

func TestNormalizeLang(t *testing.T) {
	for in, want := range map[string]string{
		"JS": "javascript", "node": "javascript", "golang": "go", "Python3": "python", "pwsh": "powershell", "R": "r",
	} {
		if got := normalizeLang(in); got != want {
			t.Errorf("normalizeLang(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidPkgSpec(t *testing.T) {
	for _, ok := range []string{"lodash", "@types/node", "express@4.19.2", "github.com/spf13/cobra@v1.8.0", "golang.org/x/text"} {
		if !validPkgSpec(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", "-g lodash", "a b", "a;b", "--registry=http://evil", "a|b"} {
		if validPkgSpec(bad) {
			t.Errorf("%q should be refused", bad)
		}
	}
}

func TestCodeEnvStatusAndJavaScriptRun(t *testing.T) {
	env := newCodeEnv(t.TempDir())
	ctx := context.Background()
	if out := env.status(ctx); !out.Success || !strings.Contains(out.Message, "python") {
		t.Fatalf("status = %+v", out)
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
	out := env.runScript(ctx, scriptRuntimes[0], pythonEnvInput{Code: "console.log('js', 20 + 22)"})
	if !out.Success || !strings.Contains(out.Stdout, "js 42") {
		t.Fatalf("javascript run = %+v", out)
	}
}

func TestCodeEnvGoRun(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	env := newCodeEnv(t.TempDir())
	out := env.runGo(context.Background(), pythonEnvInput{Code: "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"go\", 42) }\n"})
	if !out.Success || !strings.Contains(out.Stdout, "go 42") {
		t.Fatalf("go run = %+v", out)
	}
}

func TestCodeEnvMissingRuntimeIsHonest(t *testing.T) {
	env := newCodeEnv(t.TempDir())
	rt := langRuntime{name: "ruby", exes: []string{"agentgo-no-such-ruby"}, ext: "rb"}
	out := env.runScript(context.Background(), rt, pythonEnvInput{Code: "puts 1"})
	if out.Success || !strings.Contains(out.Message, "not found") {
		t.Fatalf("missing runtime must be reported, got %+v", out)
	}
}
