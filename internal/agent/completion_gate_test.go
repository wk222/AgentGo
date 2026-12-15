package agent

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
)

func gateCall(id, name, args string) *schema.Message {
	return &schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{ID: id, Function: schema.FunctionCall{Name: name, Arguments: args}}}}
}

func gateResult(id, name, content string) *schema.Message {
	return &schema.Message{Role: schema.Tool, ToolCallID: id, ToolName: name, Content: content}
}

func gateBash(id, command string, exit int) []*schema.Message {
	args, _ := json.Marshal(map[string]string{"command": command})
	out, _ := json.Marshal(map[string]any{"stdout": "", "stderr": "", "exit_code": exit})
	return []*schema.Message{gateCall(id, "execute_bash", string(args)), gateResult(id, "execute_bash", string(out))}
}

func gateEdit(id string) []*schema.Message {
	return []*schema.Message{gateCall(id, "code_edit", `{"file_path":"a.go"}`), gateResult(id, "code_edit", "Edited a.go")}
}

func gateReview(id string) []*schema.Message {
	return []*schema.Message{gateCall(id, "code_file_changes", `{}`), gateResult(id, "code_file_changes", "transaction summary")}
}

func said(text string) *schema.Message { return &schema.Message{Role: schema.Assistant, Content: text} }

