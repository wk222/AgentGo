package tools

import (
	"context"
	"database/sql"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"
	_ "modernc.org/sqlite"

	"agentgo/internal/apps"
	"agentgo/internal/governance"
)

func processAppFixture(t *testing.T) (map[string]ProcessAppTool, string) {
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
	sup := apps.NewSupervisor()
	t.Cleanup(sup.StopAll)
	ws := t.TempDir()
	svc := &apps.ProcessAppService{Store: store, Supervisor: sup, Workspace: func() string { return ws }, DataDir: t.TempDir()}
	list, err := ProcessAppTools(svc)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]ProcessAppTool{}
	for _, pt := range list {
		byName[pt.Spec.Name] = pt
	}
	return byName, ws
}

func runProcessTool(t *testing.T, tl map[string]ProcessAppTool, name, args string) map[string]any {
	t.Helper()
	pt, ok := tl[name]
	if !ok {
		t.Fatalf("no tool %q", name)
	}
	out, err := pt.Tool.(einotool.InvokableTool).InvokableRun(context.Background(), args)
	if err != nil {
		t.Fatalf("%s returned a Go error, which would end the run: %v", name, err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%s returned %q, not JSON: %v", name, out, err)
	}
	return got
}

func TestProcessAppToolsDeclareWhatTheyAre(t *testing.T) {
	tl, _ := processAppFixture(t)
	want := map[string]struct {
		static, mutating bool
		risk             governance.RiskLevel
	}{
		ScaffoldProcessAppTool: {true, true, governance.RiskMedium},
		StartProcessAppTool:    {true, true, governance.RiskHigh},
		VerifyProcessAppTool:   {true, false, governance.RiskLow},
		StopProcessAppTool:     {false, false, governance.RiskLow},
		RegisterProcessAppTool: {false, false, governance.RiskMedium},
	}
	if len(tl) != len(want) {
		t.Fatalf("the family has %d tools, the test knows %d", len(tl), len(want))
	}
	for name, w := range want {
		pt, ok := tl[name]
		if !ok {
			t.Errorf("missing tool %s", name)
			continue
		}
		s := pt.Spec
		if s.Static != w.static || s.Mutating != w.mutating || s.Risk != w.risk || s.Source != ProcessAppSource {
			t.Errorf("%s declares %+v, want static=%v mutating=%v risk=%s source=%s", name, s, w.static, w.mutating, w.risk, ProcessAppSource)
		}
		info, err := pt.Tool.Info(context.Background())
		if err != nil || info.Name != name {
			t.Errorf("%s: info = %+v err=%v", name, info, err)
		}
	}

	// Published through Declare, the start tool is held for approval in every mode: it runs code from disk.
	dispose := Declare(tl[StartProcessAppTool].Spec)
	defer dispose()
	if got := governance.StaticRisk(StartProcessAppTool); got != governance.RiskCritical {
		t.Errorf("start_process_app static risk = %s, want critical", got)
	}
	if !IsStaticTool(StartProcessAppTool) {
		t.Error("start_process_app must be visible without a search")
	}
}

func TestScaffoldSchemaTeachesTheModelWhatToSend(t *testing.T) {
	tl, _ := processAppFixture(t)
	info, err := tl[ScaffoldProcessAppTool].Tool.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	js, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(js)
	schema := string(raw)
	for _, want := range []string{
		`"actions"`, `"mutating"`, `"risk"`, `"fields"`, `"required"`,
		"cannot be taken back", // the risk description survives the schema tag intact, parentheses and all
		"a message sent to a real group",
		"free one in 17900-17999",
		"never list id or dry_run here", // a model that lists them is refused, and that is one more round trip
		"like task_id",
	} {
		if !strings.Contains(schema, want) {
			t.Errorf("schema lacks %q:\n%s", want, schema)
		}
	}
	desc := info.Desc
	for _, want := range []string{"agentgo-app.json", "server.py", "start_process_app", "verify_process_app", "invoke_app_capability", "dry_run", "risk=high"} {
		if !strings.Contains(desc, want) {
			t.Errorf("description lacks %q", want)
		}
	}
}

func TestProcessAppFailuresAreDataNotErrors(t *testing.T) {
	tl, _ := processAppFixture(t)

	bad := runProcessTool(t, tl, ScaffoldProcessAppTool, `{"name":"X","description":"","actions":[]}`)
	if bad["ok"] != false || !strings.Contains(bad["error"].(string), "problem") {
		t.Errorf("an invalid scaffold = %v, want ok:false listing the problems", bad)
	}
	unknown := runProcessTool(t, tl, StartProcessAppTool, `{"name":"nothing-here"}`)
	if unknown["ok"] != false || !strings.Contains(unknown["error"].(string), "no app named") {
		t.Errorf("starting an unknown app = %v", unknown)
	}
	if got := runProcessTool(t, tl, VerifyProcessAppTool, `{"name":"nothing-here"}`); got["ok"] != false {
		t.Errorf("verifying an unknown app = %v", got)
	}
	if got := runProcessTool(t, tl, RegisterProcessAppTool, `{"dir":"no/such/folder"}`); got["ok"] != false {
		t.Errorf("registering a missing folder = %v", got)
	}
	if got := runProcessTool(t, tl, StopProcessAppTool, `{"name":"nothing-here"}`); got["ok"] != true || got["stopped"] != false {
		t.Errorf("stopping what is not running = %v", got)
	}
}

// What the model does, in the order it does it, with the arguments it would send.
func TestTheToolsTakeAnAppFromNothingToVerified(t *testing.T) {
	if out, err := exec.Command("python", "-c", "print(40+2)").Output(); err != nil || strings.TrimSpace(string(out)) != "42" {
		t.Skip("no usable Python on this machine")
	}
	tl, ws := processAppFixture(t)

	made := runProcessTool(t, tl, ScaffoldProcessAppTool, `{
		"name": "report-sender",
		"description": "Send a report to a chat group.",
		"actions": [
			{"name": "send", "description": "Send a report. It cannot be recalled.", "mutating": true, "risk": "high",
			 "fields": [{"name": "target", "type": "string", "required": true, "description": "which group"},
			            {"name": "text", "type": "string", "required": true, "description": "the message"}]},
			{"name": "targets", "description": "List the groups a report can go to."}
		]}`)
	if made["ok"] != true || made["registered"] != true {
		t.Fatalf("scaffold = %v", made)
	}
	if want := filepath.Join(ws, ".agentgo", "apps", "report-sender"); made["dir"] != want {
		t.Errorf("dir = %v, want %s", made["dir"], want)
	}

	started := runProcessTool(t, tl, StartProcessAppTool, `{"name":"report-sender"}`)
	if started["ok"] != true || started["state"] != "started" {
		t.Fatalf("start = %v", started)
	}
	verified := runProcessTool(t, tl, VerifyProcessAppTool, `{"name":"report-sender"}`)
	if verified["ok"] != true || verified["failed"].(float64) != 0 {
		t.Fatalf("verify = %v", verified)
	}
	restarted := runProcessTool(t, tl, StartProcessAppTool, `{"name":"report-sender","restart":true}`)
	if restarted["ok"] != true || restarted["pid"] == started["pid"] {
		t.Errorf("restart = %v (first %v)", restarted, started["pid"])
	}
	if stopped := runProcessTool(t, tl, StopProcessAppTool, `{"name":"report-sender"}`); stopped["stopped"] != true {
		t.Errorf("stop = %v", stopped)
	}
}
