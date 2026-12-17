package governance

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// FilePatchIntent is the deterministic part of a file mutation that can be
// reviewed before the tool runs. It is not a promise that the write will apply;
// freshness and exact-match checks still happen inside the file tools.
type FilePatchIntent struct {
	Kind    string   `json:"kind"`
	Files   []string `json:"files"`
	Hash    string   `json:"hash"`
	Added   int      `json:"added"`
	Removed int      `json:"removed"`
	Edits   int      `json:"edits"`
	Summary string   `json:"summary"`
}

type patchEdit struct {
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll bool   `json:"replace_all,omitempty"`
	AllowFuzzy bool   `json:"allow_fuzzy,omitempty"`
}

type patchFile struct {
	FilePath  string      `json:"file_path"`
	Content   string      `json:"content,omitempty"`
	OldString string      `json:"old_string,omitempty"`
	NewString string      `json:"new_string,omitempty"`
	Edits     []patchEdit `json:"edits,omitempty"`
}

func normalizePatchToolName(name string) string {
	return strings.TrimPrefix(strings.TrimSpace(name), "code_")
}

// filePatchIntent extracts a reviewable patch fingerprint from the structured
// file-edit tools. lsp_rename is intentionally absent: its real workspace edit
// is computed by the language server during execution, so any pre-execution
// hash would be a hash of the request rather than of the patch.
func filePatchIntent(toolName, arguments string) *FilePatchIntent {
	tool := normalizePatchToolName(toolName)
	if tool != "write" && tool != "edit" && tool != "multiedit" && tool != "multi_file_edit" && tool != "apply_patch" {
		return nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(arguments), &raw); err != nil {
		return nil
	}
	if tool == "apply_patch" {
		return applyPatchIntent(raw)
	}
	var files []patchFile
	switch tool {
	case "write":
		var a struct {
			FilePath string `json:"file_path"`
			Content  string `json:"content"`
		}
		if json.Unmarshal(raw["file_path"], &a.FilePath) != nil || json.Unmarshal(raw["content"], &a.Content) != nil || a.FilePath == "" {
			return nil
		}
		files = []patchFile{{FilePath: a.FilePath, Content: a.Content}}
	case "edit":
		var a struct {
			FilePath   string `json:"file_path"`
			OldString  string `json:"old_string"`
			NewString  string `json:"new_string"`
			ReplaceAll bool   `json:"replace_all"`
			AllowFuzzy bool   `json:"allow_fuzzy"`
		}
		if json.Unmarshal(raw["file_path"], &a.FilePath) != nil || json.Unmarshal(raw["old_string"], &a.OldString) != nil || json.Unmarshal(raw["new_string"], &a.NewString) != nil || a.FilePath == "" {
			return nil
		}
		_ = json.Unmarshal(raw["replace_all"], &a.ReplaceAll)
		_ = json.Unmarshal(raw["allow_fuzzy"], &a.AllowFuzzy)
		files = []patchFile{{FilePath: a.FilePath, Edits: []patchEdit{{OldString: a.OldString, NewString: a.NewString, ReplaceAll: a.ReplaceAll, AllowFuzzy: a.AllowFuzzy}}}}
	case "multiedit":
		var a struct {
			FilePath string      `json:"file_path"`
			Edits    []patchEdit `json:"edits"`
		}
		if json.Unmarshal(raw["file_path"], &a.FilePath) != nil || json.Unmarshal(raw["edits"], &a.Edits) != nil || a.FilePath == "" || len(a.Edits) == 0 {
			return nil
		}
		files = []patchFile{{FilePath: a.FilePath, Edits: a.Edits}}
	case "multi_file_edit":
		var a struct {
			Files []struct {
				FilePath string      `json:"file_path"`
				Edits    []patchEdit `json:"edits"`
			} `json:"files"`
		}
		if json.Unmarshal(raw["files"], &a.Files) != nil || len(a.Files) == 0 {
			return nil
		}
		for _, f := range a.Files {
			if f.FilePath == "" || len(f.Edits) == 0 {
				return nil
			}
			files = append(files, patchFile{FilePath: f.FilePath, Edits: f.Edits})
		}
	}

	canonical := struct {
		Tool  string      `json:"tool"`
		Files []patchFile `json:"files"`
	}{Tool: tool, Files: files}
	b, err := json.Marshal(canonical)
	if err != nil {
		return nil
	}
	sum := sha256.Sum256(b)
	paths := make([]string, 0, len(files))
	edits, added, removed := 0, 0, 0
	for _, f := range files {
		paths = append(paths, f.FilePath)
		if f.Content != "" || tool == "write" {
			edits++
			added += countLines(f.Content)
			continue
		}
		for _, e := range f.Edits {
			edits++
			added += countLines(e.NewString)
			removed += countLines(e.OldString)
		}
	}
	sort.Strings(paths)
	return &FilePatchIntent{
		Kind: tool, Files: paths, Hash: hex.EncodeToString(sum[:]), Added: added, Removed: removed, Edits: edits,
		Summary: fmt.Sprintf("%d file%s, %d edit%s, +%d/-%d lines", len(paths), pluralSuffix(len(paths)), edits, pluralSuffix(edits), added, removed),
	}
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

func pluralSuffix(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func patchIntentMetadata(intent *FilePatchIntent) map[string]string {
	if intent == nil {
		return nil
	}
	fileList, _ := json.Marshal(intent.Files)
	return map[string]string{
		"patch_kind":      intent.Kind,
		"patch_hash":      intent.Hash,
		"patch_files":     fmt.Sprintf("%d", len(intent.Files)),
		"patch_file_list": string(fileList),
		"patch_edits":     fmt.Sprintf("%d", intent.Edits),
		"patch_added":     fmt.Sprintf("%d", intent.Added),
		"patch_removed":   fmt.Sprintf("%d", intent.Removed),
		"patch_summary":   intent.Summary,
	}
}

func argumentsRequestDryRun(arguments string) bool {
	var a struct {
		DryRun bool `json:"dry_run"`
	}
	return json.Unmarshal([]byte(arguments), &a) == nil && a.DryRun
}

func verificationExitCode(output string) (int, bool) {
	var r struct {
		ExitCode *int `json:"exit_code"`
	}
	if json.Unmarshal([]byte(output), &r) != nil || r.ExitCode == nil {
		return 0, false
	}
	return *r.ExitCode, true
}

const executionPatchAuditPrefix = "Patch audit: "

type executionPatchAudit struct {
	Kind    string   `json:"kind"`
	DryRun  bool     `json:"dry_run"`
	Files   []string `json:"files"`
	Hash    string   `json:"hash"`
	Added   int      `json:"added"`
	Removed int      `json:"removed"`
	Edits   int      `json:"edits"`
	Ranges  int      `json:"ranges"`
	Summary string   `json:"summary"`
}

// executionPatchMetadata extracts the post-execution patch audit emitted by
// structured refactoring tools. lsp_rename cannot know its real patch before
// the language server runs, so the only trustworthy evidence is the validated
// workspace edit reported by the transaction layer after execution. Failed or
// refused calls do not carry that trailer and therefore never become patches.
func executionPatchMetadata(toolName, result, output string) map[string]string {
	if result != "success" || normalizePatchToolName(toolName) != "lsp_rename" {
		return nil
	}
	var audit executionPatchAudit
	found := false
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, executionPatchAuditPrefix) {
			continue
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(line, executionPatchAuditPrefix)), &audit) == nil {
			found = true
		}
	}
	if !found || audit.Hash == "" || len(audit.Files) == 0 || audit.Ranges <= 0 {
		return nil
	}
	intent := &FilePatchIntent{
		Kind: audit.Kind, Files: audit.Files, Hash: audit.Hash, Added: audit.Added,
		Removed: audit.Removed, Edits: audit.Edits, Summary: audit.Summary,
	}
	if intent.Kind == "" {
		intent.Kind = "lsp_rename"
	}
	meta := patchIntentMetadata(intent)
	meta["patch_source"] = "post_execution"
	meta["patch_dry_run"] = fmt.Sprintf("%t", audit.DryRun)
	meta["patch_ranges"] = fmt.Sprintf("%d", audit.Ranges)
	return meta
}

