package tools

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"
	_ "modernc.org/sqlite"

	"agentgo/internal/apps"
)

type recordingInvoker struct{ calls []map[string]string }

func (r *recordingInvoker) InvokeInnerApp(_ context.Context, name, input, capability, action, payloadJSON string) apps.InvokeResult {
	r.calls = append(r.calls, map[string]string{
		"name": name, "input": input, "capability": capability, "action": action, "payload": payloadJSON,
	})
	return apps.InvokeResult{Output: "done"}
}

func innerAppToolsFixture(t *testing.T) (*Registry, *recordingInvoker) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store, err := apps.NewStore(db)
	if err != nil {
		t.Fatal(err)
	}
	inv := &recordingInvoker{}
	reg := NewRegistry()
	if err := RegisterInnerAppTools(reg, store, inv, nil); err != nil {
		t.Fatal(err)
	}
	return reg, inv
}

// A model reads these two descriptions to learn how to call the program it just built. They have to say what a
// process app takes - an action as the capability, the app's own JSON as the body, discover first - and that
// a call that changes something needs an id, or the first real call is a rejection it then has to decode.
func TestTheInvokeToolsExplainHowToCallAProcessApp(t *testing.T) {
	reg, _ := innerAppToolsFixture(t)
	wants := map[string][]string{
		"invoke_inner_app":      {"process app", "capability", "discover", "input is the JSON body"},
		"invoke_app_capability": {"process app", "payload_json", "discover", "unique id", "dry_run"},
	}
	for name, words := range wants {
		tool, ok := reg.Get(name)
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		info, err := tool.Info(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range words {
			if !strings.Contains(info.Desc, want) {
				t.Errorf("%s: the description does not say %q:\n%s", name, want, info.Desc)
			}
		}
	}
}

// What the descriptions promise has to be what the tools send: invoke_app_capability puts the action in both
// fields and the body in the payload, invoke_inner_app puts the body in the input.
func TestTheInvokeToolsHandTheActionAndBodyToTheApp(t *testing.T) {
	reg, inv := innerAppToolsFixture(t)
	run := func(name, args string) string {
		t.Helper()
		tool, ok := reg.Get(name)
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		out, err := tool.(einotool.InvokableTool).InvokableRun(context.Background(), args)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return out
	}

	if out := run("invoke_app_capability",
		`{"app_name":"report-sender","capability":"send","payload_json":"{\"id\":\"1\",\"dry_run\":true}"}`); !strings.Contains(out, "done") {
		t.Fatalf("the call did not return the app's answer: %s", out)
	}
	if out := run("invoke_inner_app",
		`{"app_name":"report-sender","capability":"targets","input":"{\"limit\":3}"}`); !strings.Contains(out, "done") {
		t.Fatalf("the call did not return the app's answer: %s", out)
	}
	if len(inv.calls) != 2 {
		t.Fatalf("calls = %v", inv.calls)
	}
	if got := inv.calls[0]; got["name"] != "report-sender" || got["capability"] != "send" || got["action"] != "send" || got["payload"] != `{"id":"1","dry_run":true}` {
		t.Errorf("invoke_app_capability gave the app %v", got)
	}
	if got := inv.calls[1]; got["name"] != "report-sender" || got["capability"] != "targets" || got["input"] != `{"limit":3}` {
		t.Errorf("invoke_inner_app gave the app %v", got)
	}
}
