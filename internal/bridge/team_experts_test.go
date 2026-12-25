package bridge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"agentgo/internal/agent"
)

type memberGoldenCase struct {
	Name   string `json:"name"`
	Member struct {
		Name         string `json:"name"`
		Role         string `json:"role"`
		SystemPrompt string `json:"system_prompt"`
	} `json:"member"`
	Brief     string                `json:"brief"`
	Note      string                `json:"note"`
	Knowledge []agent.KnowledgeItem `json:"knowledge"`
	Want      string                `json:"want"`
}

// The page's model writes the golden file (UPDATE_GOLDEN=1 in team-model.test.cjs); the backend must produce the same text.
func TestMemberExpertMarkdownMatchesThePage(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "member_expert_golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Cases []memberGoldenCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Cases) < 6 {
		t.Fatalf("golden has %d cases", len(g.Cases))
	}
	for _, c := range g.Cases {
		got := memberExpertMarkdown(agent.SubagentDef{Name: c.Member.Name, Role: c.Member.Role, SystemPrompt: c.Member.SystemPrompt}, c.Brief, c.Note, c.Knowledge)
		if got != c.Want {
			t.Errorf("%s: backend and page disagree\n--- page (%d bytes)\n%.600s\n--- backend (%d bytes)\n%.600s", c.Name, len(c.Want), c.Want, len(got), got)
		}
	}
}

func TestMemberExpertID(t *testing.T) {
	cases := map[string]string{
		"ext-sample-patrol-reviewer": "team-m-ext-sample-patrol-reviewer",
		"sub_931b54bf":                "team-m-sub-931b54bf",
		"___":                         "team-m-x",
	}
	for in, want := range cases {
		if got := memberExpertID(in); got != want {
			t.Errorf("memberExpertID(%q) = %q, want %q", in, got, want)
		}
	}
	long := memberExpertID("ext-sample-patrol-a-very-long-member-name-that-goes-on-and-on")
	if len(long) > 48 {
		t.Errorf("%q is %d long, the engine takes 48", long, len(long))
	}
}

func TestWriteTeamExpertFileSkipsUnchangedAndRefusesBad(t *testing.T) {
	dir := t.TempDir()
	text := memberExpertMarkdown(agent.SubagentDef{Name: "甲", Role: "查数", SystemPrompt: "你是甲，负责查数，只读不发。"}, "", "", nil)
	id := memberExpertID("sub_a")
	if _, changed, err := writeTeamExpertFile(dir, id, text); err != nil || !changed {
		t.Fatalf("first write: changed=%v err=%v", changed, err)
	}
	if _, changed, err := writeTeamExpertFile(dir, id, text); err != nil || changed {
		t.Fatalf("same text written again: changed=%v err=%v", changed, err)
	}
	if _, _, err := writeTeamExpertFile(dir, id, "没有 front matter"); err == nil {
		t.Fatal("a file the engine cannot load was written")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, id+".md")); string(got) != text {
		t.Fatal("a refused write replaced the good file")
	}
}
