package proactive

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

const (
	openLoopsStart = "<!-- agentgo:open-loops:start -->"
	openLoopsEnd   = "<!-- agentgo:open-loops:end -->"
	maxOpenLoops   = 20
)

// OpenLoop is an unresolved user commitment or deferred follow-up extracted from a conversation.
type OpenLoop struct {
	Key     string `json:"key"`
	Summary string `json:"summary"`
	DueHint string `json:"due_hint,omitempty"`
}

var enDueRe = regexp.MustCompile(`(?i)\b(tomorrow|next week|later today|this afternoon|tonight|remember to|remind me to|follow up|todo:|by monday|by tuesday|by wednesday|by thursday|by friday)\b`)

var zhDueCues = []struct {
	cue  string
	hint string
}{
	{"提醒我", "提醒"},
	{"别忘了", "备忘"},
	{"待会", "稍后"},
	{"稍后", "稍后"},
	{"回头", "稍后"},
	{"晚点", "稍后"},
	{"明天", "明天"},
	{"后天", "后天"},
	{"下周", "下周"},
	{"本周", "本周"},
	{"周一", "周一"},
	{"周二", "周二"},
	{"周三", "周三"},
	{"周四", "周四"},
	{"周五", "周五"},
	{"周六", "周六"},
	{"周日", "周日"},
	{"周天", "周日"},
	{"跑完后", "等待完成"},
	{"完成后", "等待完成"},
	{"测完", "等待完成"},
	{"todo", "TODO"},
}

var zhActionVerbs = []string{
	"看", "查", "发", "写", "改", "修", "补", "测", "跑", "核对", "汇总", "整理",
	"生成", "提交", "部署", "检查", "跟进", "确认", "同步", "评审", "对比",
}

// ExtractOpenLoops extracts conservative, high-signal deferred follow-ups from userText
// (and explicit TODO/next-step markers if any). It skips pure questions unless explicitly
// asking for a reminder ("提醒我" / "remind me").
func ExtractOpenLoops(userText, _ string) []OpenLoop {
	userText = strings.TrimSpace(userText)
	if userText == "" {
		return nil
	}
	clauses := splitClauses(userText)
	seen := make(map[string]bool)
	out := make([]OpenLoop, 0, 3)

	for _, raw := range clauses {
		clause := strings.TrimSpace(raw)
		if runeLen(clause) < 5 || runeLen(clause) > 160 {
			continue
		}
		lower := strings.ToLower(clause)
		isQuestion := strings.HasSuffix(clause, "?") || strings.HasSuffix(clause, "？")
		explicitRemind := strings.Contains(clause, "提醒我") || strings.Contains(lower, "remind me")
		if isQuestion && !explicitRemind {
			continue
		}

		dueHint := matchDueHint(clause, lower)
		if dueHint == "" {
			continue
		}
		if !explicitRemind && !hasActionSignal(clause, lower) {
			continue
		}

		summary := cleanLoopSummary(clause)
		if runeLen(summary) < 4 {
			continue
		}
		key := openLoopKey(summary)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, OpenLoop{Key: key, Summary: summary, DueHint: dueHint})
		if len(out) >= 3 {
			break
		}
	}
	return out
}

func splitClauses(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, ". ", "\n")
	if strings.HasSuffix(s, ".") {
		s = strings.TrimSuffix(s, ".")
	}
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '\n' || r == '。' || r == '；' || r == ';' || r == '!' || r == '！'
	})
	return parts
}

func matchDueHint(clause, lower string) string {
	for _, item := range zhDueCues {
		if strings.Contains(lower, item.cue) {
			return item.hint
		}
	}
	if m := enDueRe.FindString(clause); m != "" {
		return strings.ToLower(strings.TrimSuffix(m, ":"))
	}
	return ""
}

func hasActionSignal(clause, lower string) bool {
	if strings.Contains(lower, "todo") || strings.Contains(lower, "follow up") || strings.Contains(lower, "remember to") {
		return true
	}
	for _, v := range zhActionVerbs {
		if strings.Contains(clause, v) {
			return true
		}
	}
	// English imperatives alongside a time hint.
	for _, w := range []string{"check ", "review ", "send ", "write ", "fix ", "run ", "test ", "update ", "deploy ", "verify ", "summarize "} {
		if strings.Contains(lower, w) {
			return true
		}
	}
	return false
}

