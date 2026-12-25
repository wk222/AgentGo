package bridge

import (
	"context"
	"encoding/json"
	"testing"

	"agentgo/internal/agent"
	"agentgo/internal/extpack"
)

func TestPackMemberOfKindToolIsStoredAsAToolMember(t *testing.T) {
	rt, _, _ := teamToolRuntime(t, "pack_tool_member")
	reg := rt.subagentRegistry()
	ctx := context.Background()

	tool := extensionMemberDef(extpack.ResolvedSubagent{PackID: "p", Decl: extpack.SubagentDecl{
		ID: "fetch", Name: "取数（工具）", Role: "按数据集取数", Kind: "tool", Tool: "data_fetch",
		Args: json.RawMessage(`{ "dataset": "contract_realtime" }`),
	}}, nil)
	if _, err := reg.Upsert(ctx, tool); err != nil {
		t.Fatal(err)
	}
	got, ok, _ := reg.Get(ctx, "ext-p-fetch")
	if !ok || got.Kind != agent.SubagentKindTool || got.Tool != "data_fetch" || got.Args != `{"dataset":"contract_realtime"}` || got.SystemPrompt == "" {
		t.Fatalf("a pack member with kind=tool is stored as a tool member with its default args: %+v ok=%v", got, ok)
	}

	plain := extensionMemberDef(extpack.ResolvedSubagent{PackID: "p", Decl: extpack.SubagentDecl{
		ID: "rev", Name: "审阅员", SystemPrompt: "只做复核。", Args: json.RawMessage(`null`),
	}}, nil)
	if _, err := reg.Upsert(ctx, plain); err != nil {
		t.Fatal(err)
	}
	if got, ok, _ := reg.Get(ctx, "ext-p-rev"); !ok || got.Kind != "" || got.SystemPrompt != "只做复核。" || got.Args != "" {
		t.Fatalf("an ordinary pack member stays an agent: %+v ok=%v", got, ok)
	}

	bad := extensionMemberDef(extpack.ResolvedSubagent{PackID: "p", Decl: extpack.SubagentDecl{ID: "x", Name: "没写工具", Kind: "tool"}}, nil)
	if _, err := reg.Upsert(ctx, bad); err == nil {
		t.Fatal("a tool member that names no tool must be refused")
	}
}