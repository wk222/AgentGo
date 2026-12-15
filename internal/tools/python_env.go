package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"agentgo/internal/processutil"

	"github.com/cloudwego/eino/components/tool/utils"
)

// The managed Python environment lets the agent provision what it needs instead of assuming the machine has it:
// one virtual environment under the product data directory, created from whatever Python the machine offers (or
// from a managed interpreter uv downloads), into which packages are installed on request. Tools the agent creates
// (create_tool) run under this interpreter once it exists, so a tool and the packages it needs stay together.
// Nothing here runs without the governance layer: manage_python_env is host execution and always asks first.

type pythonEnv struct {
	dir  string // <dataDir>/python-env
	venv string // <dir>/venv
}

func newPythonEnv(baseDir string) *pythonEnv {
	dir := filepath.Join(baseDir, "python-env")
	return &pythonEnv{dir: dir, venv: filepath.Join(dir, "venv")}
}

func venvPythonPath(venv string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(venv, "Scripts", "python.exe")
	}
	return filepath.Join(venv, "bin", "python")
}

func (e *pythonEnv) python() string { return venvPythonPath(e.venv) }

func (e *pythonEnv) ready() bool {
	_, err := os.Stat(e.python())
	return err == nil
}

// The managed interpreter, once registered, is what dynamic Python tools run under.
var managedPython struct {
	sync.RWMutex
	path string
}

func setManagedPythonEnv(e *pythonEnv) {
	managedPython.Lock()
	managedPython.path = e.python()
	managedPython.Unlock()
}

