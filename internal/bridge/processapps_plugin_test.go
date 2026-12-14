package bridge

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/apps"
	"agentgo/internal/capability"
	"agentgo/internal/governance"
	"agentgo/internal/plugin"
	"agentgo/internal/tools"
)

var processAppToolNames = []string{
	tools.ScaffoldProcessAppTool, tools.StartProcessAppTool, tools.VerifyProcessAppTool,
	tools.StopProcessAppTool, tools.RegisterProcessAppTool,
}

// newProcessAppsRuntime boots a whole runtime (the plugin needs the real app store and tool registry) and
// lets the first-party plugins join it, the way every host does.
func newProcessAppsRuntime(t *testing.T) (*AppService, *Runtime) {
	t.Helper()
	rt := boot(t)
	s := NewAppService(rt)
	t.Cleanup(s.Close)
	return s, rt
}

// callTool runs a registered tool the way the agent loop does and decodes its JSON.
func callTool(t *testing.T, rt *Runtime, name, args string) map[string]any {
	t.Helper()
	out, err := registryTool(t, rt.toolReg, name).InvokableRun(context.Background(), args)
	if err != nil {
		t.Fatalf("%s returned a Go error: %v", name, err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%s returned %q: %v", name, out, err)
	}
	return got
}

const reportSenderJSON = `{
	"name": "report-sender",
	"description": "Send a report to a chat group.",
	"actions": [
		{"name": "send", "description": "Send a report. It cannot be recalled.", "mutating": true, "risk": "high",
		 "fields": [{"name": "target", "type": "string", "required": true, "description": "which group"},
		            {"name": "text", "type": "string", "required": true, "description": "the message"}]},
		{"name": "targets", "description": "List the groups a report can go to."}
	]}`

func decide(tool, mode, args string) governance.ToolControlDecision {
	return governance.BuildDefaultToolPolicyPipeline().Evaluate(governance.ToolPolicyContext{
		ToolName: tool, Arguments: args, SessionID: "s", Control: governance.ControlPolicyFromMode(mode),
	})
}

func TestProcessAppsPluginContributesTheFamily(t *testing.T) {
	s, rt := newProcessAppsRuntime(t)
	if got := pluginState(t, s, "process-apps"); got != plugin.StateRunning {
		t.Fatalf("process-apps is %q; plugins = %+v", got, s.ListPlugins())
	}
	// The desktop screen runs on the service the tools run on, so a program it starts is the one the agent finds.
	if rt.processApps.Load() == nil {
		t.Error("the plugin did not hand its service to the runtime, so the desktop screen cannot start anything")
	}
	balanced := agent.SessionMode{Profile: agent.ModeAssistant, Canvas: agent.CanvasBalanced}.StaticToolAllowlistIn(rt.toolReg.Declarations())
	for _, name := range processAppToolNames {
		registryTool(t, rt.toolReg, name)
		if st, ok := grantStatus(rt.capBus, "tool", "process-apps", name); !ok || st != capability.StatusPublished {
			t.Errorf("grant %s: %v %v", name, st, ok)
		}
		tr, ok := rt.toolReg.Declarations().Traits.Of(name)
		if !ok || tr.Source != "process-apps" {
			t.Errorf("%s traits = %+v ok=%v", name, tr, ok)
		}
		// The three the model would not think to search for are visible, the other two are found on request.
		static := name == tools.ScaffoldProcessAppTool || name == tools.StartProcessAppTool || name == tools.VerifyProcessAppTool
		if rt.toolReg.IsStaticTool(name) != static || balanced[name] != static {
			t.Errorf("%s: static=%v on the balanced allowlist=%v, want %v", name, rt.toolReg.IsStaticTool(name), balanced[name], static)
		}
	}
	for _, g := range rt.capBus.List("tool") {
		if strings.HasSuffix(g.ID, ":plugin:process-apps") && g.RiskLevel != toolRiskLabel(rt.declarations(), g.Name) {
			t.Errorf("bus risk of %s = %q, policy says %q", g.Name, g.RiskLevel, toolRiskLabel(rt.declarations(), g.Name))
		}
	}
	if got := governance.StaticRiskIn(rt.toolReg.Declarations().Traits, tools.StartProcessAppTool); got != governance.RiskCritical {
		t.Errorf("start_process_app static risk = %s, want critical", got)
	}

	if err := s.plugins.Stop("process-apps"); err != nil {
		t.Fatal(err)
	}
	if rt.processApps.Load() != nil {
		t.Error("the service outlived the plugin: the screen would start programs the supervisor no longer stops")
	}
	for _, name := range processAppToolNames {
		if _, ok := rt.toolReg.Get(name); ok {
			t.Errorf("%s survived the plugin stopping", name)
		}
		if _, ok := governance.ToolTraitsOf(name); ok {
			t.Errorf("the traits of %s survived the plugin stopping", name)
		}
	}
}

func TestProcessAppsPluginIsOffWhenSwitchedOff(t *testing.T) {
	t.Setenv("AGENTGO_PROCESS_APPS", "0")
	s, rt := newProcessAppsRuntime(t)
	for _, st := range s.ListPlugins() {
		if st.Name == "process-apps" {
			t.Errorf("listed although AGENTGO_PROCESS_APPS=0: %+v", st)
		}
	}
	for _, name := range processAppToolNames {
		if _, ok := rt.toolReg.Get(name); ok {
			t.Errorf("%s registered although the plugin is off", name)
		}
	}
}

// The policy has to know what the app declared, or it sees only "invoke_app_capability" and cannot tell a
// send from a lookup. This runs the real chain: the tool creates the app, the store holds it, the lookups the
// plugin installed read it, and the default pipeline decides.
func TestThePolicyKnowsWhatAnAppTheAgentBuiltDeclares(t *testing.T) {
	s, rt := newProcessAppsRuntime(t)
	if made := callTool(t, rt, tools.ScaffoldProcessAppTool, reportSenderJSON); made["ok"] != true {
		t.Fatalf("scaffold = %v", made)
	}
	send := `{"app_name":"report-sender","capability":"send","payload_json":"{\"id\":\"r1\",\"target\":\"a\",\"text\":\"hello\"}"}`
	targets := `{"app_name":"report-sender","capability":"targets"}`
	name := `{"name":"report-sender"}`

	dec := decide("invoke_app_capability", "balanced", send)
	if !dec.RequiresApproval || dec.Risk != governance.RiskHigh {
		t.Fatalf("a send must be held at the declared risk: %+v", dec)
	}
	for _, want := range []string{"report-sender", "send", "hello"} {
		if !strings.Contains(dec.Reason, want) {
			t.Errorf("reason %q lacks %q", dec.Reason, want)
		}
	}
	if !decide("invoke_app_capability", "open", send).RequiresApproval {
		t.Error("open mode still holds an action the app calls high")
	}
	for _, mode := range []string{"strict", "balanced", "open"} {
		if decide("invoke_app_capability", mode, targets).RequiresApproval {
			t.Errorf("%s: a read must not ask", mode)
		}
	}
	if start := decide(tools.StartProcessAppTool, "open", name); !start.RequiresApproval || !strings.Contains(start.Reason, "server.py") {
		t.Errorf("starting must ask in every mode and show the command: %+v", start)
	}
	if !decide(tools.VerifyProcessAppTool, "balanced", name).RequiresApproval {
		t.Error("verifying previews the high-risk send, which is worth one question")
	}

	// Stopping the plugin takes the knowledge away with it; nothing stale keeps asking.
	if err := s.plugins.Stop("process-apps"); err != nil {
		t.Fatal(err)
	}
	if decide("invoke_app_capability", "balanced", send).RequiresApproval {
		t.Error("the facts outlived the plugin")
	}
}

// What the agent builds must be found again: by a scan of the folder it was put in, and without a
// declaration being able to take the name of an app of another kind.
func TestAppsTheAgentBuiltAreRediscoveredAndNeverReplaceOthers(t *testing.T) {
	_, rt := newProcessAppsRuntime(t)
	made := callTool(t, rt, tools.ScaffoldProcessAppTool, reportSenderJSON)
	if made["ok"] != true {
		t.Fatalf("scaffold = %v", made)
	}
	dir := made["dir"].(string)

	inScan := false
	for _, d := range rt.declaredAppDirs() {
		if d == filepath.Dir(dir) {
			inScan = true
		}
	}
	if !inScan {
		t.Fatalf("%s is not in the scan list %v", filepath.Dir(dir), rt.declaredAppDirs())
	}
	if n, problems := rt.syncDeclaredApps(context.Background()); n < 1 || len(problems) != 0 {
		t.Errorf("rescan = %d, %v", n, problems)
	}

	// A declaration named like a UI app is reported and does not replace it.
	ctx := context.Background()
	if err := rt.appStore.Upsert(ctx, apps.InnerApp{Name: "report-sender", Kind: "ui", Description: "my dashboard", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	_, problems := rt.syncDeclaredApps(ctx)
	got, _ := rt.appStore.GetByName(ctx, "report-sender")
	if got.Kind != "ui" || got.Description != "my dashboard" {
		t.Errorf("the ui app was replaced at startup: %+v", got)
	}
	found := false
	for _, why := range problems {
		if strings.Contains(why, "belongs to a ui app") {
			found = true
		}
	}
	if !found {
		t.Errorf("the clash was not reported: %v", problems)
	}
}

// A program on this machine can be anywhere, and a scan that misses it looks the same as a program that does not
// exist. The folders the person lists, the data folder, and the places the agent builds into are all searched.
func TestEveryPlaceAnAppCanLiveIsScanned(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	t.Setenv("AGENTGO_APP_DIRS", first+string(os.PathListSeparator)+"  "+string(os.PathListSeparator)+second)
	rt := boot(t)
	dirs := rt.declaredAppDirs()
	for _, want := range []string{
		first, second,
		filepath.Join(rt.dataDir, "apps"),
		filepath.Join(rt.workspace, ".agentgo", "apps"),
		filepath.Join(rt.workspace, "apps"),
		rt.workspace,
	} {
		if !slices.Contains(dirs, want) {
			t.Errorf("%s is not scanned for agentgo-app.json; scanned: %v", want, dirs)
		}
	}
	for _, dir := range dirs {
		if strings.TrimSpace(dir) == "" {
			t.Errorf("an empty folder is on the scan list: %q", dirs)
		}
	}

	t.Setenv("AGENTGO_APP_DIRS", "")
	if got := boot(t).declaredAppDirs(); slices.Contains(got, first) {
		t.Errorf("a folder that is no longer listed is still scanned: %v", got)
	}
}

// The creation center is where a person (and the model, through the catalog) looks to see what can be built.
// The process app tools belong in it while they exist, and a plugin that is stopped takes them out.
func TestTheCreationCenterListsTheProcessAppToolsWhileTheyExist(t *testing.T) {
	s, _ := newProcessAppsRuntime(t)
	processTools := []string{tools.ScaffoldProcessAppTool, tools.StartProcessAppTool, tools.VerifyProcessAppTool}
	listed := func() map[string]bool {
		t.Helper()
		got := s.GetCreationCenter(context.Background())
		if got["success"] != true {
			t.Fatalf("creation center: %v", got)
		}
		out := map[string]bool{}
		for _, name := range got["available_tools"].([]string) {
			out[name] = true
		}
		return out
	}

	on := listed()
	for _, name := range processTools {
		if !on[name] {
			t.Errorf("%s is registered but the creation center does not list it", name)
		}
	}
	if !on["create_tool"] && !on["scaffold_inner_app"] {
		t.Errorf("the older creation tools vanished from the list: %v", on)
	}
	if guide, _ := s.GetCreationCenter(context.Background())["process_apps"].(string); !strings.Contains(guide, "scaffold_process_app") {
		t.Errorf("the creation center carries no pointer to process apps: %q", guide)
	}

	if err := s.plugins.Stop("process-apps"); err != nil {
		t.Fatal(err)
	}
	off := listed()
	for _, name := range processTools {
		if off[name] {
			t.Errorf("%s is listed after its plugin stopped", name)
		}
	}
}

// The agent's whole loop through the real runtime: build, start, verify, and then use what it built through the
// same tool every other app is called with - a read, and a preview of the send.
func TestTheAgentBuildsStartsVerifiesAndCallsAnApp(t *testing.T) {
	if out, err := exec.Command("python", "-c", "print(40+2)").Output(); err != nil || strings.TrimSpace(string(out)) != "42" {
		t.Skip("no usable Python on this machine")
	}
	s, rt := newProcessAppsRuntime(t)
	made := callTool(t, rt, tools.ScaffoldProcessAppTool, reportSenderJSON)
	if made["ok"] != true {
		t.Fatalf("scaffold = %v", made)
	}
	// Whatever happens below, nothing may be left running; once the plugin has been stopped the tool is gone.
	t.Cleanup(func() {
		if _, ok := rt.toolReg.Get(tools.StopProcessAppTool); ok {
			callTool(t, rt, tools.StopProcessAppTool, `{"name":"report-sender"}`)
		}
	})

	if started := callTool(t, rt, tools.StartProcessAppTool, `{"name":"report-sender"}`); started["ok"] != true {
		t.Fatalf("start = %v", started)
	}
	if verified := callTool(t, rt, tools.VerifyProcessAppTool, `{"name":"report-sender"}`); verified["ok"] != true {
		t.Fatalf("verify = %v", verified)
	}

	// The skill tells the model to ask the app about itself before anything else, and a declared app lists its
	// actions as its exports. This is the first call the model makes, by either tool that can make it.
	for toolName, args := range map[string]string{
		"invoke_app_capability": `{"app_name":"report-sender","capability":"discover"}`,
		"invoke_inner_app":      `{"app_name":"report-sender","input":"","capability":"discover"}`,
	} {
		got := callTool(t, rt, toolName, args)
		if got["error"] != nil && got["error"] != "" {
			t.Fatalf("%s discover: %v", toolName, got["error"])
		}
		if out, _ := got["output"].(string); !strings.Contains(out, "aap/1") || !strings.Contains(out, "send") {
			t.Errorf("%s discover answered %v, want the app's own description of itself", toolName, got["output"])
		}
	}

	read := callTool(t, rt, "invoke_app_capability", `{"app_name":"report-sender","capability":"targets"}`)
	if read["error"] != nil && read["error"] != "" {
		t.Fatalf("calling a read action: %v", read)
	}
	if !strings.Contains(read["output"].(string), "request") {
		t.Errorf("a read answered %v", read["output"])
	}

	preview := callTool(t, rt, "invoke_app_capability",
		`{"app_name":"report-sender","capability":"send","payload_json":"{\"id\":\"p1\",\"target\":\"a\",\"text\":\"hi\",\"dry_run\":true}"}`)
	if preview["error"] != nil && preview["error"] != "" {
		t.Fatalf("previewing the send: %v", preview)
	}
	if !strings.Contains(preview["output"].(string), "would") {
		t.Errorf("a preview must say what would happen: %v", preview["output"])
	}

	// What the plugin started stops with it. A program left behind a closed app would hold its port.
	u, err := url.Parse(made["base_url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	listening := func() bool {
		conn, err := net.DialTimeout("tcp", u.Host, 300*time.Millisecond)
		if err != nil {
			return false
		}
		conn.Close()
		return true
	}
	if !listening() {
		t.Fatal("precondition: the app should be listening")
	}
	if err := s.plugins.Stop("process-apps"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for listening() && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if listening() {
		t.Errorf("%s is still answering after the plugin stopped", u.Host)
	}
}
