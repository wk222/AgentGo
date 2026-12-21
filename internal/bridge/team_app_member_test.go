package bridge

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentgo/internal/agent"
	"agentgo/internal/apps"
)

func TestTheManagerCanPutAnAppActionOnTheRoster(t *testing.T) {
	rt, store, _ := teamToolRuntime(t, "app_member_roster")
	ctx := context.Background()
	if rt.appStore == nil || rt.agentRunner.SubagentRegistry() == nil {
		t.Fatal("the runtime under test must have an app store and a member registry")
	}
	if err := rt.appStore.Upsert(ctx, apps.InnerApp{Name: "fetcher", Kind: "process", Enabled: true, Exports: []string{"fetch"}}); err != nil {
		t.Fatal(err)
	}

	rt.mu.Lock()
	rt.activeProjectID = "pa"
	rt.mu.Unlock()
	if _, err := rt.AddTeamAppMember(ctx, "s1", "取数员", "", "no-such-app", "fetch", ""); err == nil || !strings.Contains(err.Error(), "没有叫") {
		t.Fatalf("an app that does not exist must be refused with the way to make one: %v", err)
	}
	if _, err := rt.AddTeamAppMember(ctx, "s1", "取数员", "", "fetcher", "delete", ""); err == nil || !strings.Contains(err.Error(), "fetch") {
		t.Fatalf("an undeclared action must be refused with the declared ones: %v", err)
	}
	if _, err := rt.AddTeamAppMember(ctx, "s1", "取数员", "", "fetcher", "fetch", "不是JSON"); err == nil {
		t.Fatal("default args that are not a JSON object must be refused")
	}
	if got, _ := store.Profile(ctx, "pa"); len(got.MemberIDs) != 2 {
		t.Fatalf("a refused call leaves the roster alone: %+v", got.MemberIDs)
	}

	res, err := rt.AddTeamAppMember(ctx, "s1", "取数员", "按日期取数", "fetcher", "fetch", `{"unit":"all"}`)
	if err != nil {
		t.Fatal(err)
	}
	receipt, ok := res.(appMemberReceipt)
	if !ok || receipt.App != "fetcher" || receipt.Action != "fetch" || receipt.ID == "" {
		t.Fatalf("the receipt names the member as stored: %+v", res)
	}
	got, _ := store.Profile(ctx, "pa")
	if len(got.MemberIDs) != 3 || got.MemberIDs[2] != receipt.ID {
		t.Fatalf("the member joins the roster: %+v", got.MemberIDs)
	}
	def, _, _ := rt.agentRunner.SubagentRegistry().Get(ctx, receipt.ID)
	if def.Kind != agent.SubagentKindApp || def.Action != "fetch" || def.Args != `{"unit":"all"}` {
		t.Fatalf("the member is stored as an app member: %+v", def)
	}
	if line := rosterRole(def); !strings.HasPrefix(line, appMemberTag) || !strings.Contains(line, "按日期取数") {
		t.Fatalf("the roster tells an app member from an agent: %q", line)
	}

	dir := rt.expertOptions().UserDir
	if _, err := os.Stat(filepath.Join(dir, TeamManagerID+".md")); err != nil {
		t.Fatalf("adding a member rewrites the management agent's file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, memberExpertID(receipt.ID)+".md")); err == nil {
		t.Fatal("an app member has no conversation, so it must get no expert file")
	}

	// calling again with the same name updates the member, it does not add a second one
	if _, err := rt.AddTeamAppMember(ctx, "s1", "取数员", "改过的说明", "fetcher", "fetch", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ = store.Profile(ctx, "pa"); len(got.MemberIDs) != 3 {
		t.Fatalf("the same name is the same member: %+v", got.MemberIDs)
	}

	if _, err := rt.agentRunner.SubagentRegistry().Upsert(ctx, agent.SubagentDef{Name: "复核员", SystemPrompt: "复核数字", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.AddTeamAppMember(ctx, "s1", "复核员", "", "fetcher", "fetch", ""); err == nil {
		t.Fatal("an agent member must not be turned into an app member by a name clash")
	}
}
