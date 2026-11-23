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
	"time"

	"agentgo/internal/processutil"

	"github.com/cloudwego/eino/components/tool/utils"
)

// manage_code_env covers the languages other than Python. Python gets a fully managed environment
// (manage_python_env) because uv/venv make provisioning reliable; other languages cannot be provisioned
// portably from inside the program, so this tool does the honest version of the same loop: report which
// runtimes the machine actually has, run code with them in a managed work directory, and install packages
// where the language has a standard project-local manager (npm for JavaScript, go get for Go). When a
// runtime is missing it says so, and the fallback is execute_bash with the user's approval.

type codeEnv struct {
	dir string // <dataDir>/code-env
	py  *pythonEnv
}

func newCodeEnv(baseDir string) *codeEnv {
	return &codeEnv{dir: filepath.Join(baseDir, "code-env"), py: newPythonEnv(baseDir)}
}

type langRuntime struct {
	name        string
	exes        []string
	versionArgs []string
	ext         string
}

var scriptRuntimes = []langRuntime{
	{name: "javascript", exes: []string{"node"}, versionArgs: []string{"--version"}, ext: "mjs"},
	{name: "ruby", exes: []string{"ruby"}, versionArgs: []string{"--version"}, ext: "rb"},
	{name: "php", exes: []string{"php"}, versionArgs: []string{"-v"}, ext: "php"},
	{name: "r", exes: []string{"Rscript"}, versionArgs: []string{"--version"}, ext: "R"},
	{name: "powershell", exes: []string{"pwsh", "powershell"}, versionArgs: []string{"--version"}, ext: "ps1"},
}

func normalizeLang(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "js", "node", "nodejs", "javascript":
		return "javascript"
	case "golang", "go":
		return "go"
	case "py", "python", "python3":
		return "python"
	case "ps", "pwsh", "powershell":
		return "powershell"
	case "r":
		return "r"
	default:
		return strings.ToLower(strings.TrimSpace(s))
	}
}

func findExe(names ...string) (string, bool) {
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p, true
		}
	}
	return "", false
}

// execFile runs a program without a shell. Windows batch shims (npm.cmd) cannot be started directly, so
// they go through cmd.
func execFile(ctx context.Context, dir string, timeout time.Duration, exe string, args ...string) (string, string, int) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if runtime.GOOS == "windows" && (strings.HasSuffix(strings.ToLower(exe), ".cmd") || strings.HasSuffix(strings.ToLower(exe), ".bat")) {
		args = append([]string{"/c", exe}, args...)
		exe = "cmd"
	}
	cmd := exec.CommandContext(cctx, exe, args...)
	processutil.HideWindow(cmd)
	cmd.Dir = dir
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

func (e *codeEnv) versionOf(ctx context.Context, exe string, args []string) string {
	stdout, stderr, code := execFile(ctx, e.dir, 15*time.Second, exe, args...)
	if code != 0 {
		return ""
	}
	out := strings.TrimSpace(stdout)
	if out == "" {
		out = strings.TrimSpace(stderr) // java -version writes to stderr
	}
	if i := strings.Index(out, "\n"); i >= 0 {
		out = out[:i]
	}
	return strings.TrimSpace(out)
}

func (e *codeEnv) status(ctx context.Context) pythonEnvOutput {
	_ = os.MkdirAll(e.dir, 0o755)
	var parts []string
	if e.py.ready() {
		parts = append(parts, "python: managed environment at "+e.py.venv)
	} else if base, ok := findBasePython(); ok {
		parts = append(parts, "python: "+base.exe+" (managed environment not created yet)")
	} else {
		parts = append(parts, "python: not found")
	}
	for _, rt := range scriptRuntimes {
		if exe, ok := findExe(rt.exes...); ok {
			v := e.versionOf(ctx, exe, rt.versionArgs)
			parts = append(parts, fmt.Sprintf("%s: %s %s", rt.name, exe, v))
		} else {
			parts = append(parts, rt.name+": not found")
		}
	}
	for _, extra := range []struct {
		name string
		exes []string
		args []string
	}{
		{"go", []string{"go"}, []string{"version"}},
		{"java", []string{"java"}, []string{"-version"}},
		{"dotnet", []string{"dotnet"}, []string{"--version"}},
	} {
		if exe, ok := findExe(extra.exes...); ok {
			parts = append(parts, fmt.Sprintf("%s: %s %s", extra.name, exe, e.versionOf(ctx, exe, extra.args)))
		} else {
			parts = append(parts, extra.name+": not found")
		}
	}
	return pythonEnvOutput{Success: true, Message: strings.Join(parts, "; ")}
}

var unsafeArgChars = regexp.MustCompile("[;|&$`\"'()<>\\\\{}\n\r]")