func cleanLoopSummary(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, "-*•[]() 0123456789.")
	s = strings.Join(strings.Fields(s), " ")
	rs := []rune(s)
	if len(rs) > 120 {
		return string(rs[:119]) + "…"
	}
	return s
}

func openLoopKey(summary string) string {
	norm := strings.ToLower(strings.Join(strings.Fields(summary), " "))
	sum := sha256.Sum256([]byte("loop:" + norm))
	return "loop-" + hex.EncodeToString(sum[:])[:12]
}

func runeLen(s string) int {
	return len([]rune(s))
}

// FormatGoalMarkdown merges newly detected open loops into GOAL.md while preserving
// all manually written content outside the managed comment block.
func FormatGoalMarkdown(existing string, loops []OpenLoop) string {
	existing = strings.ReplaceAll(existing, "\r\n", "\n")
	if strings.TrimSpace(existing) == "当前没有待办事项" {
		existing = ""
	}

	prefix, oldBlock, suffix := splitManagedBlock(existing)
	items := parseManagedItems(oldBlock)

	seen := make(map[string]bool, len(items))
	for _, it := range items {
		seen[openLoopKey(it)] = true
	}
	for _, l := range loops {
		line := formatLoopBullet(l)
		k := openLoopKey(line)
		if seen[k] {
			continue
		}
		// Also dedupe against summary-only key.
		if seen[l.Key] {
			continue
		}
		seen[k] = true
		seen[l.Key] = true
		items = append(items, line)
	}
	if len(items) > maxOpenLoops {
		items = items[len(items)-maxOpenLoops:]
	}

	var block strings.Builder
	if len(items) > 0 {
		block.WriteString(openLoopsStart)
		block.WriteString("\n## 自动提取待跟进事项\n")
		for _, it := range items {
			block.WriteString("- [ ] ")
			block.WriteString(it)
			block.WriteString("\n")
		}
		block.WriteString(openLoopsEnd)
	}

	return joinGoalParts(prefix, block.String(), suffix)
}

// ParseGoalBullets extracts unchecked open-loop items from GOAL.md (both manual bullets
// and managed open-loop items) so UIs can show active tracked commitments.
func ParseGoalBullets(goal string) []string {
	goal = strings.ReplaceAll(goal, "\r\n", "\n")
	var out []string
	seen := make(map[string]bool)
	for _, raw := range strings.Split(goal, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "<!--") {
			continue
		}
		if strings.HasPrefix(line, "- [x]") || strings.HasPrefix(line, "- [X]") {
			continue
		}
		for _, pfx := range []string{"- [ ] ", "- ", "* "} {
			if strings.HasPrefix(line, pfx) {
				line = strings.TrimSpace(strings.TrimPrefix(line, pfx))
				break
			}
		}
		if line == "" || line == "当前没有待办事项" || seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, line)
	}
	return out
}

func formatLoopBullet(l OpenLoop) string {
	s := strings.TrimSpace(l.Summary)
	if l.DueHint != "" && !strings.Contains(s, "["+l.DueHint+"]") {
		return "[" + l.DueHint + "] " + s
	}
	return s
}

func splitManagedBlock(s string) (prefix, block, suffix string) {
	i := strings.Index(s, openLoopsStart)
	if i < 0 {
		return strings.TrimSpace(s), "", ""
	}
	j := strings.Index(s[i:], openLoopsEnd)
	if j < 0 {
		return strings.TrimSpace(s[:i]), "", ""
	}
	endIdx := i + j + len(openLoopsEnd)
	return strings.TrimSpace(s[:i]), s[i:endIdx], strings.TrimSpace(s[endIdx:])
}

func parseManagedItems(block string) []string {
	if strings.TrimSpace(block) == "" {
		return nil
	}
	var out []string
	for _, raw := range strings.Split(block, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "<!--") || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "- [x]") || strings.HasPrefix(line, "- [X]") {
			continue
		}
		line = strings.TrimPrefix(line, "- [ ] ")
		line = strings.TrimPrefix(line, "- ")
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func joinGoalParts(prefix, block, suffix string) string {
	var parts []string
	for _, p := range []string{prefix, block, suffix} {
		if strings.TrimSpace(p) != "" {
			parts = append(parts, strings.TrimSpace(p))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "\n\n") + "\n"
}
