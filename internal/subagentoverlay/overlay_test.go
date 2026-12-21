package subagentoverlay

import "testing"

func TestResolveOnlyWhilePackPromptIsTheBase(t *testing.T) {
	dir := t.TempDir()
	if m, err := Load(dir); err != nil || len(m) != 0 {
		t.Fatalf("missing file should be empty: %v %v", m, err)
	}
	if err := Set(dir, "ext-p-reviewer", "evolved", Digest("pack v1")); err != nil {
		t.Fatal(err)
	}
	m, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := Resolve(m, "ext-p-reviewer", "pack v1"); got != "evolved" {
		t.Errorf("overlay should apply on its base, got %q", got)
	}
	if got := Resolve(m, "ext-p-reviewer", "pack v2"); got != "pack v2" {
		t.Errorf("a newer pack prompt must win, got %q", got)
	}
	if got := Resolve(m, "ext-p-other", "pack v1"); got != "pack v1" {
		t.Errorf("other agents are untouched, got %q", got)
	}
	if err := Clear(dir, "ext-p-reviewer"); err != nil {
		t.Fatal(err)
	}
	m, _ = Load(dir)
	if got := Resolve(m, "ext-p-reviewer", "pack v1"); got != "pack v1" {
		t.Errorf("cleared overlay must not apply, got %q", got)
	}
}
