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
	gateFailingTest       gateKind = "failing_test"
	gateUnverifiedChanges gateKind = "unverified_changes"
	gateUnreviewedChanges gateKind = "unreviewed_changes"
	gateUnsupportedBlock  gateKind = "unsupported_block"
	gateSelfAdmitted      gateKind = "self_admitted_unfinished"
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
	"code_edit": true, "code_multiedit": true, "code_multi_file_edit": true, "code_apply_patch": true, "code_write": true,
	"edit": true, "multiedit": true, "multi_file_edit": true, "apply_patch": true, "write": true,
	"code_revert_file_changes": true, "revert_file_changes": true,
	"lsp_rename": true, "lsp_replace_symbol": true,
}

// reviewTools are the structured ways to inspect what the run changed before ending it.
var reviewTools = map[string]bool{
	"code_file_changes": true, "file_changes": true, "git_diff": true,
}

var bashDiffReviewRe = regexp.MustCompile(`(?i)\bgit\s+diff\b`)

// checkCompletion returns the first thing in the turn that argues against ending it, or nil. msgs is the
// conversation without the reply; reply is the message that would end the turn.
func checkCompletion(msgs []*schema.Message, reply *schema.Message) *gateEvidence {
	if reply == nil || len(reply.ToolCalls) > 0 || strings.TrimSpace(reply.Content) == "" {
		return nil
	}
	turn := msgsOfThisTurn(msgs)
	scan := scanTurn(turn)
	lastTest := scan.lastTest
	if lastTest != nil && lastTest.exit != 0 && !lastTest.editedSince {
		return &gateEvidence{Kind: gateFailingTest, CallID: lastTest.callID,
			Detail: fmt.Sprintf("%s exited with code %d", gateClip(lastTest.command, 200), lastTest.exit)}
	}
	supported := scan.supported
	edited := scan.edited
	if m := blockClaimRe.FindString(reply.Content); m != "" && !supported {
		return &gateEvidence{Kind: gateUnsupportedBlock, Detail: gateClip(gateAround(reply.Content, m, 120), 300)}
	}
	if m := unfinishedRe.FindString(reply.Content); m != "" && edited {
		return &gateEvidence{Kind: gateSelfAdmitted, Detail: gateClip(gateAround(reply.Content, m, 120), 300)}
	}
	if scan.edited && !scan.verifiedAfterEdit {
		return &gateEvidence{Kind: gateUnverifiedChanges, CallID: scan.lastEditCallID,
			Detail: "files were changed, but no build/test/lint verification ran after the last change"}
	}
	if scan.edited && scan.verifiedAfterEdit && !scan.reviewedAfterEdit {
		return &gateEvidence{Kind: gateUnreviewedChanges, CallID: scan.lastEditCallID,
			Detail: "verified files were changed, but the final change set was not reviewed with file_changes or git diff"}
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

type turnScan struct {
	edited            bool
	lastEditCallID    string
	verifiedAfterEdit bool
	reviewedAfterEdit bool
	lastTest          *testRun
	supported         bool
}

// scanTurn reconstructs the turn's coding loop from tool results: whether files changed,
// whether a verification ran after the last change, whether the final change set was reviewed,
// the last build/test result, and whether any tool result mentions a service limit.
func scanTurn(turn []*schema.Message) turnScan {
	calls := map[string]schema.ToolCall{}
	var out turnScan
	editOrder, verifyOrder, reviewOrder := 0, 0, 0
	order := 0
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
			order++
			call, known := calls[m.ToolCallID]
			if known && call.Function.Name == runtimeCheckTool {
				continue // the gate's own notice talks about rate limits; it is not a report of one
			}
			if blockSupportRe.MatchString(m.Content) {
				out.supported = true
			}
			if !known {
				continue
			}
			name := call.Function.Name
			if editTools[name] && appliesFileChange(name, call.Function.Arguments) && !strings.HasPrefix(strings.TrimSpace(m.Content), "ERROR") {
				out.edited = true
				out.lastEditCallID = call.ID
				editOrder = order
				if out.lastTest != nil {
					out.lastTest.editedSince = true
				}
			}
			if reviewTools[name] && !strings.HasPrefix(strings.TrimSpace(m.Content), "ERROR") {
				reviewOrder = order
			}
			if name == "execute_bash" {
				cmd := bashCommand(call.Function.Arguments)
				if bashDiffReviewRe.MatchString(cmd) {
					if code, ok := bashExitCode(m.Content); !ok || code == 0 {
						reviewOrder = order
					}
				}
				if checkCommandRe.MatchString(cmd) {
					if code, ok := bashExitCode(m.Content); ok {
						out.lastTest = &testRun{callID: call.ID, command: cmd, exit: code}
						if code == 0 {
							verifyOrder = order
						}
					}
				}
			}
			if name == "code_verify" {
				if cmd, code, ok := verificationRun(m.Content); ok {
					out.lastTest = &testRun{callID: call.ID, command: cmd, exit: code}
					if code == 0 {
						verifyOrder = order
					}
				}
			}
		}
	}
	out.verifiedAfterEdit = editOrder > 0 && verifyOrder > editOrder
	out.reviewedAfterEdit = editOrder > 0 && verifyOrder > editOrder && reviewOrder > verifyOrder
	return out
}

// appliesFileChange separates real writes from previews. Most file tools write
// unless dry_run is true; lsp_rename is deliberately the reverse and writes
// only when dry_run is explicitly false.
func appliesFileChange(name, argsJSON string) bool {
	var a struct {
		DryRun *bool `json:"dry_run"`
	}
	_ = json.Unmarshal([]byte(argsJSON), &a)
	if name == "lsp_rename" || name == "lsp_replace_symbol" {
		return a.DryRun != nil && !*a.DryRun
	}
	return a.DryRun == nil || *a.DryRun == false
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
