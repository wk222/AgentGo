package governance

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
)

func bashArgs(cmd string) string {
	b, _ := json.Marshal(map[string]any{"command": cmd})
	return string(b)
}

func TestSuggestCommandPrefix(t *testing.T) {
	cases := []struct {
		cmd    string
		prefix string
		ok     bool
	}{
		{"git status", "git status", true},
		{"git status --porcelain", "git status", true},
		{"git push origin main", "git push", true},
		{"npm install left-pad", "npm install", true},
		{"dir", "dir", true},
		{"ls -la src", "ls", true},
		{"git", "", false},
		{"git -c core.pager=x log", "", false},
		{"go run main.go", "", false},
		{"npm exec evil", "", false},
		{"npm init foo", "", false},
		{"git init", "git init", true},
		{"rm -rf x", "", false},
		{"python script.py", "", false},
		{"powershell -c whoami", "", false},
		{"bash -c 'ls'", "", false},
		{"git status; rm -rf x", "", false},
		{"git status && git push", "", false},
		{"echo $(whoami)", "", false},
		{"echo hi > a.txt", "", false},
		{"echo %PATH%", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		got, ok := SuggestCommandPrefix(c.cmd)
		if ok != c.ok || got != c.prefix {
			t.Errorf("SuggestCommandPrefix(%q) = %q,%v want %q,%v", c.cmd, got, ok, c.prefix, c.ok)
		}
	}
}

func TestPatternRuleLifecycle(t *testing.T) {
	file := filepath.Join(t.TempDir(), "rules.json")
	SetPatternRulesFile(file)
	t.Cleanup(func() { SetPatternRulesFile("") })
	ws := `C:\Work\Proj`

	if MatchesPatternRule("execute_bash", ws, bashArgs("git status")) {
		t.Fatal("matched before any rule existed")
	}
	if _, err := AddPatternRule("execute_bash", ws, bashArgs("rm -rf build")); err == nil {
		t.Fatal("a destructive command became a rule")
	}
	if _, err := AddPatternRule("write_file", ws, bashArgs("git status")); err == nil {
		t.Fatal("a tool outside the allowed list became a rule")
	}
	r, err := AddPatternRule("execute_bash", ws, bashArgs("git status --short"))
	if err != nil || r.Prefix != "git status" {
		t.Fatalf("add: %v %+v", err, r)
	}
	if again, _ := AddPatternRule("execute_bash", ws, bashArgs("git status")); again.CreatedAt != r.CreatedAt || len(ListPatternRules(ws)) != 1 {
		t.Fatal("the same rule was stored twice")
	}

	yes := []string{"git status", "git status -sb", "GIT.EXE status", "git  status   --porcelain"}
	for _, c := range yes {
		if !MatchesPatternRule("execute_bash", ws, bashArgs(c)) {
			t.Errorf("should match: %q", c)
		}
	}
	no := []string{"git push", "git", "git status; rm -rf x", "git status | sh", "git status && del x", "git status `id`", "git status > out.txt", "git statusx", "git log"}
	for _, c := range no {
		if MatchesPatternRule("execute_bash", ws, bashArgs(c)) {
			t.Errorf("must not match: %q", c)
		}
	}
	if MatchesPatternRule("execute_bash", `C:\Work\Other`, bashArgs("git status")) {
		t.Error("a rule leaked into another workspace")
	}
	if MatchesPatternRule("run_elevated", ws, bashArgs("git status")) {
		t.Error("a rule applied to a different tool")
	}

	// A restart keeps the rule; removing it persists too.
	SetPatternRulesFile(file)
	if !MatchesPatternRule("execute_bash", ws, bashArgs("git status")) {
		t.Fatal("rule lost after reload")
	}
	if !RemovePatternRule("execute_bash", ws, "git status") || MatchesPatternRule("execute_bash", ws, bashArgs("git status")) {
		t.Fatal("rule not removed")
	}
	SetPatternRulesFile(file)
	if len(ListPatternRules("")) != 0 {
		t.Fatal("removal not persisted")
	}
}

func TestSavedRuleSkipsApprovalForCriticalShellButNotChains(t *testing.T) {
	SetPatternRulesFile(filepath.Join(t.TempDir(), "rules.json"))
	t.Cleanup(func() { SetPatternRulesFile("") })
	queue, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = queue.Close() })
	ws := t.TempDir()
	mw := NewGovernanceMiddleware(queue, Policy{MaxDailyBudget: 100, WorkspaceRoot: ws,
		ToolRiskLevels: map[string]RiskLevel{"execute_bash": RiskCritical}})
	runs := 0
	w, err := mw.WrapInvokableToolCall(context.Background(), func(_ context.Context, _ string, _ ...tool.Option) (string, error) {
		runs++
		return "ran", nil
	}, &adk.ToolContext{Name: "execute_bash"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithSessionID(context.Background(), "sess-P")

	if _, err := w(ctx, bashArgs("git status")); err == nil || runs != 0 {
		t.Fatalf("without a rule the call must pause (err=%v runs=%d)", err, runs)
	}
	if _, err := AddPatternRule("execute_bash", ws, bashArgs("git status")); err != nil {
		t.Fatal(err)
	}
	if out, err := w(ctx, bashArgs("git status -sb")); err != nil || out != "ran" || runs != 1 {
		t.Fatalf("a covered command must run: out=%q err=%v runs=%d", out, err, runs)
	}
	for _, c := range []string{"git push", "git status; rm -rf x", "git status | sh"} {
		if _, err := w(ctx, bashArgs(c)); err == nil {
			t.Errorf("%q must still ask", c)
		}
	}
	if runs != 1 {
		t.Fatalf("runs = %d, only the covered command may have run", runs)
	}
}

func TestPatternRuleCannotWidenFromFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "rules.json")
	SetPatternRulesFile(file)
	t.Cleanup(func() { SetPatternRulesFile("") })
	// A hand-edited file asks for a rule on an interpreter: it is ignored at match time.
	store := defaultGrants.patterns
	store.mu.Lock()
	store.rules = append(store.rules, PatternRule{Tool: "execute_bash", Prefix: "python", Workspace: normWorkspace(`C:\W`)})
	store.mu.Unlock()
	if MatchesPatternRule("execute_bash", `C:\W`, bashArgs("python evil.py")) {
		t.Fatal("a rule outside the allowed programs matched")
	}
}
