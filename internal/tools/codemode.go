package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/components/tool/utils"

	"agentgo/internal/shellcmd"
)

// Code Mode: instead of one model round trip per tool call, the model writes one Python script that calls as many
// tools as it needs (tools.read_workspace_file(path="a.txt"), tools.search_workspace(query="x"), loops, filters,
// joins) and prints only what matters. The intermediate results stay inside the script and never enter the
// conversation, so a ten-step job costs one turn and a short answer instead of ten turns and ten full results.
//
// Safety: execute_code is host execution, like manage_python_env: it always asks the person first, who sees the
// whole script. Calls the script makes to other tools go through the same governance pipeline (mode allowlist,
// policy, validators, audit) but cannot stop to ask: a tool that would need an approval fails with
// ErrNeedsApproval and the model calls it directly. execute_code cannot call itself.

// CodeModeTool is the name of the tool.
const CodeModeTool = "execute_code"

const (
	codeModeDefaultSec = 120
	codeModeMaxSec     = 600
	codeModeMaxCalls   = 200
	codeModeOutCap     = 64 << 10
)

// CodeModeToolInfo describes one tool the script may call.
type CodeModeToolInfo struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Params      json.RawMessage `json:"params,omitempty"`
}

// CodeModeHost runs the script's tool calls under the session's rules. The agent package provides it.
type CodeModeHost interface {
	Call(ctx context.Context, name, argsJSON string) (string, error)
	Catalog(ctx context.Context) []CodeModeToolInfo
}

type codeModeInput struct {
	Code           string `json:"code" jsonschema:"required,description=A Python 3 script. Call tools as tools.<name>(**arguments), e.g. tools.read_workspace_file(path='a.txt'); results are parsed JSON (dict/list) when the tool returns JSON, else a string. A failing call raises ToolError. Use tools.list() to see the available tools and tools.describe(name) for one tool's parameters. print() what you want returned: only the printed text comes back."`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"description=Time limit in seconds (default 120 max 600)"`
}

type codeModeCall struct {
	Tool   string `json:"tool"`
	OK     bool   `json:"ok"`
	Millis int64  `json:"ms"`
	Error  string `json:"error,omitempty"`
}

type codeModeOutput struct {
	Output    string         `json:"output"`
	Error     string         `json:"error,omitempty"`
	ExitCode  int            `json:"exit_code"`
	ToolCalls []codeModeCall `json:"tool_calls,omitempty"`
	Message   string         `json:"message,omitempty"`
}

const codeModePrelude = `import sys as _sys, json as _json

class ToolError(Exception):
    """A tool call failed (refused by policy, needs approval, or the tool reported an error)."""

_seq = 0

def _rpc(op, **kw):
    global _seq
    _seq += 1
    _sys.stdout.flush()
    _sys.__stdout__.write("\x00RPC" + _json.dumps(dict(id=_seq, op=op, **kw)) + "\n")
    _sys.__stdout__.flush()
    line = _sys.__stdin__.readline()
    if not line:
        raise ToolError("the host closed the connection")
    r = _json.loads(line)
    if not r.get("ok"):
        raise ToolError(r.get("error") or "tool call failed")
    return r.get("result")

class _Tools:
    def call(self, name, args=None, **kw):
        a = dict(args or {})
        a.update(kw)
        res = _rpc("call", name=name, args=a)
        if isinstance(res, str) and res[:1] in ("{", "["):
            try:
                return _json.loads(res)
            except ValueError:
                pass
        return res
    def list(self):
        return _rpc("list")
    def describe(self, name):
        return _rpc("describe", name=name)
    def __getattr__(self, name):
        if name.startswith("_"):
            raise AttributeError(name)
        return lambda *a, **kw: self.call(name, *a, **kw)

tools = _Tools()
`

const codeModeMain = `import sys, os, linecache
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from _codemode import tools, ToolError
with open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "user_code.py"), encoding="utf-8") as f:
    src = f.read()
linecache.cache["user_code.py"] = (len(src), None, src.splitlines(True), "user_code.py")
exec(compile(src, "user_code.py", "exec"), {"__name__": "__main__", "tools": tools, "ToolError": ToolError})
`

type codeModeRPC struct {
	ID   int             `json:"id"`
	Op   string          `json:"op"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