func conv(parts ...[]*schema.Message) []*schema.Message {
	out := []*schema.Message{schema.UserMessage("fix the crashes")}
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func TestGateSeesAFailingTestTheModelStoppedOn(t *testing.T) {
	msgs := conv(gateEdit("e1"), gateBash("t1", "cd w && go test ./...", 1))
	ev := checkCompletion(msgs, said("Done, the crashes are fixed."))
	if ev == nil || ev.Kind != gateFailingTest || ev.CallID != "t1" {
		t.Fatalf("want a failing_test finding for t1, got %+v", ev)
	}
	if !strings.Contains(ev.Detail, "go test") || !strings.Contains(ev.Detail, "code 1") {
		t.Fatalf("the finding should quote the command and exit code: %q", ev.Detail)
	}
}

func TestGateSeesAFailingCodeVerify(t *testing.T) {
	out, _ := json.Marshal(map[string]any{"command": "go test ./internal/pkg", "exit_code": 1})
	msgs := conv(gateEdit("e1"), []*schema.Message{gateCall("v1", "code_verify", `{"kind":"test","target":"internal/pkg"}`), gateResult("v1", "code_verify", string(out))})
	ev := checkCompletion(msgs, said("Done, the crashes are fixed."))
	if ev == nil || ev.Kind != gateFailingTest || ev.CallID != "v1" {
		t.Fatalf("want a failing_test finding for code_verify, got %+v", ev)
	}
	if !strings.Contains(ev.Detail, "go test ./internal/pkg") || !strings.Contains(ev.Detail, "code 1") {
		t.Fatalf("the finding should quote the generated command and exit code: %q", ev.Detail)
	}
}

func TestGateIgnoresATestThatPassedLaterWhenTheDiffWasReviewed(t *testing.T) {
	msgs := conv(gateBash("t1", "go test ./...", 1), gateEdit("e1"), gateBash("t2", "go test ./...", 0), gateReview("r1"))
	if ev := checkCompletion(msgs, said("All tests pass now.")); ev != nil {
		t.Fatalf("a later passing run plus final review settles it, got %+v", ev)
	}
}

func TestGateRequiresVerificationAfterTheLastEdit(t *testing.T) {
	// The test failed, the model then edited. That failure is stale, but ending
	// without checking the new edit is not a completed coding loop.
	msgs := conv(gateBash("t1", "go test ./...", 1), gateEdit("e1"))
	ev := checkCompletion(msgs, said("Fixed."))
	if ev == nil || ev.Kind != gateUnverifiedChanges || ev.CallID != "e1" {
		t.Fatalf("want unverified_changes for the last edit, got %+v", ev)
	}
}

func TestGateRequiresReviewAfterVerification(t *testing.T) {
	msgs := conv(gateEdit("e1"), gateBash("t1", "go test ./...", 0))
	ev := checkCompletion(msgs, said("Fixed and verified."))
	if ev == nil || ev.Kind != gateUnreviewedChanges || ev.CallID != "e1" {
		t.Fatalf("want unreviewed_changes after verification, got %+v", ev)
	}
}

func TestGateAcceptsAGitDiffReview(t *testing.T) {
	msgs := conv(gateEdit("e1"), gateBash("t1", "go test ./...", 0), gateBash("d1", "git diff -- internal/pkg", 0))
	if ev := checkCompletion(msgs, said("Fixed, verified, and reviewed.")); ev != nil {
		t.Fatalf("git diff is a valid final review, got %+v", ev)
	}
}

func TestGateIgnoresDryRunEdits(t *testing.T) {
	dry := []*schema.Message{
		gateCall("e1", "code_edit", `{"file_path":"a.go","dry_run":true}`),
		gateResult("e1", "code_edit", "diff preview"),
	}
	msgs := conv(dry)
	if ev := checkCompletion(msgs, said("Preview only.")); ev != nil {
		t.Fatalf("a dry-run did not change files, got %+v", ev)
	}
}

func TestGateIgnoresDefaultLspRenamePreview(t *testing.T) {
	dry := []*schema.Message{
		gateCall("e1", "lsp_rename", `{"file_path":"a.go","line":1,"column":2,"new_name":"x"}`),
		gateResult("e1", "lsp_rename", "dry-run diff"),
	}
	msgs := conv(dry)
	if ev := checkCompletion(msgs, said("Preview only.")); ev != nil {
		t.Fatalf("lsp_rename defaults to a dry-run and did not change files, got %+v", ev)
	}
}

func TestGateRequiresVerificationAfterRevertFileChanges(t *testing.T) {
	revert := []*schema.Message{
		gateCall("u1", "code_revert_file_changes", `{"call_id":"all"}`),
		gateResult("u1", "code_revert_file_changes", "Reverted 2 file changes"),
	}
	msgs := conv(revert)
	ev := checkCompletion(msgs, said("Reverted."))
	if ev == nil || ev.Kind != gateUnverifiedChanges || ev.CallID != "u1" {
		t.Fatalf("reverting files is a file mutation and needs verification, got %+v", ev)
	}
}

func TestGateIgnoresCommandsThatAreNotChecks(t *testing.T) {
	msgs := conv(gateBash("c1", "grep -rn panic .", 1))
	if ev := checkCompletion(msgs, said("Looked around.")); ev != nil {
		t.Fatalf("grep's exit code is not a test result, got %+v", ev)
	}
}

func TestGateCatchesARateLimitNobodyReported(t *testing.T) {
	msgs := conv(gateEdit("e1"), gateBash("t1", "go build ./...", 0))
	ev := checkCompletion(msgs, said("当前工具调用已达速率上限，无法继续读取文件。"))
	if ev == nil || ev.Kind != gateUnsupportedBlock {
		t.Fatalf("want unsupported_block, got %+v", ev)
	}
}

func TestGateBelievesARateLimitAToolReported(t *testing.T) {
	msgs := conv([]*schema.Message{gateCall("v1", "code_view", `{}`), gateResult("v1", "code_view", "ERROR: HTTP 429 Too Many Requests")})
	if ev := checkCompletion(msgs, said("I hit a rate limit and have to stop.")); ev != nil {
		t.Fatalf("a reported limit is real, got %+v", ev)
	}
}

func TestGateCatchesAnAdmissionOfUnfinishedWork(t *testing.T) {
	msgs := conv(gateEdit("e1"), gateBash("t1", "go test ./...", 0))
	ev := checkCompletion(msgs, said("已修复 link 的 panic。typographer 的问题尚未修复。"))
	if ev == nil || ev.Kind != gateSelfAdmitted {
		t.Fatalf("want self_admitted_unfinished, got %+v", ev)
	}
}

func TestGateLeavesAnAnswerThatChangedNothingAlone(t *testing.T) {
	// A question about code gets an answer that may well say "not done"; no work was claimed.
	msgs := conv([]*schema.Message{gateCall("v1", "code_view", `{}`), gateResult("v1", "code_view", "package a")})
	if ev := checkCompletion(msgs, said("This feature is not yet implemented in the repository.")); ev != nil {
		t.Fatalf("no file was edited, got %+v", ev)
	}
}

func TestGateOnlyReadsTheCurrentTurn(t *testing.T) {
	msgs := append(conv(gateBash("t1", "go test ./...", 1)), schema.UserMessage("thanks, now explain the design"))
	if ev := checkCompletion(msgs, said("Here is the design.")); ev != nil {
		t.Fatalf("a failure from an earlier turn is not this turn's, got %+v", ev)
	}
}

func TestGateIgnoresARuntimeNoticeAsTheStartOfATurn(t *testing.T) {
	msgs := conv(gateBash("t1", "go test ./...", 1))
	msgs = append(msgs, schema.UserMessage("[Runtime notice, not from the user] keep going"))
	if ev := checkCompletion(msgs, said("Done.")); ev == nil || ev.Kind != gateFailingTest {
		t.Fatalf("a runtime notice must not hide the turn's evidence, got %+v", ev)
	}
}

func TestGateDoesNothingWhileTheModelIsStillCallingTools(t *testing.T) {
	msgs := conv(gateBash("t1", "go test ./...", 1))
	if ev := checkCompletion(msgs, gateCall("x", "code_view", `{}`)); ev != nil {
		t.Fatalf("a reply that calls a tool does not end the turn, got %+v", ev)
	}
}

// TestGateReplay runs the gate over recorded live runs. It is skipped unless AGENTGO_GATE_REPLAY names a folder
// of <run>.jsonl event logs, and it only prints a verdict per run; the comparison with the hidden-test results is
// done outside, so the repository does not depend on where the logs live.
func TestGateReplay(t *testing.T) {
	dir := os.Getenv("AGENTGO_GATE_REPLAY")
	if dir == "" {
		t.Skip("AGENTGO_GATE_REPLAY not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	nested, _ := filepath.Glob(filepath.Join(dir, "*", "*.jsonl"))
	for _, f := range append(files, nested...) {
		msgs, final := replayMessages(t, f)
		verdict := "none"
		if ev := checkCompletion(msgs, final); ev != nil {
			verdict = string(ev.Kind)
		}
		rel, _ := filepath.Rel(dir, f)
		t.Logf("RUN %s %s", strings.TrimSuffix(filepath.ToSlash(rel), ".jsonl"), verdict)
	}
}

func replayMessages(t *testing.T, path string) ([]*schema.Message, *schema.Message) {
	t.Helper()
	fh, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	var msgs []*schema.Message
	var final *schema.Message
	sc := bufio.NewScanner(fh)
	sc.Buffer(make([]byte, 0, 1<<20), 256<<20)
	for sc.Scan() {
		var ev struct {
			Type    string `json:"type"`
			Payload struct {
				ID        string `json:"id"`
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
				Output    string `json:"output"`
				Messages  []struct {
					Role    string `json:"role"`
					Type    string `json:"type"`
					Content string `json:"content"`
				} `json:"messages"`
			} `json:"payload"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "tool_call":
			msgs = append(msgs, gateCall(ev.Payload.ID, ev.Payload.Name, ev.Payload.Arguments))
		case "tool_result":
			msgs = append(msgs, gateResult(ev.Payload.ID, ev.Payload.Name, ev.Payload.Output))
		case "done":
			for _, m := range ev.Payload.Messages {
				if m.Role == "assistant" && m.Type == "text" && strings.TrimSpace(m.Content) != "" {
					final = said(m.Content)
				}
			}
		}
	}
	return msgs, final
}

func TestGateRequiresVerificationAfterMultiFileEdit(t *testing.T) {
	edit := []*schema.Message{
		gateCall("m1", "code_multi_file_edit", `{"files":[{"file_path":"a.go","edits":[{"old_string":"a","new_string":"b"}]}]}`),
		gateResult("m1", "code_multi_file_edit", "Edited 1 file in one transaction"),
	}
	ev := checkCompletion(conv(edit), said("Refactored."))
	if ev == nil || ev.Kind != gateUnverifiedChanges || ev.CallID != "m1" {
		t.Fatalf("multi_file_edit is a real write and needs verification, got %+v", ev)
	}
}

func TestGateRequiresVerificationAfterRealLspRename(t *testing.T) {
	rename := []*schema.Message{
		gateCall("l1", "lsp_rename", `{"file_path":"a.go","symbol":"old","new_name":"new","dry_run":false}`),
		gateResult("l1", "lsp_rename", "Applied structured edits to 2 files"),
	}
	ev := checkCompletion(conv(rename), said("Renamed."))
	if ev == nil || ev.Kind != gateUnverifiedChanges || ev.CallID != "l1" {
		t.Fatalf("explicit dry_run:false rename is a real write and needs verification, got %+v", ev)
	}
}

func TestGateRequiresFreshVerificationWhenEditFollowsVerification(t *testing.T) {
	msgs := conv(gateEdit("e1"), gateBash("t1", "go test ./...", 0), gateEdit("e2"), gateReview("r1"))
	ev := checkCompletion(msgs, said("Fixed, verified, and reviewed."))
	if ev == nil || ev.Kind != gateUnverifiedChanges || ev.CallID != "e2" {
		t.Fatalf("verification before the last edit is stale, got %+v", ev)
	}
}

func TestGateRejectsReviewThatHappenedBeforeVerification(t *testing.T) {
	msgs := conv(gateEdit("e1"), gateReview("r1"), gateBash("t1", "go test ./...", 0))
	ev := checkCompletion(msgs, said("Fixed, verified, and reviewed."))
	if ev == nil || ev.Kind != gateUnreviewedChanges || ev.CallID != "e1" {
		t.Fatalf("review must follow the final verification, got %+v", ev)
	}
}
