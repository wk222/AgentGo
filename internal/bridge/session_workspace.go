package bridge

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"agentgo/internal/agent"
	"agentgo/internal/workspace"
)

// sessionWorkspaceHandler implements tools.SessionWorkspaceHandler on top of
// the agent runner's fork registry.

func (rt *Runtime) workspaceRunner() *agent.Runner {
	return rt.agentRunner
}

// ForkActive implements the status half of the session_workspace tool.
func (rt *Runtime) ForkActive(sessionID string) bool {
	r := rt.workspaceRunner()
	if r == nil {
		return false
	}
	return r.SessionWorkspaceFork(sessionID) != nil
}

type cowDiffEntry struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

type cowDiffResult struct {
	Strategy string         `json:"strategy"`
	ForkDir  string         `json:"fork_dir"`
	Changes  []cowDiffEntry `json:"changes"`
	Summary  map[string]int `json:"summary"`
}

// ForkDiff implements tools.SessionWorkspaceHandler.
func (rt *Runtime) ForkDiff(ctx context.Context, sessionID string) (any, error) {
	fork, err := rt.sessionFork(sessionID)
	if err != nil {
		return nil, err
	}
	if fork == nil {
		return nil, fmt.Errorf("session %s has no workspace fork", sessionID)
	}
	diff, err := fork.Diff()
	if err != nil {
		return nil, err
	}
	res := cowDiffResult{
		Strategy: fork.Strategy,
		ForkDir:  fork.Dir,
		Summary:  map[string]int{},
	}
	for _, c := range diff {
		if c.Kind == workspace.COWBaseMoved {
			continue // not this session's change; noise for the agent
		}
		res.Changes = append(res.Changes, cowDiffEntry{Path: c.Path, Kind: string(c.Kind)})
		res.Summary[string(c.Kind)]++
	}
	return res, nil
}

type cowMergeResult struct {
	Applied   []cowDiffEntry `json:"applied"`
	Conflicts []cowDiffEntry `json:"conflicts,omitempty"`
	ForkOpen  bool           `json:"fork_open"`
	Note      string         `json:"note,omitempty"`
}

// ForkMerge implements tools.SessionWorkspaceHandler: apply the session's
// changes into the shared workspace. When nothing conflicted the fork closes;
// with conflicts it stays open so the session can rebase its side by hand.
func (rt *Runtime) ForkMerge(ctx context.Context, sessionID string) (any, error) {
	fork, err := rt.sessionFork(sessionID)
	if err != nil {
		return nil, err
	}
	if fork == nil {
		return nil, fmt.Errorf("session %s has no workspace fork", sessionID)
	}
	res, err := fork.Merge()
	if err != nil {
		return nil, err
	}
	out := cowMergeResult{}
	for _, c := range res.Applied {
		out.Applied = append(out.Applied, cowDiffEntry{Path: c.Path, Kind: string(c.Kind)})
	}
	for _, c := range res.Conflicts {
		out.Conflicts = append(out.Conflicts, cowDiffEntry{Path: c.Path, Kind: string(c.Kind)})
	}
	sort.Slice(out.Applied, func(i, j int) bool { return out.Applied[i].Path < out.Applied[j].Path })
	if len(res.Conflicts) == 0 {
		if err := fork.Remove(); err != nil {
			out.Note = "changes applied, but removing the fork copy failed: " + err.Error()
		}
		if r := rt.workspaceRunner(); r != nil {
			r.ForgetSessionWorkspace(sessionID)
		}
		out.ForkOpen = false
	} else {
		out.ForkOpen = true
		out.Note = fmt.Sprintf("%d paths changed on both sides were left untouched; reconcile them in the fork (%s) and merge again", len(res.Conflicts), fork.Dir)
	}
	return out, nil
}

// ForkDiscard implements tools.SessionWorkspaceHandler.
func (rt *Runtime) ForkDiscard(ctx context.Context, sessionID string) (any, error) {
	fork, err := rt.sessionFork(sessionID)
	if err != nil {
		return nil, err
	}
	if fork == nil {
		return nil, fmt.Errorf("session %s has no workspace fork", sessionID)
	}
	if err := fork.Remove(); err != nil {
		return nil, err
	}
	if r := rt.workspaceRunner(); r != nil {
		r.ForgetSessionWorkspace(sessionID)
	}
	return map[string]any{"discarded": true}, nil
}

func (rt *Runtime) sessionFork(sessionID string) (*workspace.COWFork, error) {
	r := rt.workspaceRunner()
	if r == nil {
		return nil, fmt.Errorf("agent runner not available")
	}
	clean := strings.TrimSpace(strings.TrimPrefix(sessionID, "agentic:"))
	return r.SessionWorkspaceFork(clean), nil
}
