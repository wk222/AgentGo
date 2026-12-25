package tools

import (
	"context"
	"errors"
	"strings"
	"testing"

	"agentgo/internal/governance"
)

type fakeTeamProfile struct {
	calls []string
}

func (f *fakeTeamProfile) ReadTeamProfile(_ context.Context, sid string) (any, error) {
	f.calls = append(f.calls, "read:"+sid)
	return map[string]string{"brief": "数据通报"}, nil
}
func (f *fakeTeamProfile) SetTeamBrief(_ context.Context, sid, text string) (any, error) {
	f.calls = append(f.calls, "brief:"+sid+":"+text)
	return nil, nil
}
func (f *fakeTeamProfile) SetTeamMemberNote(_ context.Context, sid, member, text string) (any, error) {
	if member == "没有这个人" {
		return nil, errors.New("团队里没有这位成员")
	}
	f.calls = append(f.calls, "note:"+sid+":"+member+":"+text)
	return nil, nil
}
func (f *fakeTeamProfile) SetTeamKnowledge(_ context.Context, sid, agent, title, body string) (any, error) {
	f.calls = append(f.calls, "kset:"+sid+":"+agent+":"+title+":"+body)
	return nil, nil
}
func (f *fakeTeamProfile) RemoveTeamKnowledge(_ context.Context, sid, agent, title string) (any, error) {
	f.calls = append(f.calls, "kdel:"+sid+":"+agent+":"+title)
	return nil, nil
}
func (f *fakeTeamProfile) AddTeamAppMember(_ context.Context, sid, name, role, app, action, args string) (any, error) {
	f.calls = append(f.calls, "app:"+sid+":"+name+":"+role+":"+app+":"+action+":"+args)
	return nil, nil
}

func (f *fakeTeamProfile) AddTeamToolMember(_ context.Context, sid, name, role, tool, args string) (any, error) {
	if tool == "invoke_subagent" {
		return nil, errors.New("工具不能做成员")
	}
	f.calls = append(f.calls, "tool:"+sid+":"+name+":"+role+":"+tool+":"+args)
	return nil, nil
}

func TestTeamProfileToolAddsAToolMemberOnTheCallersConversation(t *testing.T) {
	r := NewRegistry()
	if err := RegisterTeamProfileTool(r); err != nil {
		t.Fatal(err)
	}
	f := &fakeTeamProfile{}
	SetTeamProfileHandler(f)
	t.Cleanup(func() { SetTeamProfileHandler(nil) })
	ctx := governance.WithSessionID(context.Background(), "sess-B")
	if out := invokeByName(t, r, ctx, "team_profile", `{"action":"add_tool_member","member":"取数工具","role":"按数据集取数","tool":"data_fetch","args":"{\"dataset\":\"contract_realtime\"}"}`); !strings.Contains(out, `"success":true`) {
		t.Fatalf("add_tool_member: %s", out)
	}
	if got := strings.Join(f.calls, "|"); got != `tool:sess-B:取数工具:按数据集取数:data_fetch:{"dataset":"contract_realtime"}` {
		t.Fatalf("the call carries the conversation and every field: %s", got)
	}
	for name, args := range map[string]string{
		"no member":      `{"action":"add_tool_member","tool":"data_fetch"}`,
		"no tool":        `{"action":"add_tool_member","member":"取数工具"}`,
		"a refused tool": `{"action":"add_tool_member","member":"派活","tool":"invoke_subagent"}`,
	} {
		if out := invokeByName(t, r, ctx, "team_profile", args); strings.Contains(out, `"success":true`) || !strings.Contains(out, `"error"`) {
			t.Errorf("%s must be refused with a reason: %s", name, out)
		}
	}
}

func TestTeamProfileToolActsOnTheCallersConversation(t *testing.T) {
	r := NewRegistry()
	if err := RegisterTeamProfileTool(r); err != nil {
		t.Fatal(err)
	}
	f := &fakeTeamProfile{}
	SetTeamProfileHandler(f)
	t.Cleanup(func() { SetTeamProfileHandler(nil) })
	ctx := governance.WithSessionID(context.Background(), "sess-A")

	if out := invokeByName(t, r, ctx, "team_profile", `{"action":"read"}`); !strings.Contains(out, `"success":true`) || !strings.Contains(out, "数据通报") {
		t.Fatalf("read: %s", out)
	}
	if out := invokeByName(t, r, ctx, "team_profile", `{"action":"set_brief","text":"新设定"}`); !strings.Contains(out, `"success":true`) {
		t.Fatalf("set_brief: %s", out)
	}
	if out := invokeByName(t, r, ctx, "team_profile", `{"action":"set_note","member":"取数员","text":"只读"}`); !strings.Contains(out, `"success":true`) {
		t.Fatalf("set_note: %s", out)
	}
	if out := invokeByName(t, r, ctx, "team_profile", `{"action":"set_knowledge","member":"复核员","title":"口径","text":"以数据为准"}`); !strings.Contains(out, `"success":true`) {
		t.Fatalf("set_knowledge: %s", out)
	}
	if out := invokeByName(t, r, ctx, "team_profile", `{"action":"remove_knowledge","member":"复核员","title":"口径"}`); !strings.Contains(out, `"success":true`) {
		t.Fatalf("remove_knowledge: %s", out)
	}
	if out := invokeByName(t, r, ctx, "team_profile", `{"action":"add_app_member","member":"取数员","role":"按日期取数","app":"fetcher","app_action":"fetch","args":"{\"unit\":\"all\"}"}`); !strings.Contains(out, `"success":true`) {
		t.Fatalf("add_app_member: %s", out)
	}
	if got := strings.Join(f.calls, "|"); got != "read:sess-A|brief:sess-A:新设定|note:sess-A:取数员:只读|kset:sess-A:复核员:口径:以数据为准|kdel:sess-A:复核员:口径|app:sess-A:取数员:按日期取数:fetcher:fetch:{\"unit\":\"all\"}" {
		t.Fatalf("every call carries the conversation it came from: %s", got)
	}

	for name, args := range map[string]string{
		"a note without a member":         `{"action":"set_note","text":"x"}`,
		"an unknown action":               `{"action":"delete"}`,
		"knowledge without title":         `{"action":"set_knowledge","member":"复核员","text":"x"}`,
		"knowledge without text":          `{"action":"set_knowledge","member":"复核员","title":"t"}`,
		"remove without a title":          `{"action":"remove_knowledge","member":"复核员"}`,
		"a member who is gone":            `{"action":"set_note","member":"没有这个人","text":"x"}`,
		"an app member without an action": `{"action":"add_app_member","member":"取数员","app":"fetcher"}`,
	} {
		if out := invokeByName(t, r, ctx, "team_profile", args); strings.Contains(out, `"success":true`) || !strings.Contains(out, `"error"`) {
			t.Errorf("%s must be refused with a reason: %s", name, out)
		}
	}
	SetTeamProfileHandler(nil)
	if out := invokeByName(t, r, ctx, "team_profile", `{"action":"read"}`); !strings.Contains(out, "not available") {
		t.Fatalf("without a host it says so: %s", out)
	}
}
