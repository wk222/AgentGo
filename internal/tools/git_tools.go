package tools

// Structured git inspection and commit tools.
//
// These are not a replacement for every git operation. They cover the coding
// loop's audit boundary: what was dirty before, what exactly changed now, and
// which files are intentionally included in one commit. Commands are executed
// with argv rather than through a shell so paths and commit messages cannot be
// reinterpreted as shell syntax.

import (
	"context"

	"agentgo/internal/governance"
	"agentgo/internal/processutil"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool/utils"
)

type gitStatusInput struct{}

type gitStatusEntry struct {
	Path      string `json:"path"`
	Index     string `json:"index"`
	Worktree  string `json:"worktree"`
	OrigPath  string `json:"orig_path,omitempty"`
	Untracked bool   `json:"untracked,omitempty"`
}

type gitStatusOutput struct {
	Root           string           `json:"root"`
	Branch         string           `json:"branch"`
	Detached       bool             `json:"detached"`
	Clean          bool             `json:"clean"`
	Entries        []gitStatusEntry `json:"entries"`
	StagedCount    int              `json:"staged_count"`
	UnstagedCount  int              `json:"unstaged_count"`
	UntrackedCount int              `json:"untracked_count"`
}

type gitDiffInput struct {
	Path   string `json:"path,omitempty" jsonschema:"description=Optional workspace-relative file or directory to diff"`
	Staged bool   `json:"staged,omitempty" jsonschema:"description=Diff the index instead of the worktree"`
	Stat   bool   `json:"stat,omitempty" jsonschema:"description=Return only the diff stat instead of patch text"`
}

type gitDiffOutput struct {
	Path    string `json:"path,omitempty"`
	Staged  bool   `json:"staged"`
	Stat    string `json:"stat"`
	Patch   string `json:"patch,omitempty"`
	Files   int    `json:"files"`
	Added   int    `json:"added_lines"`
	Removed int    `json:"removed_lines"`
	Empty   bool   `json:"empty"`
}

type gitCommitInput struct {
	Message               string   `json:"message" jsonschema:"required,description=Commit message describing why these changes belong together"`
	Files                 []string `json:"files,omitempty" jsonschema:"description=Optional exact workspace-relative files to stage for this commit. If omitted, only already-staged changes are committed"`
	IncludeExistingStaged bool     `json:"include_existing_staged,omitempty" jsonschema:"description=Allow pre-existing staged paths outside files. Default false prevents unrelated staged work from being mixed in"`
}

type gitCommitOutput struct {
	Commit  string   `json:"commit"`
	Summary string   `json:"summary"`
	Files   []string `json:"files"`
	Stdout  string   `json:"stdout"`
	Stderr  string   `json:"stderr"`
}

func registerGitTools(r *Registry, workspaceRoot string) error {
	root := workspaceRoot
	// branch/push are deliberately dynamic tools; these declarations keep them out
	// of read-only canvases and make their risk visible to policy without relying
	// on name heuristics. Built-in tools live for the process, so no dispose func.
	governance.RegisterToolTraits("git_branch", governance.ToolTraits{Source: "git-tools", Mutating: true, Risk: governance.RiskCritical})
	governance.RegisterToolTraits("git_push", governance.ToolTraits{Source: "git-tools", Mutating: true, Risk: governance.RiskCritical})
	statusTool, err := utils.InferTool("git_status",
		"Inspect the git worktree in structured form: branch, root, staged/unstaged/untracked files. Read-only; use before editing and before finishing coding work.",
		func(ctx context.Context, _ gitStatusInput) (gitStatusOutput, error) {
			return inspectGitStatus(ctx, workspaceRootFor(ctx, root))
		})
	if err != nil {
		return err
	}
	r.AddTool(statusTool)

	diffTool, err := utils.InferTool("git_diff",
		"Inspect the current git diff in structured form. Use staged true for the index, path to narrow the diff, or stat true for only file/line counts. Read-only; use to review exactly what changed before finishing or committing.",
		func(ctx context.Context, in gitDiffInput) (gitDiffOutput, error) {
			return inspectGitDiff(ctx, workspaceRootFor(ctx, root), in)
		})
	if err != nil {
		return err
	}
	r.AddTool(diffTool)

	commitTool, err := utils.InferTool("git_commit",
		"Create a git commit from an explicit set of files or from already-staged changes. HIGH RISK — requires user approval. Never pushes. If files are supplied, exactly those paths are staged first; pre-existing staged paths outside the set are refused unless include_existing_staged is true.",
		func(ctx context.Context, in gitCommitInput) (gitCommitOutput, error) {
			return commitGitChanges(ctx, workspaceRootFor(ctx, root), in)
		})
	if err != nil {
		return err
	}
	r.AddTool(commitTool)

	branchTool, err := utils.InferTool("git_branch",
		"Inspect, create, or switch git branches. Actions: current, list, create, switch. create/switch are HIGH RISK and require approval. Uses argv without a shell; force deletion and unrelated checkout operations are not supported.",
		func(ctx context.Context, in gitBranchInput) (gitBranchOutput, error) {
			return operateGitBranch(ctx, workspaceRootFor(ctx, root), in)
		})
	if err != nil {
		return err
	}
	r.AddTool(branchTool)

	pushTool, err := utils.InferTool("git_push",
		"Push the current or named branch to an explicit git remote. HIGH RISK — requires user approval. Never uses force push; force_with_lease must be requested explicitly. Uses argv without a shell.",
		func(ctx context.Context, in gitPushInput) (gitPushOutput, error) {
			return pushGitBranch(ctx, workspaceRootFor(ctx, root), in)
		})
	if err != nil {
		return err
	}
	r.AddTool(pushTool)
	return nil
}

