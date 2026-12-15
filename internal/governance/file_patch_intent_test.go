package governance

import (
	"context"

	"agentgo/internal/coderuntime"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestFilePatchIntentIsCanonicalAndStable(t *testing.T) {
	args := `{"files":[{"file_path":"b.go","edits":[{"old_string":"old\n","new_string":"new\n"}]},{"file_path":"a.go","edits":[{"old_string":"x","new_string":"y\nz"}]}]}`
	one := filePatchIntent("code_multi_file_edit", args)
	two := filePatchIntent("multi_file_edit", args)
	if one == nil || two == nil {
		t.Fatal("multi_file_edit should produce a patch intent")
	}
	if one.Hash != two.Hash {
		t.Fatalf("prefixed and bare tool names should share the canonical hash: %s vs %s", one.Hash, two.Hash)
	}
	if len(one.Files) != 2 || one.Files[0] != "a.go" || one.Files[1] != "b.go" {
		t.Fatalf("files should be sorted for review: %#v", one.Files)
	}
	if one.Edits != 2 || one.Added != 3 || one.Removed != 2 {
		t.Fatalf("unexpected patch statistics: %+v", one)
	}
	if !strings.Contains(one.Summary, "2 files") || !strings.Contains(one.Summary, "+3/-2") {
		t.Fatalf("summary should be compact and human-readable: %q", one.Summary)
	}
	meta := patchIntentMetadata(one)
	if meta["patch_hash"] != one.Hash || meta["patch_summary"] != one.Summary {
		t.Fatalf("metadata incomplete: %#v", meta)
	}
}

func TestFilePatchIntentCoversSingleFileToolsAndIgnoresDynamicRename(t *testing.T) {
	write := filePatchIntent("code_write", `{"file_path":"a.txt","content":"one\ntwo\n"}`)
	if write == nil || write.Kind != "write" || write.Added != 2 || write.Removed != 0 {
		t.Fatalf("write intent: %+v", write)
	}
	edit := filePatchIntent("edit", `{"file_path":"a.txt","old_string":"one","new_string":"three"}`)
	if edit == nil || edit.Edits != 1 || edit.Added != 1 || edit.Removed != 1 {
		t.Fatalf("edit intent: %+v", edit)
	}
	if filePatchIntent("lsp_rename", `{"file_path":"a.go","symbol":"x","new_name":"y"}`) != nil {
		t.Fatal("lsp_rename has no trustworthy pre-execution patch because the language server computes it")
	}
}

func TestApprovalAndAuditCarryTheSamePatchHash(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	args := `{"files":[{"file_path":"a.go","edits":[{"old_string":"old","new_string":"new"}]}]}`
	ctx := WithCallID(WithSessionID(context.Background(), "s-patch"), "call-patch")
	mw := NewGovernanceMiddleware(q, Policy{WorkspaceRoot: t.TempDir(), ToolRiskLevels: map[string]RiskLevel{"code_multi_file_edit": RiskHigh}})
	ran := false
	_, _ = mw.InvokeWithPolicy(ctx, "code_multi_file_edit", args, func(context.Context, string) (string, error) {
		ran = true
		return "done", nil
	})
	if ran {
		t.Fatal("high-risk file edit ran before approval")
	}
	pending, err := q.ListPending(ctx, nil)
	if err != nil || len(pending) != 1 {
		t.Fatalf("expected one pending approval: %v %#v", err, pending)
	}
	meta := pending[0].Metadata
	hash, _ := meta["patch_hash"].(string)
	if len(hash) != 64 {
		t.Fatalf("approval metadata lacks patch hash: %#v", meta)
	}
	if summary, _ := meta["patch_summary"].(string); summary == "" {
		t.Fatalf("approval metadata lacks patch summary: %#v", meta)
	}
	if !strings.Contains(pending[0].Prompt, "Patch: ") || !strings.Contains(pending[0].Prompt, hash[:12]) {
		t.Fatalf("approval prompt does not expose the patch summary/hash: %q", pending[0].Prompt)
	}
	audit, err := q.QueryAudit(ctx, "s-patch")
	if err != nil || len(audit) == 0 {
		t.Fatalf("expected approval audit: %v %#v", err, audit)
	}
	found := false
	for _, row := range audit {
		if row.Action == "approval_create" && row.PolicySnapshot["patch_hash"] == hash {
			found = true
		}
	}
	if !found {
		t.Fatalf("audit does not carry approval patch hash %s: %#v", hash, audit)
	}
}

func TestPatchHashesAwaitingVerificationFollowsSuccessfulWritesOnly(t *testing.T) {
	mk := func(action, tool, result, args, hash string) AuditEntry {
		snap := map[string]string{"execution_id": "exec", "patch_hash": hash}
		if tool == "code_verify" {
			snap["verification_exit_code"] = "0"
		}
		return AuditEntry{Action: action, ToolName: tool, Result: result, Arguments: args, PolicySnapshot: snap}
	}
	writeArgs := `{"file_path":"a","content":"x"}`
	dryArgs := `{"file_path":"a","content":"x","dry_run":true}`
	chronological := []AuditEntry{
		mk("approval_create", "code_write", "interrupted", writeArgs, "created-only"),
		mk("approval_approve", "code_write", "success", writeArgs, "h1"),
		mk("tool_invoke", "code_verify", "success", `{"kind":"test"}`, ""),
		mk("tool_invoke", "code_write", "error: boom", writeArgs, "failed"),
		mk("tool_invoke", "code_write", "success", dryArgs, "dry"),
		mk("approval_approve", "code_edit", "success", `{"file_path":"a","old_string":"x","new_string":"y"}`, "h2"),
		mk("approval_remembered", "code_edit", "success", `{"file_path":"b","old_string":"x","new_string":"y"}`, "h3"),
		mk("approval_approve", "code_edit", "success", `{"file_path":"c","old_string":"x","new_string":"y"}`, "h2"),
	}
	rows := make([]AuditEntry, 0, len(chronological))
	for i := len(chronological) - 1; i >= 0; i-- {
		rows = append(rows, chronological[i])
	}
	got := patchHashesAwaitingVerification(rows, "exec")
	if len(got) != 2 || got[0] != "h2" || got[1] != "h3" {
		t.Fatalf("unexpected pending patch hashes: %#v", got)
	}
	if got := patchHashesAwaitingVerification(rows, "other-exec"); len(got) != 0 {
		t.Fatalf("execution boundary leaked hashes: %#v", got)
	}
}

func TestPatchHashesAwaitingVerificationIgnoresFailedVerification(t *testing.T) {
	write := AuditEntry{Action: "tool_invoke", ToolName: "code_write", Result: "success", Arguments: `{"file_path":"a","content":"x"}`, PolicySnapshot: map[string]string{
		"execution_id": "exec", "patch_hash": "h1",
	}}
	failedVerify := AuditEntry{Action: "tool_invoke", ToolName: "code_verify", Result: "success", Arguments: `{"kind":"test"}`, PolicySnapshot: map[string]string{
		"execution_id": "exec", "verification_exit_code": "1",
	}}
	passedVerify := failedVerify
	passedVerify.PolicySnapshot = map[string]string{"execution_id": "exec", "verification_exit_code": "0"}
	// QueryAudit returns newest first: failed verification, then the write.
	rows := []AuditEntry{failedVerify, write}
	if got := patchHashesAwaitingVerification(rows, "exec"); len(got) != 1 || got[0] != "h1" {
		t.Fatalf("a nonzero verification exit code must not settle the patch: %#v", got)
	}
	rows = []AuditEntry{passedVerify, write}
	if got := patchHashesAwaitingVerification(rows, "exec"); len(got) != 0 {
		t.Fatalf("a zero verification exit code should settle the patch: %#v", got)
	}
}

func TestCodeVerifyAuditRecordsCommandExitCode(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	ctx := WithCallID(WithSessionID(context.Background(), "s-verify"), "call-verify")
	mw := NewGovernanceMiddleware(q, Policy{WorkspaceRoot: t.TempDir()})
	mw.recordAudit(ctx, "tool_invoke", "code_verify", `{"kind":"test"}`, "success", "HIGH", "test", `{"command":"go test ./x","exit_code":1}`)
	audit, err := q.QueryAudit(ctx, "s-verify")
	if err != nil || len(audit) == 0 {
		t.Fatalf("expected verification audit: %v %#v", err, audit)
	}
	if got := audit[0].PolicySnapshot["verification_exit_code"]; got != "1" {
		t.Fatalf("verification exit code was not preserved: %q snapshot=%#v", got, audit[0].PolicySnapshot)
	}
}

func TestLSPRenameExecutionPatchAuditIsPostExecutionAndDryRunAware(t *testing.T) {
	output := "Applied structured edits to 2 files in one transaction: a.go, b.go.\n\nPatch audit: {\"kind\":\"lsp_rename\",\"dry_run\":false,\"files\":[\"a.go\",\"b.go\"],\"hash\":\"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\",\"added\":3,\"removed\":3,\"edits\":3,\"ranges\":3,\"summary\":\"2 files, 3 edits, +3/-3 lines\"}"
	meta := executionPatchMetadata("code_lsp_rename", "success", output)
	if meta == nil {
		t.Fatal("successful lsp_rename output should expose a post-execution patch audit")
	}
	if meta["patch_hash"] != "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" {
		t.Fatalf("wrong post-execution hash: %#v", meta)
	}
	if meta["patch_source"] != "post_execution" || meta["patch_dry_run"] != "false" || meta["patch_ranges"] != "3" {
		t.Fatalf("post-execution provenance metadata incomplete: %#v", meta)
	}
	if meta["patch_file_list"] == "" || meta["patch_summary"] == "" {
		t.Fatalf("files and summary should be preserved: %#v", meta)
	}
	if got := executionPatchMetadata("code_lsp_rename", "error: boom", output); got != nil {
		t.Fatalf("failed executions must not persist a patch: %#v", got)
	}
	if got := executionPatchMetadata("code_lsp_rename", "success", "The language-server rename was not safe to apply"); got != nil {
		t.Fatalf("refused renames must not persist a patch: %#v", got)
	}
}

func TestPatchHashesAwaitingVerificationIgnoresLSPRenameDryRunAudit(t *testing.T) {
	real := AuditEntry{Action: "approval_approve", ToolName: "code_lsp_rename", Result: "success", Arguments: `{"symbol":"x","new_name":"y","dry_run":false}`, PolicySnapshot: map[string]string{
		"execution_id": "exec", "patch_hash": "real", "patch_dry_run": "false",
	}}
	dry := AuditEntry{Action: "approval_approve", ToolName: "code_lsp_rename", Result: "success", Arguments: `{"symbol":"x","new_name":"y"}`, PolicySnapshot: map[string]string{
		"execution_id": "exec", "patch_hash": "dry", "patch_dry_run": "true",
	}}
	// QueryAudit order is newest first: real execution, then the earlier dry run.
	if got := patchHashesAwaitingVerification([]AuditEntry{real, dry}, "exec"); len(got) != 1 || got[0] != "real" {
		t.Fatalf("dry-run rename audits must not require verification: %#v", got)
	}
}

func TestCodeVerifyApprovalPathSettlesPatchesOnlyOnZeroExit(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	root := t.TempDir()
	ctx := WithExecution(WithSessionID(context.Background(), "s-verify-e2e"))
	execID := executionID(ctx, root)
	mw := NewGovernanceMiddleware(q, Policy{WorkspaceRoot: root})

	writeArgs := `{"file_path":"a.go","content":"package a\n"}`
	writeIntent := filePatchIntent("code_write", writeArgs)
	if writeIntent == nil {
		t.Fatal("test setup lacks a write patch intent")
	}
	mw.recordAudit(ctx, "approval_approve", "code_write", writeArgs, "success", "HIGH", "seed successful write")

	exitCode := 1
	endpoint := func(context.Context, string) (string, error) {
		return fmt.Sprintf(`{"command":"go test ./...","exit_code":%d}`, exitCode), nil
	}
	args := `{"kind":"test","command":"go test ./..."}`
	if _, err := mw.InvokeWithPolicy(ctx, "code_verify", args, endpoint); err == nil {
		t.Fatal("code_verify should stop for approval before executing project commands")
	}
	pending, err := q.ListPending(ctx, nil)
	if err != nil || len(pending) != 1 {
		t.Fatalf("expected one verification approval: %v %#v", err, pending)
	}
	if err := q.Resolve(ctx, pending[0].ID, true, "run tests", "tester", &ResumePayload{Approved: true}); err != nil {
		t.Fatal(err)
	}
	out, err := mw.InvokeWithPolicy(ctx, "code_verify", args, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"exit_code":1`) {
		t.Fatalf("endpoint output not observed: %q", out)
	}
	rows, err := q.QueryAudit(ctx, "s-verify-e2e")
	if err != nil {
		t.Fatal(err)
	}
	if got := patchHashesAwaitingVerification(rows, execID); len(got) != 1 || got[0] != writeIntent.Hash {
		t.Fatalf("failed verification must leave the write patch pending: %#v rows=%#v", got, rows)
	}
	foundExit := false
	for _, row := range rows {
		if row.ToolName == "code_verify" && row.PolicySnapshot["verification_exit_code"] == "1" && row.PolicySnapshot["covered_patch_count"] == "1" {
			foundExit = true
		}
	}
	if !foundExit {
		t.Fatalf("approval-path verification audit lacks exit code and covered patch evidence: %#v", rows)
	}

	// A later approved verification of the same command may pass; only that
	// zero exit code settles the earlier write patch.
	exitCode = 0
	if _, err := mw.InvokeWithPolicy(ctx, "code_verify", args, endpoint); err == nil {
		t.Fatal("the second verification should require its own approval")
	}
	pending, err = q.ListPending(ctx, nil)
	if err != nil || len(pending) != 1 {
		t.Fatalf("expected second verification approval: %v %#v", err, pending)
	}
	if err := q.Resolve(ctx, pending[0].ID, true, "run tests", "tester", &ResumePayload{Approved: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := mw.InvokeWithPolicy(ctx, "code_verify", args, endpoint); err != nil {
		t.Fatal(err)
	}
	rows, err = q.QueryAudit(ctx, "s-verify-e2e")
	if err != nil {
		t.Fatal(err)
	}
	if got := patchHashesAwaitingVerification(rows, execID); len(got) != 0 {
		t.Fatalf("passing verification should settle the write patch: %#v", got)
	}
}

func TestCheckpointPatchAuditAndJournalVerificationJoin(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	root := t.TempDir()
	ctx := coderuntime.WithCheckpointID(WithSessionID(context.Background(), "s-checkpoint-patch"), "cp-test")
	mw := NewGovernanceMiddleware(q, Policy{WorkspaceRoot: root})

	writeArgs := `{"file_path":"a.txt","content":"one\n"}`
	intent := filePatchIntent("code_write", writeArgs)
	if intent == nil {
		t.Fatal("test setup lacks a write patch intent")
	}
	journal := coderuntime.OpenJournal(root)
	journal.RecordWithMetadata("s-checkpoint-patch", "write-call", "write", filepath.Join(root, "a.txt"), nil, false, []byte("one\n"), coderuntime.ChangeMetadata{PatchHash: intent.Hash, CheckpointID: "cp-test"})

	mw.recordAudit(ctx, "approval_approve", "code_write", writeArgs, "success", "HIGH", "seed write")
	mw.recordAudit(ctx, "tool_invoke", "code_verify", `{"kind":"test"}`, "success", "HIGH", "verify", `{"command":"go test ./...","exit_code":0}`)

	rows, err := q.QueryAudit(ctx, "s-checkpoint-patch")
	if err != nil {
		t.Fatal(err)
	}
	joined := false
	for _, row := range rows {
		if row.Action == "approval_approve" && row.PolicySnapshot["patch_hash"] == intent.Hash && row.PolicySnapshot["checkpoint_id"] == "cp-test" {
			joined = true
		}
	}
	if !joined {
		t.Fatalf("approval audit does not join patch hash to checkpoint: %#v", rows)
	}
	cs := journal.List("s-checkpoint-patch")
	if len(cs) != 1 || !cs[0].Verified {
		t.Fatalf("zero-exit verification did not mark the journaled patch verified: %+v", cs)
	}
}
