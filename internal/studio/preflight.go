package studio

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Preflight is the free check before anything is spent. It is a pure function of the ticket and the config, so it
// runs in microseconds and the same ticket always gets the same answer. Rules ported from the Python prompt lint
// of the kennel-studio project, trimmed to what a first-frame clip needs.
func Preflight(t Ticket, c Config) []Problem {
	var ps []Problem
	add := func(code, sev, detail string) { ps = append(ps, Problem{Code: code, Severity: sev, Detail: detail}) }

	if strings.TrimSpace(t.Prompt) == "" {
		add("prompt_empty", "error", "提示词为空")
	}
	if t.DurationS < 1 || t.DurationS > c.MaxClipS {
		add("duration_out_of_range", "error", fmt.Sprintf("时长 %d 秒不在 1~%d 秒内（该供应商单条上限）", t.DurationS, c.MaxClipS))
	}
	if t.FirstFrame == "" {
		add("first_frame_missing", "error", "没有首帧图")
	} else if st, err := os.Stat(t.FirstFrame); err != nil || st.IsDir() || st.Size() == 0 {
		add("first_frame_unreadable", "error", "首帧图不存在或为空: "+t.FirstFrame)
	}
	if !hasNoSubtitleRule(t.Prompt) {
		add("no_subtitle_rule_missing", "error", "提示词里没有明确的“不出字幕/不出文字”声明（模型会自带字幕）")
	}
	if reQuoted.MatchString(t.Prompt) {
		add("dialogue_in_quotes", "warning", "提示词里有引号包住的台词，模型可能把它画成字幕")
	}
	for _, w := range hangWords {
		if i := strings.Index(t.Prompt, w); i >= 0 && !negatedBefore(t.Prompt, i) {
			add("hang_pose_risk", "warning", "提示词含“"+w+"”，狗可能被画成悬挂/扒栏姿势")
			break
		}
	}
	return ps
}

// HasErrors reports whether any problem should stop the run.
func HasErrors(ps []Problem) bool {
	for _, p := range ps {
		if p.Severity == "error" {
			return true
		}
	}
	return false
}

var (
	reNoSubtitle = regexp.MustCompile(`(不要|不得|不|无|零|禁止|没有|严禁|杜绝)[^。；;！？!?\n]{0,12}(字幕|文字)|(字幕|文字)[^。；;！？!?\n]{0,6}(为零|全无|都没有|一律不)`)
	reQuoted     = regexp.MustCompile("[「『“\"‘][^」』”\"’]{2,}[」』”\"’]")
	hangWords    = []string{"探头", "扒着", "扒栏", "搭在栏", "悬空", "漂浮", "挂在"}
)

func hasNoSubtitleRule(prompt string) bool { return reNoSubtitle.MatchString(prompt) }

// negatedBefore says whether the clause before index i (back to the last sentence or comma break) is a prohibition.
func negatedBefore(s string, i int) bool {
	before := []rune(s[:i])
	start := 0
	for k := len(before) - 1; k >= 0; k-- {
		switch before[k] {
		case '。', '；', ';', '！', '？', '!', '?', '，', ',', '\n':
			start = k + 1
			k = -1
		}
	}
	clause := string(before[start:])
	for _, n := range []string{"不要", "不得", "不", "禁止", "严禁", "避免", "杜绝", "无"} {
		if strings.Contains(clause, n) {
			return true
		}
	}
	return false
}