// validPkgSpec keeps a package argument one requirement for npm / go get, never an option or a shell fragment.
func validPkgSpec(spec string) bool {
	s := strings.TrimSpace(spec)
	if s == "" || len(s) > 200 || strings.HasPrefix(s, "-") || strings.ContainsAny(s, " \t") {
		return false
	}
	return !unsafeArgChars.MatchString(s)
}

func timeoutOr(sec int, def time.Duration) time.Duration {
	if sec <= 0 {
		return def
	}
	if sec > 1800 {
		sec = 1800
	}
	return time.Duration(sec) * time.Second
}

func (e *codeEnv) runScript(ctx context.Context, rt langRuntime, in pythonEnvInput) pythonEnvOutput {
	exe, ok := findExe(rt.exes...)
	if !ok {
		return pythonEnvOutput{Success: false, ExitCode: -1, Message: fmt.Sprintf("%s runtime not found on this machine; it cannot be installed automatically — install it first or use execute_bash with approval", rt.name)}
	}
	runs := filepath.Join(e.dir, "runs")
	if err := os.MkdirAll(runs, 0o755); err != nil {
		return pythonEnvOutput{Success: false, Message: err.Error(), ExitCode: -1}
	}
	f, err := os.CreateTemp(runs, "run-*."+rt.ext)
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
	args := []string{script}
	if rt.name == "powershell" {
		args = []string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script}
	}
	args = append(args, in.Args...)
	stdout, stderr, code := execFile(ctx, e.dir, timeoutOr(in.TimeoutSec, 120*time.Second), exe, args...)
	return pythonEnvOutput{Success: code == 0, Message: fmt.Sprintf("%s exit %d", rt.name, code), Stdout: stdout, Stderr: stderr, ExitCode: code}
}

func (e *codeEnv) goDir(ctx context.Context) (string, pythonEnvOutput, bool) {
	exe, ok := findExe("go")
	if !ok {
		return "", pythonEnvOutput{Success: false, ExitCode: -1, Message: "go toolchain not found on this machine; it cannot be installed automatically — install Go first or use execute_bash with approval"}, false
	}
	dir := filepath.Join(e.dir, "go")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", pythonEnvOutput{Success: false, Message: err.Error(), ExitCode: -1}, false
	}
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); os.IsNotExist(err) {
		if _, stderr, code := execFile(ctx, dir, time.Minute, exe, "mod", "init", "agentgo-code-env"); code != 0 {
			return "", pythonEnvOutput{Success: false, Message: "go mod init failed: " + strings.TrimSpace(stderr), ExitCode: code}, false
		}
	}
	return dir, pythonEnvOutput{}, true
}

func (e *codeEnv) runGo(ctx context.Context, in pythonEnvInput) pythonEnvOutput {
	exe, _ := findExe("go")
	dir, out, ok := e.goDir(ctx)
	if !ok {
		return out
	}
	runDir := filepath.Join(dir, "run_tmp")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return pythonEnvOutput{Success: false, Message: err.Error(), ExitCode: -1}
	}
	main := filepath.Join(runDir, "main.go")
	if err := os.WriteFile(main, []byte(in.Code), 0o600); err != nil {
		return pythonEnvOutput{Success: false, Message: err.Error(), ExitCode: -1}
	}
	defer os.RemoveAll(runDir)
	stdout, stderr, code := execFile(ctx, dir, timeoutOr(in.TimeoutSec, 180*time.Second), exe, append([]string{"run", "./run_tmp"}, in.Args...)...)
	return pythonEnvOutput{Success: code == 0, Message: fmt.Sprintf("go exit %d", code), Stdout: stdout, Stderr: stderr, ExitCode: code}
}

var javaClassName = regexp.MustCompile(`(?:class|record|enum|interface)\s+([A-Za-z_][A-Za-z0-9_]*)`)

func (e *codeEnv) runJava(ctx context.Context, in pythonEnvInput) pythonEnvOutput {
	javac, ok := findExe("javac")
	if !ok {
		return pythonEnvOutput{Success: false, ExitCode: -1, Message: "JDK (javac) not found on this machine; it cannot be installed automatically — install a JDK first"}
	}
	m := javaClassName.FindStringSubmatch(in.Code)
	if m == nil {
		return pythonEnvOutput{Success: false, ExitCode: -1, Message: "no class found in the code; write a complete Java class with a main method"}
	}
	name := m[1]
	src := filepath.Join(e.dir, "java", "src")
	outDir := filepath.Join(e.dir, "java", "out")
	if err := os.MkdirAll(src, 0o755); err != nil {
		return pythonEnvOutput{Success: false, Message: err.Error(), ExitCode: -1}
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return pythonEnvOutput{Success: false, Message: err.Error(), ExitCode: -1}
	}
	file := filepath.Join(src, name+".java")
	if err := os.WriteFile(file, []byte(in.Code), 0o600); err != nil {
		return pythonEnvOutput{Success: false, Message: err.Error(), ExitCode: -1}
	}
	defer os.Remove(file)
	if _, stderr, code := execFile(ctx, e.dir, timeoutOr(in.TimeoutSec, 180*time.Second), javac, "-d", outDir, file); code != 0 {
		return pythonEnvOutput{Success: false, Message: "javac failed", Stderr: stderr, ExitCode: code}
	}
	java, _ := findExe("java")
	stdout, stderr, code := execFile(ctx, e.dir, timeoutOr(in.TimeoutSec, 180*time.Second), java, append([]string{"-cp", outDir, name}, in.Args...)...)
	return pythonEnvOutput{Success: code == 0, Message: fmt.Sprintf("java exit %d", code), Stdout: stdout, Stderr: stderr, ExitCode: code}
}

