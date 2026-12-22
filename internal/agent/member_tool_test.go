package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
)

func TestAToolMemberCallsThatToolWithoutTheModelAndReturnsWhatItSaid(t *testing.T) {
	g := newAppMemberRig(t, false)
	member, err := g.reg.Upsert(context.Background(), SubagentDef{
		Name: "取数工具", Role: "按数据集名取数", Enabled: true, Kind: SubagentKindTool, Tool: "probe_data", Args: `{"dataset":"reverse_stats"}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	report, pause, err := g.runner.runSubagent(context.Background(), g.cfg, "mgr-tool", member, `{"date":"2026-12-22"}`, "")
	if err != nil || pause != nil {
		t.Fatalf("report=%q pause=%v err=%v", report, pause, err)
	}
	if !strings.Contains(report, "67.5%") || !strings.HasPrefix(report, `{"rows"`) {
		t.Errorf("the manager must read exactly what the tool returned: %q", report)
	}
	if len(g.probeCalls) != 1 || g.probeCalls[0].Dataset != "reverse_stats" || g.probeCalls[0].Date != "2026-12-22" {
		t.Fatalf("the tool gets the member's defaults under the task's fields: %+v", g.probeCalls)
	}
	if len(g.calls) != 0 {
		t.Errorf("a tool member must not call the app tool: %+v", g.calls)
	}
	if n := len(g.up.Bodies()); n != 0 {
		t.Errorf("the language model was called %d times", n)
	}
}

func TestAToolMemberTakesAnEmptyObjectAsATaskAndKeepsItsDefaults(t *testing.T) {
	g := newAppMemberRig(t, false)
	member, err := g.reg.Upsert(context.Background(), SubagentDef{Name: "只有默认", Enabled: true, Kind: SubagentKindTool, Tool: "probe_data", Args: `{"dataset":"d1"}`})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := g.runner.runSubagent(context.Background(), g.cfg, "mgr-tool2", member, `{}`, ""); err != nil {
		t.Fatal(err)
	}
	if len(g.probeCalls) != 1 || g.probeCalls[0].Dataset != "d1" {
		t.Fatalf("calls = %+v", g.probeCalls)
	}
}

func TestToolMemberFieldsAreCheckedAndStored(t *testing.T) {
	g := newAppMemberRig(t, false)
	ctx := context.Background()
	got, err := g.reg.Upsert(ctx, SubagentDef{Name: "t1", Kind: SubagentKindTool, Tool: " probe_data ", App: "x", Action: "y"})
	if err != nil || got.Tool != "probe_data" || got.App != "" || got.Action != "" || got.SystemPrompt == "" {
		t.Fatalf("a tool member keeps its tool, drops an app binding and gets a description: %+v err=%v", got, err)
	}
	again, ok, err := g.reg.Get(ctx, "t1")
	if err != nil || !ok || again.Tool != "probe_data" || again.Kind != SubagentKindTool {
		t.Fatalf("stored: %+v ok=%v err=%v", again, ok, err)
	}
	if _, err := g.reg.Upsert(ctx, SubagentDef{Name: "t2", Kind: SubagentKindTool}); err == nil {
		t.Error("a tool member without a tool must be refused")
	}
	if _, err := g.reg.Upsert(ctx, SubagentDef{Name: "t3", Kind: SubagentKindTool, Tool: "x", Args: "[1]"}); err == nil {
		t.Error("default args that are not an object must be refused")
	}
	app, err := g.reg.Upsert(ctx, SubagentDef{Name: "a1", Kind: SubagentKindApp, App: "x", Action: "y", Tool: "leftover"})
	if err != nil || app.Tool != "" {
		t.Errorf("an app member carries no tool: %+v err=%v", app, err)
	}
	plain := SubagentDef{}
	if !got.Scripted() || !app.Scripted() || plain.Scripted() {
		t.Error("app and tool members are scripted, an agent is not")
	}
}

func TestAToolMembersCallReadsTheToolNameFromTheConversation(t *testing.T) {
	d := SubagentDef{Name: "x", Kind: SubagentKindTool, Tool: "probe_data", Args: `{"dataset":"d"}`}
	prompt, err := scriptedMemberPrompt(d, `{"date":"z"}`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := appMemberModel{}.Generate(context.Background(), []*schema.Message{schema.SystemMessage("rules"), schema.UserMessage(prompt)})
	if err != nil || len(got.ToolCalls) != 1 || got.ToolCalls[0].Function.Name != "probe_data" {
		t.Fatalf("%+v %v", got, err)
	}
	if !strings.Contains(got.ToolCalls[0].Function.Arguments, `"dataset":"d"`) || !strings.Contains(got.ToolCalls[0].Function.Arguments, `"date":"z"`) {
		t.Errorf("arguments = %s", got.ToolCalls[0].Function.Arguments)
	}
	model := appMemberModel{}
	if _, err := model.Generate(context.Background(), []*schema.Message{schema.UserMessage(toolMemberMarker + "not json")}); err == nil {
		t.Error("an unreadable call must be an error, not an empty call")
	}
}