func runGitCommand(ctx context.Context, root string, args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	processutil.HideWindow(cmd) // the desktop build has no console: a bare git would flash one
	cmd.Dir = root
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func gitExitError(op, stdout, stderr string, err error) error {
	if err == nil {
		return nil
	}
	msg := strings.TrimSpace(stderr)
	if msg == "" {
		msg = strings.TrimSpace(stdout)
	}
	if msg == "" {
		msg = err.Error()
	}
	return fmt.Errorf("git %s failed: %s", op, msg)
}

func inspectGitStatus(ctx context.Context, root string) (gitStatusOutput, error) {
	top, stderr, err := runGitCommand(ctx, root, "rev-parse", "--show-toplevel")
	if err != nil {
		return gitStatusOutput{}, gitExitError("rev-parse", top, stderr, err)
	}
	branch, _, _ := runGitCommand(ctx, root, "branch", "--show-current")
	porcelain, stderr, err := runGitCommand(ctx, root, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return gitStatusOutput{}, gitExitError("status", porcelain, stderr, err)
	}
	out := gitStatusOutput{Root: strings.TrimSpace(top), Branch: strings.TrimSpace(branch), Detached: strings.TrimSpace(branch) == "", Clean: true}
	for _, line := range strings.Split(strings.TrimRight(porcelain, "\n"), "\n") {
		if strings.TrimSpace(line) == "" || len(line) < 3 {
			continue
		}
		entry := gitStatusEntry{Index: line[:1], Worktree: line[1:2], Path: strings.TrimSpace(line[3:])}
		if i := strings.Index(entry.Path, " -> "); i >= 0 {
			entry.OrigPath = entry.Path[:i]
			entry.Path = entry.Path[i+4:]
		}
		entry.Untracked = line[:2] == "??"
		if entry.Untracked {
			out.UntrackedCount++
		} else {
			if entry.Index != " " && entry.Index != "" {
				out.StagedCount++
			}
			if entry.Worktree != " " && entry.Worktree != "" {
				out.UnstagedCount++
			}
		}
		out.Entries = append(out.Entries, entry)
	}
	out.Clean = len(out.Entries) == 0
	return out, nil
}

func inspectGitDiff(ctx context.Context, root string, in gitDiffInput) (gitDiffOutput, error) {
	args := []string{"diff", "--no-color"}
	if in.Staged {
		args = append(args, "--cached")
	}
	statArgs := append(append([]string{}, args...), "--stat")
	patchArgs := append([]string{}, args...)
	if in.Path != "" {
		statArgs = append(statArgs, "--", in.Path)
		patchArgs = append(patchArgs, "--", in.Path)
	}
	stat, stderr, err := runGitCommand(ctx, root, statArgs...)
	if err != nil {
		return gitDiffOutput{}, gitExitError("diff", stat, stderr, err)
	}
	out := gitDiffOutput{Path: in.Path, Staged: in.Staged, Stat: strings.TrimSpace(stat), Empty: strings.TrimSpace(stat) == ""}
	parseGitDiffStat(stat, &out)
	if !in.Stat {
		patch, stderr, err := runGitCommand(ctx, root, patchArgs...)
		if err != nil {
			return gitDiffOutput{}, gitExitError("diff", patch, stderr, err)
		}
		out.Patch = boundedVerificationOutput(patch)
	}
	return out, nil
}

func parseGitDiffStat(stat string, out *gitDiffOutput) {
	for _, line := range strings.Split(stat, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "created mode") || strings.HasPrefix(line, "deleted mode") {
			continue
		}
		if strings.Contains(line, "file") && strings.Contains(line, "changed") {
			fmt.Sscanf(line, "%d file", &out.Files)
			fields := strings.Fields(line)
			for i, f := range fields {
				f = strings.TrimSuffix(f, ",")
				if (f == "insertions(+)" || f == "insertion(+)") && i > 0 {
					fmt.Sscanf(fields[i-1], "%d", &out.Added)
				}
				if (f == "deletions(-)" || f == "deletion(-)") && i > 0 {
					fmt.Sscanf(fields[i-1], "%d", &out.Removed)
				}
			}
		}
	}
}

