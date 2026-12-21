package bridge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentgo/internal/agent"
)

type managerGoldenCase struct {
	Name  string `json:"name"`
	Style struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Rules string `json:"rules"`
	} `json:"style"`
	Roster []struct {
		Name string `json:"name"`
		Role string `json:"role"`
	} `json:"roster"`
	Brief string `json:"brief"`
	Notes []struct {
		Name string `json:"name"`
		Note string `json:"note"`
	} `json:"notes"`
	Knowledge []agent.KnowledgeItem `json:"knowledge"`
	Want      string                `json:"want"`
}

func (c managerGoldenCase) render() string {
	var roster []rosterEntry
	for _, r := range c.Roster {
		roster = append(roster, rosterEntry{r.Name, r.Role})
	}
	var notes []rosterNote
	for _, n := range c.Notes {
		notes = append(notes, rosterNote{n.Name, n.Note})
	}
	return managerExpertMarkdown(teamStyle{c.Style.ID, c.Style.Name, c.Style.Rules}, roster, c.Brief, notes, c.Knowledge)
}

func loadManagerGolden(t *testing.T) []managerGoldenCase {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "manager_expert_golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Cases []managerGoldenCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Cases) < 6 {
		t.Fatalf("golden has %d cases", len(g.Cases))
	}
	return g.Cases
}

// The page's model writes the golden file (UPDATE_GOLDEN=1 in team-model.test.cjs); the backend must produce the same text.
func TestManagerExpertMarkdownMatchesThePage(t *testing.T) {
	for _, c := range loadManagerGolden(t) {
		if got := c.render(); got != c.Want {
			i := 0
			for i < len(got) && i < len(c.Want) && got[i] == c.Want[i] {
				i++
			}
			from := max(0, i-60)
			t.Errorf("%s: backend and page disagree at byte %d (page %d bytes, backend %d bytes)\npage:    %q\nbackend: %q",
				c.Name, i, len(c.Want), len(got), c.Want[from:min(len(c.Want), i+80)], got[from:min(len(got), i+80)])
		}
	}
}

// A custom style is not known to the backend; its name and words are read back from the file the page wrote.
func TestCustomStyleIsReadBackFromTheFile(t *testing.T) {
	for _, c := range loadManagerGolden(t) {
		if c.Style.ID != "custom-x" {
			continue
		}
		got, err := styleOfProfile("custom-x", c.Want)
		if err != nil {
			t.Fatal(err)
		}
		if got.Name != c.Style.Name || got.Rules != strings.TrimSpace(c.Style.Rules) {
			t.Errorf("read back %+v, page wrote %+v", got, c.Style)
		}
		return
	}
	t.Fatal("the golden file has no custom style case")
}

func TestBuiltinAndMissingStyles(t *testing.T) {
	for _, s := range builtinTeamStyles {
		if got, err := styleOfProfile(s.ID, ""); err != nil || got.Rules != s.Rules {
			t.Errorf("builtin %s: %v", s.ID, err)
		}
	}
	if got, _ := styleOfProfile("", ""); got.ID != "steady" {
		t.Errorf("no style falls back to %q", got.ID)
	}
	if _, err := styleOfProfile("custom-gone", ""); err == nil {
		t.Error("a custom style with no file to read it from was invented")
	}
}

func TestSyncTeamManagerWritesOnceAndKeepsTheFileLoadable(t *testing.T) {
	dir := t.TempDir()
	profile := &agent.TeamProfile{StyleID: "steady", MemberIDs: []string{"sub_a", "sub_gone"}, Brief: "项目背景", MemberNotes: map[string]string{"sub_a": "只读"}}
	defs := []agent.SubagentDef{{ID: "sub_a", Name: "甲", Role: "查数", SystemPrompt: "你是甲，负责查数。"}}
	if changed, err := syncTeamManager(dir, profile, defs); err != nil || !changed {
		t.Fatalf("first sync: changed=%v err=%v", changed, err)
	}
	if changed, err := syncTeamManager(dir, profile, defs); err != nil || changed {
		t.Fatalf("second sync: changed=%v err=%v", changed, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, TeamManagerID+".md"))
	if s := string(b); !strings.Contains(s, "- 甲：查数") || strings.Contains(s, "sub_gone") || !strings.Contains(s, "- 甲：只读") {
		t.Errorf("roster or notes wrong:\n%s", s)
	}
	profile.StyleID = "custom-gone"
	os.Remove(filepath.Join(dir, TeamManagerID+".md"))
	if _, err := syncTeamManager(dir, profile, defs); err == nil {
		t.Error("an unreadable custom style was written over")
	}
}
