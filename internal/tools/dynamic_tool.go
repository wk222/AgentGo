package tools

import (
	"agentgo/internal/processutil"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"agentgo/internal/config"
	"agentgo/internal/sandbox"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/eino-contrib/jsonschema"
)

type dynamicInvokeOutput struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
	Error    string `json:"error,omitempty"`
}

// legacyArgumentsParam is the one parameter a generated tool offers when its definition declares none: the
// arguments as a JSON object in a string.
const legacyArgumentsParam = "arguments"

// pythonDynamicTool is a persisted generated tool as a first-class tool. The model calls it with the parameters
// its definition declares, and the script reads them as the dict args.
type pythonDynamicTool struct {
	def  DynamicToolDef
	dir  string
	info *schema.ToolInfo
}

// NewPythonDynamicTool materializes a persisted tool as a first-class einotool.BaseTool (C3: tool_search discoverable).
func NewPythonDynamicTool(def DynamicToolDef, sandboxDir string) (einotool.BaseTool, error) {
	name := strings.TrimSpace(def.Name)
	if name == "" {
		return nil, fmt.Errorf("empty dynamic tool name")
	}
	desc := strings.TrimSpace(def.Description)
	if ug := strings.TrimSpace(def.UsageGuide); ug != "" {
		desc = desc + "\n\nWhen to use: " + ug
	}
	return &pythonDynamicTool{def: def, dir: sandboxDir, info: &schema.ToolInfo{Name: name, Desc: desc, ParamsOneOf: dynamicToolParams(def.Parameters)}}, nil
}

// dynamicToolParams is the parameter schema the model is shown: the definition's own JSON schema when it declares
// properties, else the single string parameter the tool always had. Showing the model something other than what
// the definition declares made it call a tool with the parameters it had just declared and get an empty args.
func dynamicToolParams(declared string) *schema.ParamsOneOf {
	declared = strings.TrimSpace(declared)
	if declared != "" {
		var s jsonschema.Schema
		if err := json.Unmarshal([]byte(declared), &s); err == nil && s.Properties != nil && s.Properties.Len() > 0 {
			if s.Type == "" {
				s.Type = "object"
			}
			return schema.NewParamsOneOfByJSONSchema(&s)
		}
	}
	return schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
		legacyArgumentsParam: {Type: schema.String, Desc: "JSON object of tool arguments"},
	})
}

func (t *pythonDynamicTool) Info(context.Context) (*schema.ToolInfo, error) {
	cp := *t.info
	return &cp, nil
}

func (t *pythonDynamicTool) InvokableRun(ctx context.Context, argsJSON string, _ ...einotool.Option) (string, error) {
	out, err := runPythonToolBody(ctx, t.dir, t.def, scriptArgs(argsJSON))
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// scriptArgs is what the script gets as args: the call's arguments as they are, except that the old single
// "arguments" parameter (a JSON object, as a string or inline) is unwrapped, so a call made that way still works.
func scriptArgs(callJSON string) string {
	callJSON = strings.TrimSpace(callJSON)
	if callJSON == "" {
		return "{}"
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(callJSON), &fields) != nil || len(fields) != 1 {
		return callJSON
	}
	inner, ok := fields[legacyArgumentsParam]
	if !ok {
		return callJSON
	}
	var asString string
	if json.Unmarshal(inner, &asString) == nil {
		if asString = strings.TrimSpace(asString); asString == "" {
			return "{}"
		}
		return asString
	}
	return string(inner)
}

// pythonInterpreter locates the interpreter dynamic Python tools run under: the managed environment
// (manage_python_env) once it exists, so a created tool sees the packages installed for it, else the system one.
func pythonInterpreter() (string, error) {
	if p := managedPythonInterpreter(); p != "" {
		return p, nil
	}
	names := []string{"python3", "python"}
	if runtime.GOOS == "windows" {
		names = []string{"python", "python3"}
	}
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("python interpreter not found (looked for %v)", names)
}

// ValidatePythonSyntax parses code with the interpreter's ast module. The code
// is parsed, never executed: a tool that cannot even parse must not be
// reported as compiled, registered, or persisted.
func ValidatePythonSyntax(ctx context.Context, code string) error {
	if strings.TrimSpace(code) == "" {
		return nil // empty body materializes as the built-in stub
	}
	py, err := pythonInterpreter()
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// Isolated startup must not execute workspace/PYTHONPATH site hooks or
	// inherit undeclared credentials, even when the runtime uses Docker.
	cmd := exec.CommandContext(cctx, py, "-I", "-S", "-c", `import sys
try:
    compile(sys.stdin.read(), "<dynamic-tool>", "exec")
except SyntaxError as e:
    print(f"line {e.lineno}: {e.msg}", file=sys.stderr)
    sys.exit(1)
`)
	processutil.HideWindow(cmd)
	cmd.Env = buildToolEnv(DynamicToolDef{})
	cmd.Stdin = strings.NewReader(code)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("python syntax invalid: %s", msg)
	}
	return nil
}

