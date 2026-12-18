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
	return map[string]string{"brief": "经分通报"}, nil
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

func TestTeamProfileToolActsOnTheCallersConversation(t *testing.T) {
	r := NewRegistry()
	if err := RegisterTeamProfileTool(r); err != nil {
		t.Fatal(err)
	}
	f := &fakeTeamProfile{}
	SetTeamProfileHandler(f)
	t.Cleanup(func() { SetTeamProfileHandler(nil) })
	ctx := governance.WithSessionID(context.Background(), "sess-A")

	if out := invokeByName(t, r, ctx, "team_profile", `{"action":"read"}`); !strings.Contains(out, `"success":true`) || !strings.Contains(out, "经分通报") {
		t.Fatalf("read: %s", out)
	}
	if out := invokeByName(t, r, ctx, "team_profile", `{"action":"set_brief","text":"新设定"}`); !strings.Contains(out, `"success":true`) {
		t.Fatalf("set_brief: %s", out)
	}
	if out := invokeByName(t, r, ctx, "team_profile", `{"action":"set_note","member":"取数员","text":"只读"}`); !strings.Contains(out, `"success":true`) {
		t.Fatalf("set_note: %s", out)
	}
	if got := strings.Join(f.calls, "|"); got != "read:sess-A|brief:sess-A:新设定|note:sess-A:取数员:只读" {
		t.Fatalf("every call carries the conversation it came from: %s", got)
	}

	for name, args := range map[string]string{
		"a note without a member": `{"action":"set_note","text":"x"}`,
		"an unknown action":       `{"action":"delete"}`,
		"a member who is gone":    `{"action":"set_note","member":"没有这个人","text":"x"}`,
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