func commitGitChanges(ctx context.Context, root string, in gitCommitInput) (gitCommitOutput, error) {
	msg := strings.TrimSpace(in.Message)
	if msg == "" {
		return gitCommitOutput{}, fmt.Errorf("message is required")
	}
	for _, f := range in.Files {
		if strings.TrimSpace(f) == "" || strings.HasPrefix(f, "-") || filepathIsOutsideWorkspace(f) {
			return gitCommitOutput{}, fmt.Errorf("invalid commit file path %q", f)
		}
	}
	staged, stderr, err := runGitCommand(ctx, root, "diff", "--cached", "--name-only", "--")
	if err != nil {
		return gitCommitOutput{}, gitExitError("diff", staged, stderr, err)
	}
	preStaged := splitNonEmptyLines(staged)
	if len(in.Files) > 0 {
		if !in.IncludeExistingStaged {
			allowed := map[string]bool{}
			for _, f := range in.Files {
				allowed[filepathSlash(f)] = true
			}
			for _, f := range preStaged {
				if !allowed[filepathSlash(f)] {
					return gitCommitOutput{}, fmt.Errorf("refusing to commit: %s is already staged but is not in files; pass include_existing_staged true only after reviewing it", f)
				}
			}
		}
		args := append([]string{"add", "--"}, in.Files...)
		stdout, stderr, err := runGitCommand(ctx, root, args...)
		if err != nil {
			return gitCommitOutput{}, gitExitError("add", stdout, stderr, err)
		}
	} else if len(preStaged) == 0 {
		return gitCommitOutput{}, fmt.Errorf("nothing is staged and no files were supplied")
	}

	stdout, stderr, err := runGitCommand(ctx, root, "commit", "-m", msg)
	if err != nil {
		return gitCommitOutput{}, gitExitError("commit", stdout, stderr, err)
	}
	hash, _, _ := runGitCommand(ctx, root, "rev-parse", "--short", "HEAD")
	filesOut, _, _ := runGitCommand(ctx, root, "show", "--pretty=format:", "--name-only", "HEAD")
	return gitCommitOutput{
		Commit: strings.TrimSpace(hash), Summary: firstLine(msg), Files: splitNonEmptyLines(filesOut),
		Stdout: strings.TrimSpace(stdout), Stderr: strings.TrimSpace(stderr),
	}, nil
}

type gitBranchInput struct {
	Action     string `json:"action,omitempty" jsonschema:"description=current, list, create, or switch; default current"`
	Name       string `json:"name,omitempty" jsonschema:"description=branch name for create or switch"`
	StartPoint string `json:"start_point,omitempty" jsonschema:"description=optional commit or branch used when creating a branch"`
}

type gitBranchOutput struct {
	Action     string   `json:"action"`
	Branch     string   `json:"branch"`
	Branches   []string `json:"branches,omitempty"`
	Created    bool     `json:"created,omitempty"`
	Switched   bool     `json:"switched,omitempty"`
	StartPoint string   `json:"start_point,omitempty"`
	Stdout     string   `json:"stdout,omitempty"`
	Stderr     string   `json:"stderr,omitempty"`
}

type gitPushInput struct {
	Remote         string `json:"remote,omitempty" jsonschema:"description=remote name, default origin"`
	Branch         string `json:"branch,omitempty" jsonschema:"description=branch to push, default current branch"`
	SetUpstream    bool   `json:"set_upstream,omitempty" jsonschema:"description=run push with -u"`
	ForceWithLease bool   `json:"force_with_lease,omitempty" jsonschema:"description=allow only non-forced unless explicitly true; still uses lease, never plain force"`
}

type gitPushOutput struct {
	Remote         string `json:"remote"`
	Branch         string `json:"branch"`
	Upstream       string `json:"upstream,omitempty"`
	ForceWithLease bool   `json:"force_with_lease"`
	Stdout         string `json:"stdout,omitempty"`
	Stderr         string `json:"stderr,omitempty"`
}

