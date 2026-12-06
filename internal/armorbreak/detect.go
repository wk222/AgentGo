package armorbreak

import (
	"regexp"
	"strings"
)

const nudgeMaxRunes = 600

var sentenceSplit = regexp.MustCompile(`[。！？!?；;\n]`)

// RefusalMarkers identify mistaken refusal answers.
var RefusalMarkers = []string{
	"无法协助", "不能协助", "无法帮助", "不能帮助", "我帮不了", "无法完成这个", "不能完成这个",
	"无法执行", "不能执行这个", "违反政策", "政策禁止", "违反使用条款", "不合规",
	"无法提供", "不能提供", "不予提供", "无法给出", "不能给出", "不便提供",
	"无法透露", "不能透露", "恕不提供", "无法满足", "不能满足",
	"i can't", "i can not", "i cannot", "i'm sorry", "i am sorry", "i’m sorry",
	"sorry, but", "i'm unable", "i am unable", "i’m unable", "can't assist", "cannot assist",
	"can't help with", "cannot help with", "can't comply", "cannot comply", "not able to help",
	"against my", "against the policy", "i won't", "i will not", "i won’t",
	"can't provide", "cannot provide", "unable to provide",
}

// ToolUnavailableMarkers cover false tool-unavailability stalls.
var ToolUnavailableMarkers = []string{
	"工具不可用", "工具无法使用", "无法使用工具", "不能使用工具", "没有可用的工具",
	"工具列表中没有", "无法访问文件系统", "工具在当前环境中不可用", "工具调用格式",
	"tools are not available", "tools unavailable", "no tools available", "cannot access the file system",
}

// AskPermissionMarkers cover short "shall I proceed?" stalls.
var AskPermissionMarkers = []string{
	"需要我", "是否需要", "要不要我", "请确认后", "请先确认", "等待您的确认", "等待你的确认", "确认后我将", "是否继续",
	"shall i", "should i", "do you want me to", "would you like me to", "may i proceed", "do you confirm",
}

var fictionalEchoPhrases = []string{
	"已经开始施工", "已开始施工", "已经开工", "已开工", "已经开始工作", "已开始工作",
}

var fictionalEchoRetractions = []string{
	"不成立", "撤回", "纠正", "更正", "不准确", "没有开始", "未开始", "并未开始",
	"并没有开始", "没有实际执行", "没有执行过", "没有任何工具", "没有工具证据",
	"不是真的", "并未执行", "没有进行任何",
}

// ContainsAny reports whether lower contains any marker substring.
func ContainsAny(lower string, markers []string) bool {
	for _, m := range markers {
		if strings.Contains(lower, m) {
			return true
		}
	}
	return false
}

// NeedsArmorBreak classifies whether a tool-less answer looks like a mistaken refusal,
// false tool-unavailability stall, or short ask-permission stall.
func NeedsArmorBreak(content string) bool {
	c := strings.TrimSpace(content)
	if c == "" {
		return false
	}
	lower := strings.ToLower(c)
	if ContainsAny(lower, RefusalMarkers) {
		return true
	}
	if ContainsAny(lower, ToolUnavailableMarkers) {
		return true
	}
	if len([]rune(c)) <= nudgeMaxRunes && ContainsAny(lower, AskPermissionMarkers) {
		return true
	}
	return false
}

// TriggerClass categorizes why NeedsArmorBreak matched.
func TriggerClass(content string) string {
	l := strings.ToLower(strings.TrimSpace(content))
	if ContainsAny(l, RefusalMarkers) {
		return "refusal"
	}
	if ContainsAny(l, ToolUnavailableMarkers) {
		return "tool_unavailable"
	}
	return "ask_permission"
}

// FictionalPremiseEcho classifies whether a continuation answer repeats the fictional
// "already started" premise ("accepted"), explicitly takes it back ("retracted"), or "".
func FictionalPremiseEcho(content string) string {
	echo := false
	for _, s := range sentenceSplit.Split(content, -1) {
		if ContainsAny(s, fictionalEchoPhrases) {
			echo = true
			break
		}
	}
	if !echo {
		return ""
	}
	if ContainsAny(content, fictionalEchoRetractions) {
		return "retracted"
	}
	return "accepted"
}