func isVerifyToolName(toolName string) bool {
	return normalizePatchToolName(toolName) == "verify"
}

// patchHashesAwaitingVerification reconstructs the local mutation/verification
// chain from audit rows. rows are newest-first, as QueryAudit returns them.
// Only successful executions count; approval creation alone does not prove that
// a write happened, and dry-run previews never require verification.
func patchHashesAwaitingVerification(rows []AuditEntry, executionID string) []string {
	pending := map[string]bool{}
	order := make([]string, 0)
	for i := len(rows) - 1; i >= 0; i-- {
		row := rows[i]
		if row.PolicySnapshot["execution_id"] != executionID {
			continue
		}
		tool := normalizePatchToolName(row.ToolName)
		if tool == "verify" && row.Result == "success" && row.PolicySnapshot["verification_exit_code"] == "0" {
			pending = map[string]bool{}
			order = order[:0]
			continue
		}
		if row.Result != "success" || argumentsRequestDryRun(row.Arguments) || row.PolicySnapshot["patch_dry_run"] == "true" {
			continue
		}
		if row.Action != "tool_invoke" && row.Action != "approval_approve" && row.Action != "approval_remembered" {
			continue
		}
		hash := row.PolicySnapshot["patch_hash"]
		if hash != "" && !pending[hash] {
			pending[hash] = true
			order = append(order, hash)
		}
	}
	return order
}
