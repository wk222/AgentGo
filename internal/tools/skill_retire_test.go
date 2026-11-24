package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentgo/internal/skills"
)

func TestEvolveSkillReviewRetireRestore(t *testing.T) {
	ws := t.TempDir()
	usage := filepath.Join(t.TempDir(), "usage.json")
	r := NewRegistry()
	if err := RegisterSkillEvolveTool(r, ws, WithSkillUsageFile(usage)); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	call := func(args string) string {
		t.Helper()
		out, err := r.InvokeJSON(ctx, "evolve_skill", args)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	if out := call(`{"action":"review"}`); !strings.Contains(out, `"success":true`) || !strings.Contains(out, "还没有自己保存的技能") {
		t.Fatalf("an empty workspace has nothing to review: %s", out)
	}

	// An old skill nobody uses, and one that is in use.
	for _, name := range []string{"stale-flow", "daily-flow"} {
		call(`{"action":"save","skill_name":"` + name + `","code_snippet":"# ` + name + `\n\n流程说明，这里写了做这件事的步骤和注意事项。\n"}`)
	}
	old := time.Now().AddDate(0, 0, -120)
	if err := os.Chtimes(filepath.Join(ws, "skills", "stale-flow", "SKILL.md"), old, old); err != nil {
		t.Fatal(err)
	}
	loader := skills.NewLoader(ws)
	loader.SetUsageFile(usage)
	loader.Reload()
	loader.RecordUse("skill:daily-flow", time.Now()) // what activate_skill does

	out := call(`{"action":"review"}`)
	if !strings.Contains(out, "stale-flow") || !strings.Contains(out, "超过 60 天没用") || !strings.Contains(out, "先把清单告诉用户") {
		t.Fatalf("the review names the dormant skill and tells the model to ask the user first: %s", out)
	}
	if strings.Contains(out, "`daily-flow`（") {
		t.Fatalf("a skill in use is not dormant: %s", out)
	}
	if out := call(`{"action":"review","idle_days":400}`); strings.Contains(out, "`stale-flow`（") {
		t.Fatalf("a longer threshold spares it: %s", out)
	}

	retired := call(`{"action":"retire","skill_name":"stale-flow"}`)
	if !strings.Contains(retired, `"success":true`) || !strings.Contains(retired, "没有删除") {
		t.Fatalf("retire: %s", retired)
	}
	if _, err := os.Stat(filepath.Join(ws, "skills", "stale-flow")); err == nil {
		t.Fatal("the skill folder must have moved")
	}
	after := call(`{"action":"review"}`)
	if strings.Contains(after, `"name":"stale-flow"`) || !strings.Contains(after, `"name":"daily-flow"`) {
		t.Fatalf("a retired skill is no longer reviewed as live, the others stay: %s", after)
	}
	if !strings.Contains(after, `"retired":["stale-flow-`) {
		t.Fatalf("the review also shows what is in the retired folder: %s", after)
	}
	if out := call(`{"action":"retire","skill_name":"office"}`); strings.Contains(out, `"success":true`) || !strings.Contains(out, "built into the program") {
		t.Fatalf("a built-in skill cannot be retired: %s", out)
	}

	if out := call(`{"action":"restore","skill_name":"stale-flow"}`); !strings.Contains(out, `"success":true`) {
		t.Fatalf("restore: %s", out)
	}
	if _, err := os.Stat(filepath.Join(ws, "skills", "stale-flow", "SKILL.md")); err != nil {
		t.Fatalf("restored skill is back: %v", err)
	}
	if out := call(`{"action":"restore","skill_name":"stale-flow"}`); strings.Contains(out, `"success":true`) {
		t.Fatalf("restoring twice has nothing to restore: %s", out)
	}
	if out := call(`{"action":"zap","skill_name":"x"}`); !strings.Contains(out, "review, retire, restore") {
		t.Fatalf("the error lists the actions: %s", out)
	}
}
