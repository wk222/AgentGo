package coderuntime

// apply_patch: add, change, move and delete several files from one patch text, as one reviewed
// transaction. The format is in fs_patch_parse.go; matching reuses the edit tool's tolerance ladder.

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
)

type applyPatchArgs struct {
	Patch  string `json:"patch"`
	DryRun bool   `json:"dry_run"`
}

func (t *fsTools) applyPatchTool() Tool {
	return Tool{
		Name: "apply_patch",
		Description: "Change files with a patch in this format, in one reviewed transaction (all files are checked first; any failure writes nothing):\n" +
			"*** Begin Patch\n" +
			"*** Update File: path/to/file\n" +
			"@@ optional line that appears just above the change\n" +
			" context line (one leading space)\n" +
			"-line to remove\n" +
			"+line to add\n" +
			"*** Add File: path/to/new   (every line starts with +)\n" +
			"*** Delete File: path/to/old\n" +
			"*** End Patch\n" +
			"Add `*** Move to: new/path` under an Update File line to rename the file. Hunks are found by their context and removed lines, not by line numbers; " +
			"give about three lines of context around each change and list the hunks of a file in file order. Paths are relative to the workspace. " +
			"Existing files must have been viewed first. Set dry_run true to see the diff without writing anything.",
		Schema: objectSchema(map[string]any{
			"patch":   strProp("The whole patch, from *** Begin Patch to *** End Patch"),
			"dry_run": boolProp("Preview the diff and write nothing (default false)"),
		}, "patch"),
		Run: func(ctx context.Context, sessionID, callID, argsJSON string) (ToolResult, error) {
			var a applyPatchArgs
			if r, bad := parseArgs(argsJSON, &a); bad {
				return r, nil
			}
			return t.applyPatch(ctx, sessionID, callID, a)
		},
	}
}

func (t *fsTools) applyPatch(ctx context.Context, sessionID, callID string, a applyPatchArgs) (ToolResult, error) {
	secs, err := parsePatch(a.Patch)
	if err != nil {
		return errResult("The patch is not valid: " + err.Error()), nil
	}
	paths, refusal := t.patchPaths(secs)
	if refusal != nil {
		return *refusal, nil
	}
	release, err := t.lockAll(ctx, paths)
	if err != nil {
		return ToolResult{}, err
	}
	defer release()

	plan := patchPlan{}
	for _, s := range secs {
		if refusal, err := t.planSection(sessionID, s, &plan); refusal != nil || err != nil {
			if refusal != nil {
				return *refusal, nil
			}
			return ToolResult{}, err
		}
	}
	if len(plan.pending) == 0 {
		return errResult("The patch would change nothing."), nil
	}

	desc := "Apply patch: " + strings.Join(plan.summary, "; ")
	done := withToleranceNote("Applied the patch: "+strings.Join(plan.summary, "; ")+".", plan.rung)
	for _, n := range plan.notes {
		done += "\nNote: " + n
	}
	res, err := t.commitPending(ctx, sessionID, callID, "apply_patch", desc, done, plan.pending, a.DryRun)
	if err != nil || res.IsError || a.DryRun {
		return res, err
	}
	var diag []string
	for _, p := range plan.pending {
		if !p.deleted {
			if d := t.afterChange(ctx, sessionID, callID, p.path); strings.TrimSpace(d) != "" {
				diag = append(diag, d)
			}
		}
	}
	return okResult(withDiagnostics(res.Content, strings.Join(diag, "\n"))), nil
}

// patchPlan collects what a patch will do once every section has been checked.
type patchPlan struct {
	pending []*pendingFileEdit
	summary []string
	notes   []string
	rung    int
}

// patchPaths resolves every path a patch names and refuses a path used twice.
func (t *fsTools) patchPaths(secs []patchSection) ([]string, *ToolResult) {
	seen := map[string]string{}
	var paths []string
	use := func(p string) *ToolResult {
		abs := t.resolve(p)
		key := lockKey(abs)
		if prev, dup := seen[key]; dup {
			r := errResult(fmt.Sprintf("%s is named twice in the patch (%s); combine its changes into one section.", abs, prev))
			return &r
		}
		seen[key] = p
		paths = append(paths, abs)
		return nil
	}
	for _, s := range secs {
		if r := use(s.path); r != nil {
			return nil, r
		}
		if s.moveTo != "" {
			if r := use(s.moveTo); r != nil {
				return nil, r
			}
		}
	}
	return paths, nil
}

func (t *fsTools) lockAll(ctx context.Context, paths []string) (release func(), err error) {
	sorted := append([]string(nil), paths...)
	sort.Slice(sorted, func(i, j int) bool { return lockKey(sorted[i]) < lockKey(sorted[j]) })
	var releases []func()
	release = func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}
	for _, p := range sorted {
		r, err := t.locks.acquire(ctx, lockKey(p))
		if err != nil {
			release()
			return nil, err
		}
		releases = append(releases, r)
	}
	return release, nil
}

// mustBeNew refuses to create a file where something already exists.
func mustBeNew(path string) (*ToolResult, error) {
	switch info, err := os.Stat(path); {
	case err == nil && info.IsDir():
		r := isDirectory(path)
		return &r, nil
	case err == nil:
		r := errResult(path + " already exists. Use *** Update File: to change it.")
		return &r, nil
	case !os.IsNotExist(err):
		return nil, fmt.Errorf("cannot stat %s: %w", path, err)
	}
	return nil, nil
}

func (t *fsTools) planSection(sessionID string, s patchSection, plan *patchPlan) (*ToolResult, error) {
	path := t.resolve(s.path)
	switch s.kind {
	case patchAdd:
		if r, err := mustBeNew(path); r != nil || err != nil {
			return r, err
		}
		plan.pending = append(plan.pending, &pendingFileEdit{path: path, after: []byte(strings.Join(s.added, "\n") + "\n")})
		plan.summary = append(plan.summary, "add "+path)
		return nil, nil

	case patchDelete:
		e, refusal, err := t.loadEditable(sessionID, path)
		if refusal != nil || err != nil {
			return refusal, err
		}
		plan.pending = append(plan.pending, &pendingFileEdit{path: path, existed: true, deleted: true, before: e.raw, readOK: true})
		plan.summary = append(plan.summary, "delete "+path)
		return nil, nil
	}

	e, refusal, err := t.loadEditable(sessionID, path)
	if refusal != nil || err != nil {
		return refusal, err
	}
	got, err := applyHunks(e.text, path, s.hunks)
	if err != nil {
		r := errResult(err.Error() + "\n\nThe patch was not applied; nothing was written.")
		return &r, nil
	}
	plan.rung = max(plan.rung, got.rung)
	plan.notes = append(plan.notes, got.notes...)
	after := restoreLineEndings(e.text, got.text, string(e.raw))

	if s.moveTo == "" {
		if got.text == e.text {
			r := noChange(path)
			return &r, nil
		}
		plan.pending = append(plan.pending, &pendingFileEdit{path: path, existed: true, before: e.raw, readOK: true, after: []byte(after)})
		plan.summary = append(plan.summary, "update "+path)
		return nil, nil
	}
	dest := t.resolve(s.moveTo)
	if r, err := mustBeNew(dest); r != nil || err != nil {
		return r, err
	}
	plan.pending = append(plan.pending,
		&pendingFileEdit{path: dest, after: []byte(after)},
		&pendingFileEdit{path: path, existed: true, deleted: true, before: e.raw, readOK: true})
	plan.summary = append(plan.summary, "move "+path+" to "+dest)
	return nil, nil
}