type codeModeReply struct {
	ID     int    `json:"id"`
	OK     bool   `json:"ok"`
	Result any    `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

// runCodeMode runs the script and serves its tool calls through host.
func runCodeMode(ctx context.Context, root string, in codeModeInput, host CodeModeHost) (codeModeOutput, error) {
	if strings.TrimSpace(in.Code) == "" {
		return codeModeOutput{ExitCode: -1, Error: "no code given"}, nil
	}
	py, err := pythonInterpreter()
	if err != nil {
		return codeModeOutput{ExitCode: -1, Error: err.Error() + "; set up Python with manage_python_env (action=setup) first"}, nil
	}
	dir, err := os.MkdirTemp("", "agentgo-codemode-")
	if err != nil {
		return codeModeOutput{}, err
	}
	defer os.RemoveAll(dir)
	for name, body := range map[string]string{"_codemode.py": codeModePrelude, "main.py": codeModeMain, "user_code.py": in.Code} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			return codeModeOutput{}, err
		}
	}

	sec := in.TimeoutSeconds
	if sec <= 0 {
		sec = codeModeDefaultSec
	}
	sec = min(sec, codeModeMaxSec)
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(sec)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, py, "-X", "utf8", "-u", filepath.Join(dir, "main.py"))
	cmd.Dir = root
	cmd.Env = buildToolEnv(DynamicToolDef{}, "PYTHONIOENCODING=utf-8", "PYTHONDONTWRITEBYTECODE=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return codeModeOutput{}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return codeModeOutput{}, err
	}
	stderr := shellcmd.NewCapture(32 << 10)
	cmd.Stderr = stderr
	tree, err := shellcmd.StartTree(cmd)
	if err != nil {
		return codeModeOutput{}, err
	}
	finished := make(chan struct{})
	go func() {
		select {
		case <-runCtx.Done():
			tree.Kill()
		case <-finished:
		}
	}()

	text := shellcmd.NewCapture(codeModeOutCap)
	var (
		callsMu sync.Mutex
		calls   []codeModeCall
	)
	record := func(c codeModeCall) {
		callsMu.Lock()
		if len(calls) < 100 {
			calls = append(calls, c)
		}
		callsMu.Unlock()
	}
	n := 0
	reply := func(r codeModeReply) {
		b, _ := json.Marshal(r)
		_, _ = stdin.Write(append(b, '\n'))
	}
	serve := func(req codeModeRPC) {
		switch req.Op {
		case "list":
			infos := host.Catalog(runCtx)
			short := make([]map[string]string, 0, len(infos))
			for _, t := range infos {
				if t.Name != CodeModeTool {
					short = append(short, map[string]string{"name": t.Name, "description": firstSentence(t.Description, 160)})
				}
			}
			reply(codeModeReply{ID: req.ID, OK: true, Result: short})
		case "describe":
			for _, t := range host.Catalog(runCtx) {
				if t.Name == req.Name {
					reply(codeModeReply{ID: req.ID, OK: true, Result: map[string]any{"name": t.Name, "description": t.Description, "params": t.Params}})
					return
				}
			}
			reply(codeModeReply{ID: req.ID, Error: fmt.Sprintf("no tool %q available here", req.Name)})
		case "call":
			name := strings.TrimSpace(req.Name)
			start := time.Now()
			fail := func(msg string) {
				record(codeModeCall{Tool: name, Millis: time.Since(start).Milliseconds(), Error: msg})
				reply(codeModeReply{ID: req.ID, Error: msg})
			}
			if name == CodeModeTool {
				fail("execute_code cannot call itself")
				return
			}
			if n++; n > codeModeMaxCalls {
				fail(fmt.Sprintf("more than %d tool calls in one script", codeModeMaxCalls))
				return
			}
			args := strings.TrimSpace(string(req.Args))
			if args == "" || args == "null" {
				args = "{}"
			}
			out, err := host.Call(runCtx, name, args)
			if err != nil {
				fail(err.Error())
				return
			}
			record(codeModeCall{Tool: name, OK: true, Millis: time.Since(start).Milliseconds()})
			reply(codeModeReply{ID: req.ID, OK: true, Result: out})
		default:
			reply(codeModeReply{ID: req.ID, Error: "unknown operation " + req.Op})
		}
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		br := bufio.NewReaderSize(stdout, 64<<10)
		for {
			line, rerr := br.ReadString('\n')
			if line != "" {
				if i := strings.Index(line, "\x00RPC"); i >= 0 {
					_, _ = text.Write([]byte(line[:i]))
					var req codeModeRPC
					if json.Unmarshal([]byte(strings.TrimSpace(line[i+4:])), &req) == nil {
						serve(req)
					}
				} else {
					_, _ = text.Write([]byte(line))
				}
			}
			if rerr != nil {
				if rerr != io.EOF {
					_, _ = text.Write([]byte("\n[output read error: " + rerr.Error() + "]"))
				}
				return
			}
		}
	}()

	<-done // the script closed its output: everything it printed has been read
	waitErr := tree.Wait()
	close(finished)
	_ = stdin.Close()

	out := codeModeOutput{Output: strings.TrimRight(strings.ReplaceAll(stripANSIString(text.String()), "\r\n", "\n"), "\r\n"), ToolCalls: calls}
	switch {
	case ctx.Err() != nil:
		return codeModeOutput{}, ctx.Err()
	case runCtx.Err() != nil:
		out.ExitCode = shellTimeoutStatus
		out.Error = fmt.Sprintf("the script ran longer than %d seconds and was stopped; do less per script or raise timeout_seconds", sec)
	case waitErr != nil:
		out.ExitCode = 1
		if ee, ok := waitErr.(*exec.ExitError); ok {
			out.ExitCode = ee.ExitCode()
		}
		out.Error = strings.TrimSpace(stripANSIString(stderr.String()))
		if out.Error == "" {
			out.Error = waitErr.Error()
		}
	}
	if d := text.Dropped(); d > 0 {
		out.Message = fmt.Sprintf("Output was longer than %d KB; the middle was cut. Print less.", codeModeOutCap>>10)
	}
	return out, nil
}

func firstSentence(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if i := strings.Index(s, ". "); i > 0 && i < max {
		return s[:i+1]
	}
	r := []rune(s)
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

// RegisterCodeModeTool adds execute_code. root gives the folder the script starts in.
func RegisterCodeModeTool(r *Registry, host CodeModeHost, root func() string) error {
	if r == nil || host == nil {
		return nil
	}
	t, err := utils.InferTool(CodeModeTool,
		"Run one Python script that calls several tools and loops over their results, returning only what it prints. "+
			"Use it for jobs that would otherwise take many tool calls in a row (read many files, search then open each hit, "+
			"collect and summarise): the intermediate results stay in the script and do not fill the conversation. "+
			"Inside the script call tools as tools.<name>(**arguments); tools.list() shows what is available. "+
			"Tools that need the user's approval cannot be called from the script — call those directly. Calls run one after another. "+
			"HIGH RISK — requires user approval (the script is shown).",
		func(ctx context.Context, in codeModeInput) (codeModeOutput, error) {
			return runCodeMode(ctx, root(), in, host)
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}