func (e *codeEnv) install(ctx context.Context, lang string, in pythonEnvInput) pythonEnvOutput {
	if len(in.Packages) == 0 {
		return pythonEnvOutput{Success: false, Message: "no packages given", ExitCode: -1}
	}
	for _, p := range in.Packages {
		if !validPkgSpec(p) {
			return pythonEnvOutput{Success: false, Message: fmt.Sprintf("invalid package spec %q", p), ExitCode: -1}
		}
	}
	switch lang {
	case "python":
		return e.py.install(ctx, in)
	case "javascript":
		npm, ok := findExe("npm")
		if !ok {
			return pythonEnvOutput{Success: false, ExitCode: -1, Message: "npm not found; install Node.js first"}
		}
		dir := filepath.Join(e.dir, "node")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return pythonEnvOutput{Success: false, Message: err.Error(), ExitCode: -1}
		}
		if _, err := os.Stat(filepath.Join(dir, "package.json")); os.IsNotExist(err) {
			_ = os.WriteFile(filepath.Join(dir, "package.json"), []byte("{\"name\":\"agentgo-code-env\",\"private\":true}\n"), 0o644)
		}
		args := append([]string{"install", "--no-fund", "--no-audit"}, in.Packages...)
		stdout, stderr, code := execFile(ctx, dir, timeoutOr(in.TimeoutSec, 600*time.Second), npm, args...)
		return pythonEnvOutput{Success: code == 0, Message: fmt.Sprintf("npm install exit %d", code), Stdout: stdout, Stderr: stderr, ExitCode: code}
	case "go":
		exe, _ := findExe("go")
		dir, out, ok := e.goDir(ctx)
		if !ok {
			return out
		}
		args := append([]string{"get"}, in.Packages...)
		stdout, stderr, code := execFile(ctx, dir, timeoutOr(in.TimeoutSec, 600*time.Second), exe, args...)
		return pythonEnvOutput{Success: code == 0, Message: fmt.Sprintf("go get exit %d", code), Stdout: stdout, Stderr: stderr, ExitCode: code}
	default:
		return pythonEnvOutput{Success: false, ExitCode: -1,
			Message: fmt.Sprintf("automatic package install is not available for %s; use its own package manager via execute_bash with approval", lang)}
	}
}

// RegisterCodeEnvTools adds manage_code_env: run/install for the languages beyond Python.
func RegisterCodeEnvTools(r *Registry, baseDir string) error {
	env := newCodeEnv(baseDir)
	t, err := utils.InferTool("manage_code_env",
		"Run code and install packages in languages other than Python. "+
			"action=status lists the runtimes found on this machine (node, go, java, ruby, php, R, PowerShell, dotnet); "+
			"run executes code (language, code, optional args) — JavaScript runs as an ES module, Go runs in a managed module, Java compiles a complete class; "+
			"install adds packages where a project-local manager exists: npm for javascript, go get for go, pip via the managed environment for python (optional index_url). "+
			"Other languages' runtimes are used when installed and reported missing when they are not; they are never downloaded automatically. "+
			"HIGH RISK — requires user approval.",
		func(ctx context.Context, in pythonEnvInput) (pythonEnvOutput, error) {
			lang := normalizeLang(in.Language)
			switch strings.ToLower(strings.TrimSpace(in.Action)) {
			case "status":
				return env.status(ctx), nil
			case "install":
				return env.install(ctx, lang, in), nil
			case "run":
				if strings.TrimSpace(in.Code) == "" {
					return pythonEnvOutput{Success: false, Message: "no code given", ExitCode: -1}, nil
				}
				switch lang {
				case "python":
					return env.py.run(ctx, in), nil
				case "go":
					return env.runGo(ctx, in), nil
				case "java":
					return env.runJava(ctx, in), nil
				default:
					for _, rt := range scriptRuntimes {
						if rt.name == lang {
							return env.runScript(ctx, rt, in), nil
						}
					}
					return pythonEnvOutput{Success: false, ExitCode: -1,
						Message: fmt.Sprintf("unsupported language %q; supported: python, javascript, go, java, ruby, php, r, powershell", in.Language)}, nil
				}
			default:
				return pythonEnvOutput{Success: false, Message: "action must be status, install or run", ExitCode: -1}, nil
			}
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}
