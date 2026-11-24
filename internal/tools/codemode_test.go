package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeCodeHost struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeCodeHost) Call(_ context.Context, name, args string) (string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, name+" "+args)
	f.mu.Unlock()
	switch name {
	case "add":
		var a struct{ A, B int }
		_ = json.Unmarshal([]byte(strings.ToLower(args)), &a)
		return `{"sum":` + itoa(a.A+a.B) + `}`, nil
	case "plain":
		return "just text", nil
	case "needs_approval":
		return "", errors.New("this tool needs the user's approval")
	}
	return "", errors.New("unknown tool " + name)
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func (f *fakeCodeHost) Catalog(context.Context) []CodeModeToolInfo {
	return []CodeModeToolInfo{
		{Name: "add", Description: "Add two numbers. Second sentence.", Params: json.RawMessage(`{"type":"object"}`)},
		{Name: CodeModeTool, Description: "itself"},
	}
}

func needPython(t *testing.T) {
	t.Helper()
	if _, err := pythonInterpreter(); err != nil {
		t.Skip("no python on this machine")
	}
}

func TestCodeModeBatchesToolCalls(t *testing.T) {
	needPython(t)
	h := &fakeCodeHost{}
	out, err := runCodeMode(context.Background(), t.TempDir(), codeModeInput{Code: `
total = 0
for i in range(5):
    total += tools.add(a=i, b=10)["sum"]
print("total", total)
print(tools.plain())
names = [t["name"] for t in tools.list()]
print("tools", names)
print(tools.describe("add")["params"])
`}, h)
	if err != nil {
		t.Fatal(err)
	}
	if out.ExitCode != 0 || out.Error != "" {
		t.Fatalf("script failed: %+v", out)
	}
	want := "total 60\njust text\ntools ['add']\n{'type': 'object'}"
	if out.Output != want {
		t.Fatalf("output = %q, want %q", out.Output, want)
	}
	if len(h.calls) != 6 {
		t.Fatalf("host saw %d calls: %v", len(h.calls), h.calls)
	}
	if len(out.ToolCalls) != 6 || !out.ToolCalls[0].OK {
		t.Fatalf("tool call summary = %+v", out.ToolCalls)
	}
}

func TestCodeModeRefusalsReachTheScript(t *testing.T) {
	needPython(t)
	out, err := runCodeMode(context.Background(), t.TempDir(), codeModeInput{Code: `
for name in ("needs_approval", "execute_code"):
    try:
        tools.call(name)
    except ToolError as e:
        print(name, "->", e)
`}, &fakeCodeHost{})
	if err != nil || out.ExitCode != 0 {
		t.Fatalf("err=%v out=%+v", err, out)
	}
	if !strings.Contains(out.Output, "needs_approval -> this tool needs the user's approval") || !strings.Contains(out.Output, "execute_code -> execute_code cannot call itself") {
		t.Fatalf("output = %q", out.Output)
	}
	if len(out.ToolCalls) != 2 || out.ToolCalls[0].OK || out.ToolCalls[0].Error == "" {
		t.Fatalf("tool call summary = %+v", out.ToolCalls)
	}
}

func TestCodeModeUncaughtErrorShowsTheScriptLine(t *testing.T) {
	needPython(t)
	out, err := runCodeMode(context.Background(), t.TempDir(), codeModeInput{Code: "x = 1\nprint('before')\ntools.add(a=1, b=2)\nraise ValueError('boom')\n"}, &fakeCodeHost{})
	if err != nil {
		t.Fatal(err)
	}
	if out.ExitCode == 0 || !strings.Contains(out.Error, "boom") || !strings.Contains(out.Error, "user_code.py") || !strings.Contains(out.Error, "line 4") {
		t.Fatalf("out = %+v", out)
	}
	if out.Output != "before" {
		t.Fatalf("output = %q", out.Output)
	}
}

func TestCodeModeStopsARunawayScript(t *testing.T) {
	needPython(t)
	start := time.Now()
	out, err := runCodeMode(context.Background(), t.TempDir(), codeModeInput{Code: "import time\ntime.sleep(60)\n", TimeoutSeconds: 1}, &fakeCodeHost{})
	if err != nil {
		t.Fatal(err)
	}
	if out.ExitCode != shellTimeoutStatus || !strings.Contains(out.Error, "stopped") {
		t.Fatalf("out = %+v", out)
	}
	if time.Since(start) > 15*time.Second {
		t.Fatalf("took %v to stop", time.Since(start))
	}
}

func TestCodeModeEmptyScript(t *testing.T) {
	out, err := runCodeMode(context.Background(), t.TempDir(), codeModeInput{Code: "  "}, &fakeCodeHost{})
	if err != nil || out.ExitCode != -1 || out.Error == "" {
		t.Fatalf("err=%v out=%+v", err, out)
	}
}
