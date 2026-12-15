package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentgo/internal/config"
	"agentgo/internal/skills"
)

// A skill this model may not load is neither advertised in the tool description
// nor returned when it asks for it by id.
func TestActivateSkillRefusesWhatTheModelMayNotLoad(t *testing.T) {
	ws := t.TempDir()
	writeSkill(t, ws, "closed", "---\nname: closed\ndescription: 用户要保密时先读本技能\ndisable_model_invocation: true\n---\nbody\n")
	writeSkill(t, ws, "visual", "---\nname: visual\ndescription: 用户要看图时先读本技能\nmodels: [multimodal]\n---\nbody\n")
	t.Setenv(config.ModelClass.Name(), "default")

	tl := activateSkillTool(t, ws)
	info, _ := tl.Info(context.Background())
	if strings.Contains(info.Desc, "skill:closed") || strings.Contains(info.Desc, "skill:visual") {
		t.Errorf("the catalog must not offer a skill this model may not load:\n%s", info.Desc)
	}
	for _, id := range []string{"skill:closed", "skill:visual"} {
		out := activate(t, tl, id)
		if !strings.Contains(out.Message, "not available to this model") || out.Content != "" {
			t.Errorf("%s: %+v", id, out)
		}
	}

	// The class it was written for may load it; the one that forbids invocation stays closed.
	t.Setenv(config.ModelClass.Name(), "multimodal")
	if out := activate(t, tl, "skill:visual"); !strings.Contains(out.Message, "skill loaded: visual") {
		t.Errorf("visual under its own class: %+v", out)
	}
	if out := activate(t, tl, "skill:closed"); !strings.Contains(out.Message, "not available to this model") {
		t.Errorf("closed must stay closed: %+v", out)
	}
}

// Running a skill's scripts is invoking the skill, so the same gate applies.
func TestRunSkillScriptRefusesWhatTheModelMayNotLoad(t *testing.T) {
	ws := t.TempDir()
	dir := filepath.Join(ws, "skills", "closed")
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	doc := "---\nname: closed\ndescription: 用户要保密时先读本技能\ndisable_model_invocation: true\n---\n# closed\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "run.sh"), []byte("echo hi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	l := skills.NewLoader(ws)
	l.Reload()

	out := runSkillScript(context.Background(), l, runSkillScriptInput{SkillID: "skill:closed", Script: "scripts/run.sh"})
	if out.Success || !strings.Contains(out.Error, "not available to this model") {
		t.Fatalf("out = %+v", out)
	}
}