// ValidateDynamicToolDef checks everything that can be known before a tool is
// persisted or registered: parameter JSON parses, the Python body parses, and
// the tool constructs with a valid name. Callers must run this BEFORE saving
// so "stored" and "runnable" never diverge.
func ValidateDynamicToolDef(ctx context.Context, def DynamicToolDef) error {
	if err := ParseParametersJSON(def.Parameters); err != nil {
		return fmt.Errorf("parameters: %w", err)
	}
	for _, n := range def.EnvVars {
		if !envNamePattern.MatchString(n) {
			return fmt.Errorf("invalid environment variable name %q", n)
		}
	}
	if err := ValidatePythonSyntax(ctx, def.Code); err != nil {
		return err
	}
	t, err := NewPythonDynamicTool(def, "")
	if err != nil {
		return err
	}
	info, err := t.Info(ctx)
	if err != nil || info == nil {
		return fmt.Errorf("tool info: %w", err)
	}
	if !ValidToolName(info.Name) {
		return fmt.Errorf("invalid tool name %q: use only letters, digits, '_', '.', '-' (max 64 chars)", info.Name)
	}
	return nil
}

// toolEnvBaseAllow lists host variables a generated tool always receives:
// interpreter/runtime plumbing, never credentials. Anything else — above all
// secret-looking names — is withheld unless the tool declares it in EnvVars
// at creation time (create_tool is approval-gated, so the declaration is a
// deliberate, reviewable act).
var toolEnvBaseAllow = map[string]bool{
	"PATH": true, "PATHEXT": true, "SYSTEMROOT": true, "WINDIR": true,
	"COMSPEC": true, "TEMP": true, "TMP": true, "TMPDIR": true,
	"HOME": true, "USERPROFILE": true, "HOMEDRIVE": true, "HOMEPATH": true,
	"APPDATA": true, "LOCALAPPDATA": true, "LANG": true, "LANGUAGE": true,
	"LC_ALL": true, "TZ": true, "NUMBER_OF_PROCESSORS": true,
	"PROCESSOR_ARCHITECTURE": true, "OS": true, "USERNAME": true,
	"PYTHONPATH": true, "PYTHONIOENCODING": true, "PYTHONUTF8": true,
}

var envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ParseEnvVars parses the comma-separated env declaration from create_tool.
func ParseEnvVars(raw string) ([]string, error) {
	var out []string
	for _, n := range strings.Split(raw, ",") {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if !envNamePattern.MatchString(n) {
			return nil, fmt.Errorf("invalid environment variable name %q", n)
		}
		out = append(out, n)
	}
	return out, nil
}

// buildToolEnv builds the environment for a tool process: base allowlist plus
// explicitly declared variables, plus caller-supplied extras. Host secrets
// (API keys, tokens, private session tokens, ...) do not leak into
// generated code by default.
func buildToolEnv(def DynamicToolDef, extra ...string) []string {
	env := make([]string, 0, 32)
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if toolEnvBaseAllow[strings.ToUpper(k)] {
			env = append(env, kv)
		}
	}
	for _, name := range def.EnvVars {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	return append(env, extra...)
}

