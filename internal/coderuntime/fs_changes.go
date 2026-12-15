package coderuntime

import (
	"context"
	"fmt"
	"strings"
)

// file_changes and revert_file_changes: the model-facing side of the journal.
// They exist for one purpose, the user asking to undo ("/undo", "撤销刚才的修改"):
// the model must not use them to cover its own tracks or to "start over" unasked,
// and the descriptions say so. revert_file_changes is a file-changing tool, so the
// usual approval applies.

type changesArgs struct {
	CallID       string `json:"call_id"`
	RunID        string `json:"run_id"`
	CheckpointID string `json:"checkpoint_id"`
	PatchHash    string `json:"patch_hash"`
}

func (t *fsTools) changesTool() Tool {
	return Tool{
		Name: "file_changes",
		Description: "List this session's recorded file changes, oldest first, with call_id, patch_hash, run_id, checkpoint_id, verification and reverted state. " +
			"Use it when the user asks what was changed or wants to undo something.",
		Schema: objectSchema(map[string]any{
			"call_id":       strProp("Only this call"),
			"run_id":        strProp("Only this run"),
			"checkpoint_id": strProp("Only this checkpoint"),
			"patch_hash":    strProp("Only this patch"),
		}),
		Parallel: true,
		Run: func(ctx context.Context, sessionID, callID, argsJSON string) (ToolResult, error) {
			var a changesArgs
			if r, bad := parseArgs(argsJSON, &a); bad {
				return r, nil
			}
			callFilter := strings.TrimSpace(a.CallID)
			runFilter := strings.TrimSpace(a.RunID)
			checkpointFilter := strings.TrimSpace(a.CheckpointID)
			patchFilter := strings.TrimSpace(a.PatchHash)
			allChanges := t.opts.Journal.List(sessionID)
			allCheckpoints := t.opts.Journal.ListCheckpoints(sessionID)
			if len(allChanges) == 0 && len(allCheckpoints) == 0 {
				return okResult("No file changes or checkpoint index records are recorded for this session."), nil
			}
			var cs []Change
			for _, c := range allChanges {
				if callFilter != "" && c.CallID != callFilter || runFilter != "" && c.RunID != runFilter || checkpointFilter != "" && c.CheckpointID != checkpointFilter || patchFilter != "" && c.PatchHash != patchFilter {
					continue
				}
				cs = append(cs, c)
			}
			var cps []CheckpointRecord
			if patchFilter == "" {
				for _, cp := range allCheckpoints {
					if checkpointFilter != "" && cp.CheckpointID != checkpointFilter || runFilter != "" && cp.RunID != runFilter {
						continue
					}
					cps = append(cps, cp)
				}
			}
			if len(cs) == 0 && len(cps) == 0 {
				return okResult("No file changes or checkpoint index records match these filters."), nil
			}
			var b strings.Builder
			if len(cps) > 0 {
				fmt.Fprintf(&b, "%d checkpoint index record(s), oldest first (durable metadata, not a promise that an in-memory workspace snapshot survived restart):\n", len(cps))
				for _, cp := range cps {
					run := cp.RunID
					if run == "" {
						run = "unrecorded"
					}
					fmt.Fprintf(&b, "- checkpoint_id=%s run_id=%s\n", cp.CheckpointID, run)
				}
			}
			if len(cs) == 0 {
				b.WriteString("No file changes are recorded for this session.\n")
				return okResult(b.String()), nil
			}
			fmt.Fprintf(&b, "%d session-owned recorded change(s), oldest first:\n", len(cs))
			for _, c := range cs {
				state := ""
				if c.Reverted {
					state = " [reverted]"
				}
				action := "modified"
				if !c.Existed {
					action = "created"
				}
				patch := " patch_hash=unrecorded"
				if c.PatchHash != "" {
					patch = " patch_hash=" + c.PatchHash
				}
				run := " run_id=unrecorded"
				if c.RunID != "" {
					run = " run_id=" + c.RunID
				}
				cp := " checkpoint_id=unrecorded"
				if c.CheckpointID != "" {
					cp = " checkpoint_id=" + c.CheckpointID
				}
				verified := " verified=false"
				if c.Verified {
					verified = " verified=true"
				}
				fmt.Fprintf(&b, "- call_id=%s %s %s %s%s%s%s%s%s\n", c.CallID, c.Tool, action, c.Path, patch, run, cp, verified, state)
			}
			return okResult(b.String()), nil
		},
	}
}

func (t *fsTools) revertTool() Tool {
	return Tool{
		Name: "revert_file_changes",
		Description: "Undo file changes made earlier in this session by write/edit/multiedit, newest first, putting back what each file held before (and deleting files the agent created). " +
			"call_id: roll back from that call onward (see file_changes); empty means only the latest call; \"all\" means everything in the session. " +
			"A file the user changed after the agent wrote it is left alone and reported. " +
			"Only call this when the user asked to undo; never to discard your own work unasked.",
		Schema: objectSchema(map[string]any{
			"call_id":       strProp("Roll back from this call onward; empty = only the latest call; \"all\" = the whole session"),
			"run_id":        strProp("Roll back from the first file change of this run onward"),
			"checkpoint_id": strProp("Roll back from the first file change attached to this turn checkpoint onward"),
		}),
		Run: func(ctx context.Context, sessionID, callID, argsJSON string) (ToolResult, error) {
			var a changesArgs
			if r, bad := parseArgs(argsJSON, &a); bad {
				return r, nil
			}
			target := RevertTarget{CallID: strings.TrimSpace(a.CallID), RunID: strings.TrimSpace(a.RunID), CheckpointID: strings.TrimSpace(a.CheckpointID)}
			set := 0
			for _, v := range []string{target.RunID, target.CheckpointID} {
				if v != "" {
					set++
				}
			}
			if set > 1 || set == 1 && target.CallID != "" {
				return errResult("choose only one rollback target: call_id, run_id, or checkpoint_id"), nil
			}
			if !t.approve(ctx, FSRequest{SessionID: sessionID, CallID: callID, Tool: "revert_file_changes", Action: "write",
				Path: t.root, Description: "Undo this session's file changes (" + describeRevertTarget(target) + ")"}) {
				return errResult(refusedByUser), nil
			}
			rep, err := t.opts.Journal.RevertTarget(sessionID, target)
			if err != nil {
				return errResult(err.Error()), nil
			}
			return okResult(rep.Summary()), nil
		},
	}
}

func describeRevertTarget(target RevertTarget) string {
	switch {
	case target.RunID != "":
		return "from run " + target.RunID
	case target.CheckpointID != "":
		return "from checkpoint " + target.CheckpointID
	}
	return describeTarget(target.CallID)
}

func describeTarget(target string) string {
	switch target {
	case "":
		return "the latest call"
	case "all":
		return "everything"
	}
	return "from call " + target
}
