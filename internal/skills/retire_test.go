package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var day0 = time.Date(2026, 11, 25, 10, 0, 0, 0, time.Local)

func saveSkillAt(t *testing.T, root, rel, body string, edited time.Time) string {
	t.Helper()
	dir := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "SKILL.md")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, edited, edited); err != nil {
		t.Fatal(err)
	}
	return dir
}

func reviewLoader(t *testing.T) (*Loader, string) {
	t.Helper()
	ws := t.TempDir()
	l := NewLoader(ws)
	l.SetUsageFile(filepath.Join(t.TempDir(), "usage.json"))
	return l, ws
}

func TestOnlyWorkspaceSkillsAreCounted(t *testing.T) {
	l, ws := reviewLoader(t)
	saveSkillAt(t, ws, "skills/weekly", "# weekly\n\n每周五整理周报的做法，先看本周记录再写。\n", day0)
	l.Reload()

	l.RecordUse("skill:weekly", day0)
	l.RecordUse("skill:weekly", day0.Add(time.Hour))
	l.RecordUse("skill:office", day0)  // built into the program: not the person's to retire
	l.RecordUse("skill:nothing", day0) // unknown
	got := l.Usage()
	if u := got["skill:weekly"]; u.Count != 2 || u.Last != day0.Add(time.Hour).Unix() {
		t.Fatalf("weekly: %+v", u)
	}
	if _, ok := got["skill:office"]; ok {
		t.Error("a built-in skill must not be counted")
	}
	if _, ok := got["skill:nothing"]; ok {
		t.Error("an unknown skill must not be counted")
	}
	// Without a usage file nothing is written and nothing breaks.
	bare := NewLoader(ws)
	bare.Reload()
	bare.RecordUse("skill:weekly", day0)
	if len(bare.Usage()) != 0 {
		t.Error("no usage file, no counting")
	}
}

func TestReviewCallsAnIdleSkillDormantAndSparesNewOnes(t *testing.T) {
	l, ws := reviewLoader(t)
	old := day0.AddDate(0, 0, -200)
	saveSkillAt(t, ws, "skills/forgotten", "# forgotten\n\n半年前存的做法，后来没再用过。\n", old)
	saveSkillAt(t, ws, "skills/fresh", "# fresh\n\n昨天刚存的做法，还没来得及用。\n", day0.AddDate(0, 0, -1))
	saveSkillAt(t, ws, "skills/loved", "# loved\n\n很久以前存的，但一直在用。\n", old)
	l.Reload()
	l.RecordUse("skill:loved", day0.AddDate(0, 0, -3))

	got := l.Review(day0, 0)
	if len(got) != 3 {
		t.Fatalf("only the workspace's own skills are reviewed, got %+v", got)
	}
	by := map[string]Review{}
	for _, r := range got {
		by[r.Name] = r
	}
	if r := by["forgotten"]; !r.Dormant || r.IdleDays < 199 || r.Uses != 0 {
		t.Errorf("forgotten: %+v", r)
	}
	if r := by["fresh"]; r.Dormant || r.IdleDays != 1 {
		t.Errorf("a skill saved yesterday is not dormant: %+v", r)
	}
	if r := by["loved"]; r.Dormant || r.IdleDays != 3 || r.Uses != 1 {
		t.Errorf("a recently used skill is measured from its last use, not its age: %+v", r)
	}
	if got[0].Name != "forgotten" {
		t.Errorf("the longest idle comes first, got %s", got[0].Name)
	}
	if again := l.Review(day0, 400); again[0].Dormant {
		t.Error("a longer threshold must spare it")
	}
	// The boundary: a skill idle exactly the threshold is dormant, one day short of it is not.
	for _, r := range l.Review(day0, 1) {
		if r.Name == "fresh" && !r.Dormant {
			t.Error("idle 1 day with a 1-day threshold is dormant")
		}
	}
	for _, r := range l.Review(day0, 2) {
		if r.Name == "fresh" && r.Dormant {
			t.Error("idle 1 day with a 2-day threshold is not dormant")
		}
	}
}