// declaredEnvOnly returns just the declared variables (for containers, which
// provide their own base environment).
func declaredEnvOnly(def DynamicToolDef, extra ...string) []string {
	env := make([]string, 0, len(def.EnvVars)+len(extra))
	for _, name := range def.EnvVars {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	return append(env, extra...)
}

func runPythonToolBody(ctx context.Context, sandboxDir string, def DynamicToolDef, argsJSON string) (dynamicInvokeOutput, error) {
	// Per-invocation directory: args and wrapper files used to be named
	// <tool>_args.json / <tool>_wrapper.py directly in the sandbox, so two
	// concurrent calls to the same tool overwrote each other's arguments.
	// The sandbox folder is only ever named at startup; a fresh data directory
	// has none yet, which used to fail every first run of a generated tool.
	if sandboxDir != "" {
		if err := os.MkdirAll(sandboxDir, 0o755); err != nil {
			return dynamicInvokeOutput{Error: err.Error()}, nil
		}
	}
	runDir, err := os.MkdirTemp(sandboxDir, def.Name+"-run-")
	if err != nil {
		return dynamicInvokeOutput{Error: err.Error()}, nil
	}
	defer os.RemoveAll(runDir)
	scriptPath, err := materializePythonScript(runDir, def)
	if err != nil {
		return dynamicInvokeOutput{Error: err.Error()}, nil
	}
	argsPath := filepath.Join(runDir, "args.json")
	if err := os.WriteFile(argsPath, []byte(argsJSON), 0o600); err != nil {
		return dynamicInvokeOutput{Error: err.Error()}, nil
	}

	cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	// Real isolation when the operator opted in and Docker is reachable: the
	// tool runs in a container with only its declared env vars. This is the
	// same path execute_dynamic_tool uses; generated tools share it so the
	// sandbox setting cannot be bypassed by picking the newer entry point.
	if config.SandboxDocker.On() && sandbox.IsDockerAvailable(cctx) {
		image := config.SandboxImagePython.Get()
		if image == "" {
			image = "python:3.10-slim"
		}
		runRel := filepath.Base(runDir)
		wrapper := fmt.Sprintf(`import json, os
args_path = os.environ.get("AGENTGO_ARGS_FILE")
with open(args_path, "r", encoding="utf-8") as f:
    args = json.load(f)
globals_dict = {"args": args, "__name__": "__main__"}
exec(open("/sandbox/%s/%s.py", encoding="utf-8").read(), globals_dict)
`, runRel, def.Name)
		wrapperPath := filepath.Join(runDir, "wrapper.py")
		_ = os.WriteFile(wrapperPath, []byte(wrapper), 0o600)
		stdout, stderr, exitCode, runErr := sandbox.RunInContainer(cctx, image, sandboxDir, "/sandbox",
			[]string{"python", "/sandbox/" + runRel + "/wrapper.py"},
			declaredEnvOnly(def, "AGENTGO_ARGS_FILE=/sandbox/"+runRel+"/args.json"),
		)
		out := dynamicInvokeOutput{Stdout: stdout, Stderr: stderr, ExitCode: exitCode}
		if runErr != nil {
			out.Error = runErr.Error()
		}
		return out, nil
	} else if config.SandboxDocker.On() {
		log.Printf("[sandbox] Docker sandbox requested but daemon unreachable; running %s locally with filtered env", def.Name)
	}

	py, err := pythonInterpreter()
	if err != nil {
		return dynamicInvokeOutput{Error: err.Error()}, nil
	}
	wrapper := fmt.Sprintf(`import json, os
args_path = os.environ.get("AGENTGO_ARGS_FILE")
with open(args_path, "r", encoding="utf-8") as f:
    args = json.load(f)
globals_dict = {"args": args, "__name__": "__main__"}
exec(open(%q, encoding="utf-8").read(), globals_dict)
`, scriptPath)
	wrapperPath := filepath.Join(runDir, "wrapper.py")
	_ = os.WriteFile(wrapperPath, []byte(wrapper), 0o600)

	cmd := exec.CommandContext(cctx, py, wrapperPath)
	processutil.HideWindow(cmd)
	cmd.Dir = sandboxDir // keep cwd stable: existing tools may open paths relative to the sandbox
	cmd.Env = buildToolEnv(def, "AGENTGO_ARGS_FILE="+argsPath)
	var stdout, stderr processutil.OutputBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	out := dynamicInvokeOutput{Stdout: stdout.String(), Stderr: stderr.String()}
	if runErr != nil {
		if ee, ok := runErr.(*exec.ExitError); ok {
			out.ExitCode = ee.ExitCode()
		} else {
			out.Error = runErr.Error()
		}
	}
	return out, nil
}

// ToolInfoFromDef builds schema.ToolInfo for capability / UI listing.
func ToolInfoFromDef(def DynamicToolDef) (*schema.ToolInfo, error) {
	t, err := NewPythonDynamicTool(def, "")
	if err != nil {
		return nil, err
	}
	return t.Info(context.Background())
}

// ParseParametersJSON validates parameters JSON when present.
func ParseParametersJSON(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var v any
	return json.Unmarshal([]byte(raw), &v)
}