func managedPythonInterpreter() string {
	managedPython.RLock()
	p := managedPython.path
	managedPython.RUnlock()
	if p == "" {
		return ""
	}
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

type baseInterpreter struct {
	exe  string
	args []string // leading args before -m, e.g. -3 for the Windows py launcher
}

func findBasePython() (baseInterpreter, bool) {
	names := []string{"python", "python3"}
	if runtime.GOOS == "windows" {
		names = []string{"python", "python3", "py"}
	}
	for _, n := range names {
		p, err := exec.LookPath(n)
		if err != nil {
			continue
		}
		if n == "py" {
			return baseInterpreter{exe: p, args: []string{"-3"}}, true
		}
		return baseInterpreter{exe: p}, true
	}
	return baseInterpreter{}, false
}

var packageSpecPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+\-]*(\[[A-Za-z0-9,._\-]+\])?\s*([<>=!~]=?[^,;]+)?(,[<>=!~]=?[^,;]+)*$`)

// ValidPackageSpec keeps a package argument one pip requirement, never a shell fragment: commands are executed
// without a shell, and a spec that tried to smuggle options (a leading dash) or separators is refused outright.
func ValidPackageSpec(spec string) bool {
	s := strings.TrimSpace(spec)
	if s == "" || len(s) > 160 || strings.HasPrefix(s, "-") {
		return false
	}
	return packageSpecPattern.MatchString(s)
}

type pythonEnvInput struct {
	Action     string   `json:"action" jsonschema:"description=status, setup, install or run"`
	Language   string   `json:"language,omitempty" jsonschema:"description=For manage_code_env: python, javascript, go, java, ruby, php, r or powershell"`
	Packages   []string `json:"packages,omitempty" jsonschema:"description=For install: package names with optional version pins, e.g. openpyxl or requests==2.32.0"`
	Code       string   `json:"code,omitempty" jsonschema:"description=For run: the Python code to execute in the managed environment"`
	Args       []string `json:"args,omitempty" jsonschema:"description=For run: arguments passed to the script"`
	IndexURL   string   `json:"index_url,omitempty" jsonschema:"description=For install: package index to use (e.g. a company mirror); default is the public PyPI"`
	TimeoutSec int      `json:"timeout_sec,omitempty" jsonschema:"description=Time limit in seconds; install defaults to 600, run to 120"`
}

type pythonEnvOutput struct {
	Success  bool   `json:"success"`
	Message  string `json:"message"`
	Python   string `json:"python,omitempty"`
	Stdout   string `json:"stdout,omitempty"`
	Stderr   string `json:"stderr,omitempty"`
	ExitCode int    `json:"exit_code"`
}

func (e *pythonEnv) runCmd(ctx context.Context, timeout time.Duration, name string, args ...string) (string, string, int) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	processutil.HideWindow(cmd)
	cmd.Dir = e.dir
	cmd.Env = buildToolEnv(DynamicToolDef{})
	var stdout, stderr processutil.OutputBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = -1
			if stderr.String() == "" {
				return stdout.String(), err.Error(), code
			}
		}
	}
	return stdout.String(), stderr.String(), code
}

// setup creates the virtual environment if it is not there yet: from the machine's Python when it has one, else
// through uv (which can fetch a managed interpreter). With neither, it says so instead of pretending.
func (e *pythonEnv) setup(ctx context.Context) pythonEnvOutput {
	if e.ready() {
		return pythonEnvOutput{Success: true, Message: "managed Python environment is ready", Python: e.python()}
	}
	if err := os.MkdirAll(e.dir, 0o755); err != nil {
		return pythonEnvOutput{Success: false, Message: err.Error(), ExitCode: -1}
	}
	if base, ok := findBasePython(); ok {
		args := append(append([]string{}, base.args...), "-m", "venv", e.venv)
		if _, stderr, code := e.runCmd(ctx, 5*time.Minute, base.exe, args...); code != 0 {
			return pythonEnvOutput{Success: false, Message: "creating the virtual environment failed: " + strings.TrimSpace(stderr), ExitCode: code}
		}
	} else if uv, err := exec.LookPath("uv"); err == nil {
		// uv venv fetches a managed interpreter when the machine has none; that needs network access.
		if _, stderr, code := e.runCmd(ctx, 10*time.Minute, uv, "venv", "--python", "3.12", e.venv); code != 0 {
			return pythonEnvOutput{Success: false, Message: "uv could not create the environment: " + strings.TrimSpace(stderr), ExitCode: code}
		}
	} else {
		return pythonEnvOutput{Success: false, ExitCode: -1,
			Message: "no Python interpreter and no uv found on this machine, so the environment cannot be created automatically; install Python 3 or uv first, then retry"}
	}
	if !e.ready() {
		return pythonEnvOutput{Success: false, Message: "environment creation finished but its interpreter is missing at " + e.python(), ExitCode: -1}
	}
	// A fresh venv normally carries pip via ensurepip; make sure, but do not fail the setup over it.
	_, _, _ = e.runCmd(ctx, 2*time.Minute, e.python(), "-m", "ensurepip", "--upgrade")
	return pythonEnvOutput{Success: true, Message: "managed Python environment created", Python: e.python()}
}

func (e *pythonEnv) status(ctx context.Context) pythonEnvOutput {
	var parts []string
	if base, ok := findBasePython(); ok {
		parts = append(parts, "system python: "+base.exe)
	} else {
		parts = append(parts, "system python: not found")
	}
	if uv, err := exec.LookPath("uv"); err == nil {
		parts = append(parts, "uv: "+uv)
	}
	if e.ready() {
		stdout, _, _ := e.runCmd(ctx, 30*time.Second, e.python(), "--version")
		parts = append(parts, "managed environment: ready ("+strings.TrimSpace(stdout)+") at "+e.venv)
	} else {
		parts = append(parts, "managed environment: not created yet (action setup)")
	}
	return pythonEnvOutput{Success: true, Message: strings.Join(parts, "; "), Python: e.python()}
}

func (e *pythonEnv) install(ctx context.Context, in pythonEnvInput) pythonEnvOutput {
	if len(in.Packages) == 0 {
		return pythonEnvOutput{Success: false, Message: "no packages given", ExitCode: -1}
	}
	for _, p := range in.Packages {
		if !ValidPackageSpec(p) {
			return pythonEnvOutput{Success: false, Message: fmt.Sprintf("invalid package spec %q", p), ExitCode: -1}
		}
	}
	if out := e.setup(ctx); !out.Success {
		return out
	}
	timeout := time.Duration(in.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 600 * time.Second
	}
	args := []string{"-m", "pip", "install", "--disable-pip-version-check"}
	if idx := strings.TrimSpace(in.IndexURL); idx != "" {
		if !strings.HasPrefix(idx, "http://") && !strings.HasPrefix(idx, "https://") {
			return pythonEnvOutput{Success: false, Message: "index_url must be an http(s) URL", ExitCode: -1}
		}
		args = append(args, "--index-url", idx)
	}
	args = append(args, in.Packages...)
	stdout, stderr, code := e.runCmd(ctx, timeout, e.python(), args...)
	return pythonEnvOutput{Success: code == 0, Message: fmt.Sprintf("pip install exit %d", code), Python: e.python(), Stdout: stdout, Stderr: stderr, ExitCode: code}
}

func (e *pythonEnv) run(ctx context.Context, in pythonEnvInput) pythonEnvOutput {
	if strings.TrimSpace(in.Code) == "" {
		return pythonEnvOutput{Success: false, Message: "no code given", ExitCode: -1}
	}
	if out := e.setup(ctx); !out.Success {
		return out
	}
	runs := filepath.Join(e.dir, "runs")
	if err := os.MkdirAll(runs, 0o755); err != nil {
		return pythonEnvOutput{Success: false, Message: err.Error(), ExitCode: -1}
	}
	f, err := os.CreateTemp(runs, "run-*.py")
	if err != nil {
		return pythonEnvOutput{Success: false, Message: err.Error(), ExitCode: -1}
	}
	script := f.Name()
	defer os.Remove(script)
	if _, err := f.WriteString(in.Code); err != nil {
		_ = f.Close()
		return pythonEnvOutput{Success: false, Message: err.Error(), ExitCode: -1}
	}
	_ = f.Close()
	timeout := time.Duration(in.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	args := append([]string{script}, in.Args...)
	stdout, stderr, code := e.runCmd(ctx, timeout, e.python(), args...)
	return pythonEnvOutput{Success: code == 0, Message: fmt.Sprintf("python exit %d", code), Python: e.python(), Stdout: stdout, Stderr: stderr, ExitCode: code}
}

// RegisterPythonEnvTools adds manage_python_env and points created Python tools at the same environment.
func RegisterPythonEnvTools(r *Registry, baseDir string) error {
	env := newPythonEnv(baseDir)
	setManagedPythonEnv(env)
	t, err := utils.InferTool("manage_python_env",
		"Manage the agent's own managed Python environment (a virtual environment in the product data folder). "+
			"action=status reports what the machine has; setup creates the environment from the system Python, or via uv when there is none; "+
			"install pip-installs packages into it (packages, optional index_url for a company mirror); "+
			"run executes code in it (code, optional args). Tools created with create_tool run under this interpreter once it exists. "+
			"HIGH RISK — requires user approval.",
		func(ctx context.Context, in pythonEnvInput) (pythonEnvOutput, error) {
			switch strings.ToLower(strings.TrimSpace(in.Action)) {
			case "status":
				return env.status(ctx), nil
			case "setup":
				return env.setup(ctx), nil
			case "install":
				return env.install(ctx, in), nil
			case "run":
				return env.run(ctx, in), nil
			default:
				return pythonEnvOutput{Success: false, Message: "action must be status, setup, install or run", ExitCode: -1}, nil
			}
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}
