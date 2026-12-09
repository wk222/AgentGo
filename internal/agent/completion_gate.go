package agent

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/cloudwego/eino/schema"

	"agentgo/internal/sessions"
)

// The completion gate looks at a reply that is about to end the turn and asks whether the evidence in the turn
// supports ending it. It exists because of what the live runs of the hardest task showed: a model ran the tests,
// saw its own patch fail them, and stopped anyway, and in two runs it said it had hit a rate limit when no tool
// result had said anything of the kind. Nothing in the runtime reacted to either.
//
// It reads messages only. It makes no model call and runs no command, so it costs nothing when nothing is wrong,
// and what it reports is always a quotation of something the turn itself contains.

type gateKind string

const (
	gateFailingTest      gateKind = "failing_test"
	gateUnsupportedBlock gateKind = "unsupported_block"
	gateSelfAdmitted     gateKind = "self_admitted_unfinished"
)

type gateEvidence struct {
	Kind   gateKind
	Detail string // a quotation: the command and exit code, or the words of the reply
	CallID string // the tool call the evidence is about, when there is one
}

var (
	// A command that builds or tests a project. Only these are read for an exit code.
	checkCommandRe = regexp.MustCompile(`(?i)\b(go\s+(test|build|vet)|npm\s+(run\s+)?(test|build)|pnpm\s+(run\s+)?(test|build)|yarn\s+(test|build)|pytest|python3?\s+-m\s+(pytest|unittest)|cargo\s+(test|build|check)|dotnet\s+(test|build)|mvn\s+(test|verify)|gradlew?\s+(test|build)|make\s+test|tsc\b)`)

	// The reply says it is stopped by a limit on the service or the tools.
	blockClaimRe = regexp.MustCompile(`(?i)(速率(限制|上限)|限流|请求过于频繁|配额|rate[\s-]?limit|too many requests|quota)`)
	// A tool result that would make that claim true.
	blockSupportRe = regexp.MustCompile(`(?i)(rate[\s-]?limit|too many requests|http 429|status(\s+code)?:?\s*429|quota|限流|速率限制|请求过于频繁)`)

	// The reply admits that something it was asked to do is not done.
	unfinishedRe = regexp.MustCompile(`(?i)(未修复|尚未修复|没有修复|没能(修复|完成)|未完成|尚未完成|还没(有)?(修|完成|做)|待(修复|处理|完成)|可能不完整|修复不完整|无法(继续|完成)|not (yet )?(fixed|finished|implemented|done)|remaining (issues|failures|bugs)|still (fails?|failing|broken))`)
)

// editTools are the tools that change a file. A test run before the last of them says nothing about the file now.
var editTools = map[string]bool{
	"code_edit": true, "code_multiedit": true, "code_write": true,
	"edit": true, "multiedit": true, "write": true,
}

// checkCompletion returns the first thing in the turn that argues against ending it, or nil. msgs is the
// conversation without the reply; reply is the message that would end the turn.
func checkCompletion(msgs []*schema.Message, reply *schema.Message) *gateEvidence {
	if reply == nil || len(reply.ToolCalls) > 0 || strings.TrimSpace(reply.Content) == "" {
		return nil
	}
	turn := msgsOfThisTurn(msgs)
	edited, lastTest, supported := scanTurn(turn)
	if lastTest != nil && lastTest.exit != 0 && !lastTest.editedSince {
		return &gateEvidence{Kind: gateFailingTest, CallID: lastTest.callID,
			Detail: fmt.Sprintf("%s exited with code %d", gateClip(lastTest.command, 200), lastTest.exit)}
	}
	if m := blockClaimRe.FindString(reply.Content); m != "" && !supported {
		return &gateEvidence{Kind: gateUnsupportedBlock, Detail: gateClip(gateAround(reply.Content, m, 120), 300)}
	}
	if m := unfinishedRe.FindString(reply.Content); m != "" && edited {
		return &gateEvidence{Kind: gateSelfAdmitted, Detail: gateClip(gateAround(reply.Content, m, 120), 300)}
	}
	return nil
}

// msgsOfThisTurn is everything after the last message the user wrote. Runtime notices and context notes sent in
// the user's role do not start a turn.
func msgsOfThisTurn(msgs []*schema.Message) []*schema.Message {
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m == nil || m.Role != schema.User || sessions.IsContextMessage(m) || strings.HasPrefix(m.Content, "[Runtime notice") {
			continue
		}
		return msgs[i+1:]
	}
	return msgs
}

type testRun struct {
	callID, command string
	exit            int
	editedSince     bool
}

// scanTurn reports whether any file was changed, the last build/test command with its exit code, and whether any
// tool result mentions a limit on the service.
func scanTurn(turn []*schema.Message) (edited bool, lastTest *testRun, supported bool) {
	calls := map[string]schema.ToolCall{}
	for _, m := range turn {
		if m == nil {
			continue
		}
		switch m.Role {
		case schema.Assistant:
			for _, c := range m.ToolCalls {
				calls[c.ID] = c
			}
		case schema.Tool:
			call, known := calls[m.ToolCallID]
			if known && call.Function.Name == runtimeCheckTool {
				continue // the gate's own notice talks about rate limits; it is not a report of one
			}
			if blockSupportRe.MatchString(m.Content) {
				supported = true
			}
			if !known {
				continue
			}
			name := call.Function.Name
			if editTools[name] && !strings.HasPrefix(strings.TrimSpace(m.Content), "ERROR") {
				edited = true
				if lastTest != nil {
					lastTest.editedSince = true
				}
			}
			if name == "execute_bash" {
				if cmd := bashCommand(call.Function.Arguments); checkCommandRe.MatchString(cmd) {
					if code, ok := bashExitCode(m.Content); ok {
						lastTest = &testRun{callID: call.ID, command: cmd, exit: code}
					}
				}
			}
			if name == "code_verify" {
				if cmd, code, ok := verificationRun(m.Content); ok {
					lastTest = &testRun{callID: call.ID, command: cmd, exit: code}
				}
			}
		}
	}
	return edited, lastTest, supported
}

func verificationRun(result string) (command string, exit int, ok bool) {
	var r struct {
		Command  string `json:"command"`
		ExitCode *int   `json:"exit_code"`
	}
	if json.Unmarshal([]byte(result), &r) != nil || r.ExitCode == nil {
		return "", 0, false
	}
	return r.Command, *r.ExitCode, true
}

func bashCommand(argsJSON string) string {
	var a struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal([]byte(argsJSON), &a)
	return a.Command
}

func bashExitCode(result string) (int, bool) {
	var r struct {
		ExitCode *int `json:"exit_code"`
	}
	if json.Unmarshal([]byte(result), &r) != nil || r.ExitCode == nil {
		return 0, false
	}
	return *r.ExitCode, true
}

// around returns the text near the first occurrence of needle, cut at most radius characters either side.
func gateAround(text, needle string, radius int) string {
	i := strings.Index(text, needle)
	if i < 0 {
		return text
	}
	r := []rune(text)
	start := len([]rune(text[:i]))
	end := start + len([]rune(needle))
	lo, hi := max(0, start-radius), min(len(r), end+radius)
	return strings.TrimSpace(string(r[lo:hi]))
}

func gateClip(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}
