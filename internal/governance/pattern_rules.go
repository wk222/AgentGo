package governance

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Saved "allow this kind of command" rules: a tool plus a command prefix, bound to a workspace and kept in a
// file, so the same routine command (git status, npm install, dir) stops asking after the user said so once.
//
// This is deliberately narrower than "always allow the shell". A rule only ever covers:
//   - execute_bash, matched on the first words of the command (the prefix) and nothing else;
//   - the workspace it was created in;
//   - commands made of plain words. Anything that can chain, redirect, substitute or expand (; & | < > ` $ ( ) ^ %
//     and line breaks) never matches a rule, so "git status; rm -rf x" asks even under a "git status" rule;
//   - a short list of ordinary tools. Interpreters, shells, remote-access and destructive programs cannot be made
//     into rules at all, and neither can subcommands that run arbitrary code (go run, npm exec, ...).
//
// Unlike remembered approvals (in memory, per session) these survive a restart; the user can list and remove them.

// PatternRule is one saved rule.
type PatternRule struct {
	Tool      string `json:"tool"`
	Prefix    string `json:"prefix"`
	Workspace string `json:"workspace"`
	CreatedAt string `json:"created_at"`
}

// patternTools are the tools a pattern rule may cover, with the argument field the pattern is matched on.
var patternTools = map[string]string{"execute_bash": "command"}

// safeFirstWords are the programs a rule may cover. 'needsSub' ones must also name a subcommand, because the
// program alone covers far too much (git, npm, ...).
var safeFirstWords = map[string]bool{
	"git": true, "npm": true, "pnpm": true, "yarn": true, "cargo": true, "go": true, "dotnet": true,
	"dir": true, "ls": true, "pwd": true, "echo": true, "cat": true, "type": true, "where": true, "which": true,
	"tree": true, "wc": true, "head": true, "tail": true, "grep": true, "findstr": true, "rg": true,
	"diff": true, "date": true, "hostname": true, "whoami": true,
}

var needsSub = map[string]bool{"git": true, "npm": true, "pnpm": true, "yarn": true, "cargo": true, "go": true, "dotnet": true}

// codeRunningSub are subcommands that execute arbitrary code or downloaded programs; a rule must not cover them.
var codeRunningSub = map[string]bool{
	"run": true, "exec": true, "x": true, "dlx": true, "create": true,
}

const shellControlChars = ";&|<>`$()^%\n\r"

func commandTokens(command string) []string { return strings.Fields(command) }

func plainCommand(command string) bool {
	return strings.TrimSpace(command) != "" && !strings.ContainsAny(command, shellControlChars)
}

func firstWord(tok string) string {
	tok = strings.ToLower(strings.TrimSpace(tok))
	tok = strings.TrimSuffix(tok, ".exe")
	return tok
}

// SuggestCommandPrefix returns the prefix a "same kind of command" rule would cover, or false when the command
// is not one a rule may cover (the caller then offers "just this once").
func SuggestCommandPrefix(command string) (string, bool) {
	if !plainCommand(command) {
		return "", false
	}
	toks := commandTokens(command)
	first := firstWord(toks[0])
	if !safeFirstWords[first] {
		return "", false
	}
	if needsSub[first] {
		if len(toks) < 2 || strings.HasPrefix(toks[1], "-") {
			return "", false
		}
		sub := strings.ToLower(toks[1])
		if codeRunningSub[sub] || (sub == "init" && first != "git") {
			return "", false
		}
		return first + " " + toks[1], true
	}
	return first, true
}

func promptCommand(argumentsJSON string) string {
	var args map[string]any
	if json.Unmarshal([]byte(argumentsJSON), &args) != nil {
		return ""
	}
	s, _ := args[patternTools["execute_bash"]].(string)
	return s
}

// commandMatchesPrefix reports whether a plain command starts with the rule's words.
func commandMatchesPrefix(command, prefix string) bool {
	if !plainCommand(command) {
		return false
	}
	toks, want := commandTokens(command), commandTokens(prefix)
	if len(want) == 0 || len(toks) < len(want) {
		return false
	}
	if firstWord(toks[0]) != firstWord(want[0]) {
		return false
	}
	for i := 1; i < len(want); i++ {
		if !strings.EqualFold(toks[i], want[i]) {
			return false
		}
	}
	return true
}