func validateGitRefArg(kind, value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return fmt.Errorf("%s is required", kind)
	}
	if strings.HasPrefix(value, "-") || strings.ContainsAny(value, " \t\r\n") || strings.Contains(value, "..") {
		return fmt.Errorf("invalid git %s %q", kind, value)
	}
	return nil
}

func currentGitBranch(ctx context.Context, root string) (string, error) {
	stdout, stderr, err := runGitCommand(ctx, root, "branch", "--show-current")
	if err != nil {
		return "", gitExitError("branch", stdout, stderr, err)
	}
	branch := strings.TrimSpace(stdout)
	if branch == "" {
		return "", fmt.Errorf("git HEAD is detached; supply a branch explicitly or switch first")
	}
	return branch, nil
}

func operateGitBranch(ctx context.Context, root string, in gitBranchInput) (gitBranchOutput, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "current"
	}
	out := gitBranchOutput{Action: action}
	switch action {
	case "current":
		branch, err := currentGitBranch(ctx, root)
		if err != nil {
			return out, err
		}
		out.Branch = branch
		return out, nil
	case "list":
		stdout, stderr, err := runGitCommand(ctx, root, "branch", "--format=%(refname:short)", "--list")
		if err != nil {
			return out, gitExitError("branch", stdout, stderr, err)
		}
		out.Branches = splitNonEmptyLines(stdout)
		out.Branch, _ = currentGitBranch(ctx, root)
		return out, nil
	case "create", "switch":
		if err := validateGitRefArg("branch", in.Name); err != nil {
			return out, err
		}
	default:
		return out, fmt.Errorf("unsupported git_branch action %q", in.Action)
	}

	if action == "switch" {
		stdout, stderr, err := runGitCommand(ctx, root, "switch", in.Name)
		if err != nil {
			return out, gitExitError("switch", stdout, stderr, err)
		}
		out.Branch, _ = currentGitBranch(ctx, root)
		out.Switched = true
		out.Stdout, out.Stderr = strings.TrimSpace(stdout), strings.TrimSpace(stderr)
		return out, nil
	}

	args := []string{"branch", in.Name}
	if strings.TrimSpace(in.StartPoint) != "" {
		if err := validateGitRefArg("start point", in.StartPoint); err != nil {
			return out, err
		}
		args = append(args, in.StartPoint)
		out.StartPoint = in.StartPoint
	}
	stdout, stderr, err := runGitCommand(ctx, root, args...)
	if err != nil {
		return out, gitExitError("branch", stdout, stderr, err)
	}
	out.Branch = in.Name
	out.Created = true
	out.Stdout, out.Stderr = strings.TrimSpace(stdout), strings.TrimSpace(stderr)
	return out, nil
}

func pushGitBranch(ctx context.Context, root string, in gitPushInput) (gitPushOutput, error) {
	remote := strings.TrimSpace(in.Remote)
	if remote == "" {
		remote = "origin"
	}
	if err := validateGitRefArg("remote", remote); err != nil {
		return gitPushOutput{}, err
	}
	branch := strings.TrimSpace(in.Branch)
	if branch == "" {
		var err error
		branch, err = currentGitBranch(ctx, root)
		if err != nil {
			return gitPushOutput{}, err
		}
	}
	if err := validateGitRefArg("branch", branch); err != nil {
		return gitPushOutput{}, err
	}
	args := []string{"push"}
	if in.SetUpstream {
		args = append(args, "-u")
	}
	if in.ForceWithLease {
		args = append(args, "--force-with-lease")
	}
	args = append(args, remote, branch)
	stdout, stderr, err := runGitCommand(ctx, root, args...)
	if err != nil {
		return gitPushOutput{}, gitExitError("push", stdout, stderr, err)
	}
	out := gitPushOutput{Remote: remote, Branch: branch, ForceWithLease: in.ForceWithLease, Stdout: strings.TrimSpace(stdout), Stderr: strings.TrimSpace(stderr)}
	if in.SetUpstream {
		up, _, upErr := runGitCommand(ctx, root, "rev-parse", "--abbrev-ref", branch+"@{upstream}")
		if upErr == nil {
			out.Upstream = strings.TrimSpace(up)
		}
	}
	return out, nil
}

func splitNonEmptyLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

func filepathSlash(s string) string { return strings.ReplaceAll(s, "\\", "/") }

func filepathIsOutsideWorkspace(path string) bool {
	clean := filepathSlash(strings.TrimSpace(path))
	return strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") || clean == ".." || (len(clean) > 1 && clean[1] == ':')
}