func TestRetireMovesASkillAwayAndRestoreBringsItBack(t *testing.T) {
	l, ws := reviewLoader(t)
	dir := saveSkillAt(t, ws, "skills/old-report", "# old-report\n\n旧周报的做法。\n", day0.AddDate(0, 0, -90))
	saveSkillAt(t, ws, "skills/keep", "# keep\n\n还在用的做法。\n", day0)
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("资料"), 0o644); err != nil {
		t.Fatal(err)
	}
	l.Reload()

	to, err := l.Retire("skill:old-report", day0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(filepath.ToSlash(to), "skills/.retired/old-report-20261125") {
		t.Fatalf("retired to %s", to)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the skill folder must have moved")
	}
	if b, err := os.ReadFile(filepath.Join(to, "notes.txt")); err != nil || string(b) != "资料" {
		t.Errorf("the whole folder moves, resources included: %v %q", err, b)
	}
	// The loader no longer reads it, nor does a fresh scan find it under the retired folder.
	if _, ok := l.Get("skill:old-report"); ok {
		t.Error("a retired skill must not load")
	}
	if _, ok := byID(NewLoader(ws).Reload())["skill:old-report"]; ok {
		t.Error("a fresh loader must skip skills/.retired")
	}
	if _, ok := l.Get("skill:keep"); !ok {
		t.Error("other skills stay")
	}
	if names := l.Retired(); len(names) != 1 || names[0] != "old-report-20261125" {
		t.Fatalf("retired list: %v", names)
	}

	back, err := l.Restore("old-report")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(back) != "old-report" {
		t.Fatalf("restored to %s", back)
	}
	if s, ok := l.Get("skill:old-report"); !ok || !strings.Contains(s.Content, "旧周报") {
		t.Fatalf("restored skill: %+v %v", s, ok)
	}
	if len(l.Retired()) != 0 {
		t.Errorf("nothing is left in the retired folder: %v", l.Retired())
	}
}

func TestRetireRefusesWhatIsNotTheWorkspacesOrDoesNotExist(t *testing.T) {
	l, ws := reviewLoader(t)
	saveSkillAt(t, ws, "skills/mine", "# mine\n\n我的做法。\n", day0)
	l.Reload()
	for _, name := range []string{"office", "skill:document-qa", "no-such-skill", ""} {
		if _, err := l.Retire(name, day0); err == nil {
			t.Errorf("retiring %q should fail", name)
		}
	}
	if _, err := l.Restore("never-retired"); err == nil {
		t.Error("restoring what was never retired should fail")
	}
	if _, err := l.Restore(""); err == nil {
		t.Error("restore needs a name")
	}
	if _, ok := l.Get("skill:mine"); !ok {
		t.Error("a refused retirement must change nothing")
	}
}

func TestRetiringTwiceInADayKeepsBothAndRestoreTakesTheNewest(t *testing.T) {
	l, ws := reviewLoader(t)
	for i, body := range []string{"第一版", "第二版"} {
		saveSkillAt(t, ws, "skills/draft", "# draft\n\n"+body+"的做法。\n", day0)
		l.Reload()
		if _, err := l.Retire("draft", day0); err != nil {
			t.Fatalf("retire %d: %v", i, err)
		}
		// Retirement time is what "newest" means; make the two folders' times unambiguous.
		folder := []string{"draft-20261125", "draft-20261125-2"}[i]
		when := day0.Add(time.Duration(i) * time.Hour)
		if err := os.Chtimes(filepath.Join(ws, "skills", ".retired", folder), when, when); err != nil {
			t.Fatalf("the second retirement of a day must get its own folder (%s): %v", folder, err)
		}
	}
	if names := l.Retired(); len(names) != 2 || names[0] != "draft-20261125-2" {
		t.Fatalf("both retirements are kept, newest first: %v", names)
	}
	if _, err := l.Restore("draft"); err != nil {
		t.Fatal(err)
	}
	if s, ok := l.Get("skill:draft"); !ok || !strings.Contains(s.Content, "第二版") {
		t.Fatalf("the newest retirement is the one restored: %+v %v", s, ok)
	}
	// With "draft" back in place, restoring the older copy must refuse rather than overwrite.
	if _, err := l.Restore("draft"); err == nil {
		t.Error("restoring over an existing skill must be refused")
	}
	if s, _ := l.Get("skill:draft"); !strings.Contains(s.Content, "第二版") {
		t.Errorf("a refused restore must leave the restored skill as it was: %q", s.Content)
	}
	if names := l.Retired(); len(names) != 1 || names[0] != "draft-20261125" {
		t.Errorf("the older copy stays retired: %v", names)
	}
}

func TestRetiredBaseName(t *testing.T) {
	for in, want := range map[string]string{
		"old-report-20261125":        "old-report",
		"old-report-20261125-2":      "old-report",
		"report-20260101-20261125":   "report-20260101",
		"report-20260101-20261125-3": "report-20260101",
		"plain":                      "plain",
		"周报做法-20261125":              "周报做法",
	} {
		if got := retiredBaseName(in); got != want {
			t.Errorf("retiredBaseName(%q) = %q, want %q", in, got, want)
		}
	}
}
