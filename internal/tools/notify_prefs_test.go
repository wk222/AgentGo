package tools

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"agentgo/internal/governance"
	"agentgo/internal/notifyprefs"
)

func TestNotifyPreferencesToolSetGetClear(t *testing.T) {
	store := notifyprefs.Open(filepath.Join(t.TempDir(), "p.json"))
	r := NewRegistry()
	if err := RegisterNotifyPrefsTool(r, store); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if out := invokeByName(t, r, ctx, "notify_preferences", `{"action":"get"}`); !strings.Contains(out, `"success":true`) || !strings.Contains(out, "没有设置推送偏好") {
		t.Fatalf("nothing is set yet: %s", out)
	}
	out := invokeByName(t, r, ctx, "notify_preferences", `{"action":"set","quiet_start":"22:00","quiet_end":"7:00","note":"只要周报和出错提醒，天气不用发"}`)
	if !strings.Contains(out, `"success":true`) || !strings.Contains(out, "22:00 到 07:00 不要打扰") {
		t.Fatalf("set: %s", out)
	}
	if got := store.Get(); got.QuietEnd != "07:00" || !strings.Contains(got.Note, "周报") {
		t.Fatalf("the store did not keep it: %+v", got)
	}
	// "set" replaces: changing only the note drops the quiet hours unless they are repeated.
	invokeByName(t, r, ctx, "notify_preferences", `{"action":"set","note":"只要出错提醒"}`)
	if got := store.Get(); got.QuietStart != "" || got.Note != "只要出错提醒" {
		t.Fatalf("set replaces everything: %+v", got)
	}
	// A refused value changes nothing and says why.
	bad := invokeByName(t, r, ctx, "notify_preferences", `{"action":"set","quiet_start":"22:00"}`)
	if strings.Contains(bad, `"success":true`) || !strings.Contains(bad, "quiet hours need both") {
		t.Fatalf("half a window: %s", bad)
	}
	if got := store.Get(); got.Note != "只要出错提醒" {
		t.Fatalf("a refused set must leave the old preferences: %+v", got)
	}
	if out := invokeByName(t, r, ctx, "notify_preferences", `{"action":"clear"}`); !strings.Contains(out, `"success":true`) || !store.Get().Empty() {
		t.Fatalf("clear: %s", out)
	}
	if out := invokeByName(t, r, ctx, "notify_preferences", `{"action":"zap"}`); strings.Contains(out, `"success":true`) {
		t.Fatalf("unknown action: %s", out)
	}
}

// The note is added to every scheduled run, so a change must be put in front of the person.
func TestNotifyPreferencesNeedsApproval(t *testing.T) {
	store := notifyprefs.Open(filepath.Join(t.TempDir(), "p.json"))
	if err := RegisterNotifyPrefsTool(NewRegistry(), store); err != nil {
		t.Fatal(err)
	}
	traits, ok := governance.ToolTraitsOf("notify_preferences")
	if !ok || traits.Risk != governance.RiskMedium || !traits.Mutating {
		t.Fatalf("notify_preferences traits = %+v (declared %v)", traits, ok)
	}
	if mut, ok := PluginStaticTools()["notify_preferences"]; !ok || !mut {
		t.Fatalf("notify_preferences must be always visible to the model and hidden in the read-only canvas: %v %v", ok, mut)
	}
}