type patternStore struct {
	mu    sync.Mutex
	path  string
	rules []PatternRule
}

func normWorkspace(ws string) string {
	ws = strings.TrimSpace(ws)
	if ws == "" {
		return ""
	}
	return strings.ToLower(filepath.Clean(ws))
}

// SetPatternRulesFile points the process-wide store at its file and loads what is
// there. An empty path keeps rules in memory only. An owner uses Grants.SetPatternRulesFile.
func SetPatternRulesFile(path string) { defaultGrants.SetPatternRulesFile(path) }

func (s *patternStore) setFile(path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.path = path
	s.rules = nil
	if path == "" {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var f struct {
		Rules []PatternRule `json:"rules"`
	}
	if json.Unmarshal(b, &f) == nil {
		s.rules = f.Rules
	}
}

func (s *patternStore) saveLocked() error {
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(struct {
		Rules []PatternRule `json:"rules"`
	}{s.rules}, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// AddPatternRule saves a rule for the kind of call this is. It refuses calls a rule may not cover.
func AddPatternRule(toolName, workspace, argumentsJSON string) (PatternRule, error) {
	return defaultGrants.AddPatternRule(toolName, workspace, argumentsJSON)
}

func (s *patternStore) add(toolName, workspace, argumentsJSON string) (PatternRule, error) {
	if _, ok := patternTools[toolName]; !ok {
		return PatternRule{}, fmt.Errorf("%s cannot be allowed by pattern", toolName)
	}
	ws := normWorkspace(workspace)
	if ws == "" {
		return PatternRule{}, fmt.Errorf("a rule needs a workspace")
	}
	prefix, ok := SuggestCommandPrefix(promptCommand(argumentsJSON))
	if !ok {
		return PatternRule{}, fmt.Errorf("this command is not one a rule may cover")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.rules {
		if r.Tool == toolName && r.Workspace == ws && strings.EqualFold(r.Prefix, prefix) {
			return r, nil
		}
	}
	r := PatternRule{Tool: toolName, Prefix: prefix, Workspace: ws, CreatedAt: time.Now().Format(time.RFC3339)}
	s.rules = append(s.rules, r)
	if err := s.saveLocked(); err != nil {
		s.rules = s.rules[:len(s.rules)-1]
		return PatternRule{}, err
	}
	return r, nil
}

// MatchesPatternRule reports whether a saved rule covers this call in this workspace.
func MatchesPatternRule(toolName, workspace, argumentsJSON string) bool {
	return defaultGrants.MatchesPatternRule(toolName, workspace, argumentsJSON)
}

func (s *patternStore) matches(toolName, workspace, argumentsJSON string) bool {
	if _, ok := patternTools[toolName]; !ok {
		return false
	}
	ws := normWorkspace(workspace)
	if ws == "" {
		return false
	}
	command := promptCommand(argumentsJSON)
	if !plainCommand(command) {
		return false
	}
	// A rule never outlives the list of programs it may cover: an old file cannot widen what is allowed.
	if _, ok := SuggestCommandPrefix(command); !ok {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.rules {
		if r.Tool == toolName && r.Workspace == ws && commandMatchesPrefix(command, r.Prefix) {
			return true
		}
	}
	return false
}

// ListPatternRules returns the saved rules; a non-empty workspace limits them to that workspace.
func ListPatternRules(workspace string) []PatternRule {
	return defaultGrants.ListPatternRules(workspace)
}

func (s *patternStore) list(workspace string) []PatternRule {
	ws := normWorkspace(workspace)
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []PatternRule{}
	for _, r := range s.rules {
		if ws == "" || r.Workspace == ws {
			out = append(out, r)
		}
	}
	return out
}

// RemovePatternRule deletes one saved rule.
func RemovePatternRule(toolName, workspace, prefix string) bool {
	return defaultGrants.RemovePatternRule(toolName, workspace, prefix)
}

func (s *patternStore) remove(toolName, workspace, prefix string) bool {
	ws := normWorkspace(workspace)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, r := range s.rules {
		if r.Tool == toolName && r.Workspace == ws && strings.EqualFold(r.Prefix, prefix) {
			old := s.rules
			s.rules = append(append([]PatternRule{}, old[:i]...), old[i+1:]...)
			if err := s.saveLocked(); err != nil {
				s.rules = old
				return false
			}
			return true
		}
	}
	return false
}
