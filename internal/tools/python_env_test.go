package tools

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

func TestValidPackageSpec(t *testing.T) {
	for _, ok := range []string{"openpyxl", "requests==2.32.0", "pandas[excel]>=2", "numpy~=1.26", "python-docx"} {
		if !ValidPackageSpec(ok) {
			t.Errorf("%q should be a valid package spec", ok)
		}
	}
	for _, bad := range []string{"", "-e git://x", "--index-url http://evil", "requests; rm -rf /", "a|b", "$(x)", "requests`id`"} {
		if ValidPackageSpec(bad) {
			t.Errorf("%q should be refused", bad)
		}
	}
}

func TestPythonEnvSetupAndRun(t *testing.T) {
	if _, err := exec.LookPath("python"); err != nil {
		if _, err := exec.LookPath("python3"); err != nil {
			t.Skip("no python on PATH")
		}
	}
	env := newPythonEnv(t.TempDir())
	ctx := context.Background()

	if out := env.status(ctx); !out.Success || !strings.Contains(out.Message, "not created") {
		t.Fatalf("status before setup = %+v", out)
	}
	if out := env.setup(ctx); !out.Success {
		t.Fatalf("setup failed: %+v", out)
	}
	if out := env.setup(ctx); !out.Success || !strings.Contains(out.Message, "ready") {
		t.Fatalf("second setup should be a no-op success: %+v", out)
	}
	out := env.run(ctx, pythonEnvInput{Code: "print(40 + 2)"})
	if !out.Success || !strings.Contains(out.Stdout, "42") {
		t.Fatalf("run = %+v", out)
	}
	if out := env.run(ctx, pythonEnvInput{Code: "import sys; sys.exit(3)"}); out.Success || out.ExitCode != 3 {
		t.Fatalf("failing run should report its exit code: %+v", out)
	}
}

func TestPythonEnvInstallRefusesBadSpecsBeforeRunning(t *testing.T) {
	env := newPythonEnv(t.TempDir())
	out := env.install(context.Background(), pythonEnvInput{Packages: []string{"--index-url", "http://evil"}})
	if out.Success || !strings.Contains(out.Message, "invalid package spec") {
		t.Fatalf("install must refuse option-like specs: %+v", out)
	}
}
