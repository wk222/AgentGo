package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agentgo/internal/governance"
	"agentgo/internal/tools"
)

// A task may name the files it has to leave in the workspace. A member's "done" is only its own report; a file that
// is not there afterwards is the plainest proof that the work was not done, so the scheduler checks it before the
// tasks that depend on this one are started, and fails the task (with the reason) when it is missing.

const maxDeliverablesPerTask = 8

// cleanDeliverables normalises a task's deliverable paths: relative to the workspace, inside it, no duplicates.
func cleanDeliverables(id string, paths []string) ([]string, error) {
	if len(paths) > maxDeliverablesPerTask {
		return nil, fmt.Errorf("任务「%s」的交付物最多写 %d 个文件，现在有 %d 个", id, maxDeliverablesPerTask, len(paths))
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		slash := filepath.ToSlash(p)
		if filepath.IsAbs(p) || strings.HasPrefix(slash, "/") || (len(slash) > 1 && slash[1] == ':') {
			return nil, fmt.Errorf("任务「%s」的交付物「%s」要写成相对工作区的路径，例如 outputs/report.md", id, p)
		}
		clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(slash)))
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			return nil, fmt.Errorf("任务「%s」的交付物「%s」不能指到工作区外面", id, p)
		}
		if !seen[clean] {
			seen[clean] = true
			out = append(out, clean)
		}
	}
	return out, nil
}

// deliverableRoots are the folders a member's file can be in: the conversation's own copy of the workspace when it
// has one, and the workspace itself.
func (r *Runner) deliverableRoots(ctx context.Context) []string {
	var roots []string
	if dir, ok := tools.SessionWorkspaceFrom(ctx); ok && dir != "" {
		roots = append(roots, dir)
	}
	if root, ok := governance.WorkspaceRootFromContext(ctx); ok && root != "" {
		roots = append(roots, root)
	} else if r != nil && r.workspaceRoot != "" {
		roots = append(roots, r.workspaceRoot)
	}
	return roots
}

// missingDeliverables lists the files that are in none of the roots, or are empty. With no workspace to look in
// nothing can be said, so nothing is reported.
func missingDeliverables(roots, paths []string) []string {
	if len(roots) == 0 {
		return nil
	}
	var missing []string
	for _, p := range paths {
		found := false
		for _, root := range roots {
			if st, err := os.Stat(filepath.Join(root, filepath.FromSlash(p))); err == nil && !st.IsDir() && st.Size() > 0 {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, p)
		}
	}
	return missing
}

// auditDeliverables fails the tasks that reported done without leaving the files they were told to. Each task is
// looked at once, the first time it is seen done; byLocal is updated so the scheduler, in the same pass, treats the
// task as failed and skips what depends on it.
func (r *Runner) auditDeliverables(ctx context.Context, gr *graphRun, tasks []TeamTask, byLocal map[string]TeamTask) {
	for _, t := range tasks {
		t = byLocal[t.LocalID]
		paths := gr.deliverables[t.LocalID]
		if t.Status != HandoffDone || len(paths) == 0 || gr.audited[t.LocalID] {
			continue
		}
		gr.audited[t.LocalID] = true
		missing := missingDeliverables(r.deliverableRoots(gr.base), paths)
		if len(missing) == 0 {
			continue
		}
		reason := fmt.Sprintf("成员报告做完了，但要求的交付物不在工作区里（或是空的）：%s。下面是它的报告，可能说多了：\n%s",
			strings.Join(missing, "、"), clipRunes(strings.TrimSpace(t.Result), handoffResultRunes/2))
		wc := context.WithoutCancel(ctx)
		_ = r.teamStore.FinishHandoff(wc, t.HandoffID, HandoffFailed, reason)
		if ok, _ := r.teamStore.FailDoneTask(wc, t.ID, reason); ok {
			t.Status, t.Result = HandoffFailed, reason
			byLocal[t.LocalID] = t
		}
	}
}

// deliverablesNote is added to the task's text so the member knows what it will be checked on.
func deliverablesNote(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	return "\n\n[必须交付的文件]（相对工作区；做完后系统会检查这些文件存在且不为空，缺了这项任务就算失败）\n- " + strings.Join(paths, "\n- ")
}
