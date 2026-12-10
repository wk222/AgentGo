package coderuntime

// The change journal: what the file tools changed in a session, and a way back.
//
// pre-overwrite backups (fs_guard.go) keep a copy of a file the agent replaced,
// but nothing says which copy belongs to which step, a created file leaves
// nothing to restore, and a file git can restore is skipped altogether. The
// journal records every successful write, edit and multiedit with the bytes
// that were there before, so "undo what the last step did" and "go back to
// before step N" are one operation. It only ever puts back what the tools
// wrote: a file the user changed afterwards is reported, never overwritten.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// maxJournalBytes is the largest "before" copy the journal keeps for one change.
	maxJournalBytes = 20 << 20
	// maxJournalChanges bounds one session's journal; the oldest changes drop first.
	maxJournalChanges = 300
)

// Change is one successful file change made by a tool call.
type Change struct {
	Seq          int       `json:"seq"`
	SessionID    string    `json:"session_id"`
	CallID       string    `json:"call_id"`
	Tool         string    `json:"tool"`
	Path         string    `json:"path"`
	Existed      bool      `json:"existed"`                 // the file was there before the change
	Saved        bool      `json:"saved"`                   // its previous bytes were kept (always true for a create)
	AfterSHA     string    `json:"after_sha"`               // sha256 of what the tool wrote
	PatchHash    string    `json:"patch_hash,omitempty"`    // canonical governance or validated range-edit patch hash
	RunID        string    `json:"run_id,omitempty"`        // execution/run that made the change
	CheckpointID string    `json:"checkpoint_id,omitempty"` // workspace turn checkpoint active when it was made
	Verified     bool      `json:"verified,omitempty"`      // a zero-exit verification covered this patch
	Time         time.Time `json:"time"`
	Reverted     bool      `json:"reverted,omitempty"` // already put back
}

type patchHashContextKey struct{}

// WithPatchHash carries the canonical patch fingerprint of the tool call being
// executed. Governance fills it for argument-derived file patches; range-edit
// transactions overwrite it with the validated workspace-edit hash before they
// journal their writes.
func WithPatchHash(ctx context.Context, hash string) context.Context {
	if strings.TrimSpace(hash) == "" {
		return ctx
	}
	return context.WithValue(ctx, patchHashContextKey{}, strings.TrimSpace(hash))
}

// PatchHashFromContext returns the patch fingerprint carried by this execution.
func PatchHashFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	hash, _ := ctx.Value(patchHashContextKey{}).(string)
	return strings.TrimSpace(hash)
}

type runIDContextKey struct{}
type checkpointIDContextKey struct{}

// WithRunID carries the execution/run id into the file-change journal.
func WithRunID(ctx context.Context, id string) context.Context {
	if strings.TrimSpace(id) == "" {
		return ctx
	}
	return context.WithValue(ctx, runIDContextKey{}, strings.TrimSpace(id))
}

// RunIDFromContext returns the execution/run id carried by this execution.
func RunIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(runIDContextKey{}).(string)
	return strings.TrimSpace(id)
}

// WithCheckpointID carries the active per-turn workspace checkpoint into the journal.
func WithCheckpointID(ctx context.Context, id string) context.Context {
	if strings.TrimSpace(id) == "" {
		return ctx
	}
	return context.WithValue(ctx, checkpointIDContextKey{}, strings.TrimSpace(id))
}

// CheckpointIDFromContext returns the turn checkpoint carried by this execution.
func CheckpointIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(checkpointIDContextKey{}).(string)
	return strings.TrimSpace(id)
}

// RevertReport says what a revert did, path by path.
type RevertReport struct {
	CallID    string   `json:"call_id,omitempty"` // the first call that was rolled back
	Restored  []string `json:"restored,omitempty"`
	Removed   []string `json:"removed,omitempty"`   // files the agent had created
	Conflicts []string `json:"conflicts,omitempty"` // changed since the agent wrote them: left alone
	Unsaved   []string `json:"unsaved,omitempty"`   // too large to have been kept: cannot be restored
}

// CheckpointRecord is the durable metadata of one turn checkpoint. It is an
// index coordinate for the file journal, not a claim that the in-memory
// workspace snapshot survived a restart.
type CheckpointRecord struct {
	SessionID    string    `json:"session_id"`
	CheckpointID string    `json:"checkpoint_id"`
	RunID        string    `json:"run_id,omitempty"`
	Time         time.Time `json:"time"`
}

// Journal is the change journal of one workspace, kept under
// <workspace>/.agentgo/changes/<session>/. Use OpenJournal.
type Journal struct {
	dir string
	mu  sync.Mutex
}

var (
	journalsMu sync.Mutex
	journals   = map[string]*Journal{}
)

// OpenJournal returns the journal of workDir; every caller in the process shares one.
func OpenJournal(workDir string) *Journal {
	abs, err := filepath.Abs(workDir)
	if err != nil {
		abs = workDir
	}
	dir := filepath.Join(abs, ".agentgo", "changes")
	key := lockKey(dir)
	journalsMu.Lock()
	defer journalsMu.Unlock()
	if j := journals[key]; j != nil {
		return j
	}
	j := &Journal{dir: dir}
	journals[key] = j
	return j
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]`)

func (j *Journal) sessionDir(sessionID string) string {
	sum := sha256.Sum256([]byte(sessionID))
	name := unsafeName.ReplaceAllString(sessionID, "_")
	if len(name) > 40 {
		name = name[:40]
	}
	return filepath.Join(j.dir, name+"-"+hex.EncodeToString(sum[:3]))
}

func shaHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func (j *Journal) load(dir string) []Change {
	raw, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil {
		return nil
	}
	var cs []Change
	if json.Unmarshal(raw, &cs) != nil {
		return nil
	}
	return cs
}

func (j *Journal) save(dir string, cs []Change) error {
	raw, err := json.Marshal(cs)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(dir, "index.json.tmp")
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "index.json"))
}

func (j *Journal) loadCheckpoints(dir string) []CheckpointRecord {
	raw, err := os.ReadFile(filepath.Join(dir, "checkpoints.json"))
	if err != nil {
		return nil
	}
	var cps []CheckpointRecord
	if json.Unmarshal(raw, &cps) != nil {
		return nil
	}
	return cps
}

func (j *Journal) saveCheckpoints(dir string, cps []CheckpointRecord) error {
	raw, err := json.Marshal(cps)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(dir, "checkpoints.json.tmp")
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "checkpoints.json"))
}

// RecordCheckpoint durably indexes one turn checkpoint with its run. It is best
// effort and never blocks the turn whose metadata it stores.
func (j *Journal) RecordCheckpoint(sessionID, checkpointID, runID string) {
	if j == nil || sessionID == "" || checkpointID == "" {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	dir := j.sessionDir(sessionID)
	cps := j.loadCheckpoints(dir)
	rec := CheckpointRecord{SessionID: sessionID, CheckpointID: strings.TrimSpace(checkpointID), RunID: strings.TrimSpace(runID), Time: time.Now()}
	replaced := false
	for i := range cps {
		if cps[i].CheckpointID == rec.CheckpointID {
			cps[i] = rec
			replaced = true
			break
		}
	}
	if !replaced {
		cps = append(cps, rec)
	}
	for len(cps) > maxJournalChanges {
		cps = cps[1:]
	}
	_ = j.saveCheckpoints(dir, cps)
}

// ListCheckpoints returns the durable turn index, oldest first.
func (j *Journal) ListCheckpoints(sessionID string) []CheckpointRecord {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.loadCheckpoints(j.sessionDir(sessionID))
}

// Record notes a successful change: before is what the file held (ignored when
// existed is false) and after is what the tool wrote. Best effort, it never
// fails the write it describes.
func (j *Journal) Record(sessionID, callID, tool, path string, before []byte, existed bool, after []byte) {
	j.RecordWithPatchHash(sessionID, callID, tool, path, before, existed, after, "")
}

// RecordWithPatchHash is Record with the canonical patch fingerprint attached.
func (j *Journal) RecordWithPatchHash(sessionID, callID, tool, path string, before []byte, existed bool, after []byte, patchHash string) {
	j.RecordWithMetadata(sessionID, callID, tool, path, before, existed, after, ChangeMetadata{PatchHash: patchHash})
}

// ChangeMetadata is the durable index attached to one file mutation.
type ChangeMetadata struct {
	PatchHash    string
	RunID        string
	CheckpointID string
}

// RecordWithMetadata is Record with the canonical patch fingerprint and turn index attached.
func (j *Journal) RecordWithMetadata(sessionID, callID, tool, path string, before []byte, existed bool, after []byte, meta ChangeMetadata) {
	j.recordChange(sessionID, callID, tool, path, before, existed, true, after, meta)
}

// recordChange is Record; keep false notes a change whose previous bytes could not be read.
func (j *Journal) recordChange(sessionID, callID, tool, path string, before []byte, existed, keep bool, after []byte, meta ChangeMetadata) {
	if j == nil || sessionID == "" {
		return
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	dir := j.sessionDir(sessionID)
	cs := j.load(dir)
	seq := 1
	if n := len(cs); n > 0 {
		seq = cs[n-1].Seq + 1
	}
	c := Change{Seq: seq, SessionID: sessionID, CallID: callID, Tool: tool, Path: abs, Existed: existed, Saved: true,
		AfterSHA: shaHex(after), PatchHash: strings.TrimSpace(meta.PatchHash), RunID: strings.TrimSpace(meta.RunID), CheckpointID: strings.TrimSpace(meta.CheckpointID), Time: time.Now()}
	if existed {
		if !keep || len(before) > maxJournalBytes {
			c.Saved = false
		} else if err := os.MkdirAll(dir, 0o755); err != nil || os.WriteFile(filepath.Join(dir, strconv.Itoa(seq)+".before"), before, 0o600) != nil {
			c.Saved = false
		}
	}
	cs = append(cs, c)
	for len(cs) > maxJournalChanges {
		_ = os.Remove(filepath.Join(dir, strconv.Itoa(cs[0].Seq)+".before"))
		cs = cs[1:]
	}
	_ = j.save(dir, cs)
}

// List returns the session's changes, oldest first.
func (j *Journal) List(sessionID string) []Change {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.load(j.sessionDir(sessionID))
}

// MarkPatchesVerified marks every live change carrying one of hashes as covered
// by a successful verification. It returns how many journal rows changed.
func (j *Journal) MarkPatchesVerified(sessionID string, hashes []string) int {
	if j == nil || len(hashes) == 0 {
		return 0
	}
	want := make(map[string]bool, len(hashes))
	for _, h := range hashes {
		if h = strings.TrimSpace(h); h != "" {
			want[h] = true
		}
	}
	if len(want) == 0 {
		return 0
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	dir := j.sessionDir(sessionID)
	cs := j.load(dir)
	changed := 0
	for i := range cs {
		if !cs[i].Reverted && want[cs[i].PatchHash] && !cs[i].Verified {
			cs[i].Verified = true
			changed++
		}
	}
	if changed > 0 {
		_ = j.save(dir, cs)
	}
	return changed
}

// RevertTarget selects where a rollback starts. Exactly one field may be set,
// except CallID may be empty to mean the latest call.
type RevertTarget struct {
	CallID       string
	RunID        string
	CheckpointID string
}

// Revert puts files back, newest change first, from the first change of callID
// onward. callID "" means the latest call only; "all" means everything not yet
// reverted.
func (j *Journal) Revert(sessionID, callID string) (RevertReport, error) {
	return j.RevertTarget(sessionID, RevertTarget{CallID: callID})
}

// RevertTarget rolls back from the first live change matching the selected
// call, run, or turn checkpoint onward. A file whose current bytes are not what
// the tool wrote is a conflict and is left as it is, and so is everything older
// that depended on it.
func (j *Journal) RevertTarget(sessionID string, target RevertTarget) (RevertReport, error) {
	var rep RevertReport
	if j == nil {
		return rep, fmt.Errorf("the change journal is off")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	dir := j.sessionDir(sessionID)
	cs := j.load(dir)
	var live []int // indexes into cs of changes not yet reverted
	for i, c := range cs {
		if !c.Reverted {
			live = append(live, i)
		}
	}
	if len(live) == 0 {
		return rep, fmt.Errorf("nothing to revert: this session has no file changes left to undo")
	}
	from := 0
	switch {
	case target.RunID != "" && target.CheckpointID != "":
		return rep, fmt.Errorf("choose only one rollback target: run_id or checkpoint_id")
	case target.RunID != "":
		from = -1
		for k, i := range live {
			if cs[i].RunID == target.RunID {
				from = k
				break
			}
		}
		if from < 0 {
			return rep, fmt.Errorf("run %q made no file change that can still be undone; use file_changes to list them", target.RunID)
		}
		rep.CallID = cs[live[from]].CallID
	case target.CheckpointID != "":
		from = -1
		for k, i := range live {
			if cs[i].CheckpointID == target.CheckpointID {
				from = k
				break
			}
		}
		if from < 0 {
			return rep, fmt.Errorf("checkpoint %q has no file change that can still be undone; use file_changes to list them", target.CheckpointID)
		}
		rep.CallID = cs[live[from]].CallID
	default:
		switch target.CallID {
		case "all":
			rep.CallID = cs[live[0]].CallID
		case "":
			last := cs[live[len(live)-1]].CallID
			from = len(live) - 1
			for from > 0 && cs[live[from-1]].CallID == last {
				from--
			}
			rep.CallID = last
		default:
			from = -1
			for k, i := range live {
				if cs[i].CallID == target.CallID {
					from = k
					break
				}
			}
			if from < 0 {
				return rep, fmt.Errorf("call %q made no file change that can still be undone; use file_changes to list them", target.CallID)
			}
			rep.CallID = target.CallID
		}
	}
	for k := len(live) - 1; k >= from; k-- {
		c := &cs[live[k]]
		cur, rerr := os.ReadFile(c.Path)
		switch {
		case rerr == nil && shaHex(cur) != c.AfterSHA:
			rep.Conflicts = append(rep.Conflicts, c.Path)
			continue
		case rerr != nil && !os.IsNotExist(rerr):
			rep.Conflicts = append(rep.Conflicts, c.Path)
			continue
		}
		if !c.Existed {
			if rerr == nil {
				if err := os.Remove(c.Path); err != nil {
					rep.Conflicts = append(rep.Conflicts, c.Path)
					continue
				}
			}
			c.Reverted = true
			rep.Removed = append(rep.Removed, c.Path)
			continue
		}
		if !c.Saved {
			rep.Unsaved = append(rep.Unsaved, c.Path)
			continue
		}
		before, err := os.ReadFile(filepath.Join(dir, strconv.Itoa(c.Seq)+".before"))
		if err != nil {
			rep.Unsaved = append(rep.Unsaved, c.Path)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(c.Path), 0o755); err != nil || os.WriteFile(c.Path, before, 0o644) != nil {
			rep.Conflicts = append(rep.Conflicts, c.Path)
			continue
		}
		c.Reverted = true
		rep.Restored = append(rep.Restored, c.Path)
	}
	if err := j.save(dir, cs); err != nil {
		return rep, fmt.Errorf("files were put back but the journal could not be updated: %w", err)
	}
	return rep, nil
}

// Summary renders a report for the model and the user.
func (r RevertReport) Summary() string {
	var b strings.Builder
	list := func(title string, paths []string) {
		if len(paths) == 0 {
			return
		}
		sort.Strings(paths)
		fmt.Fprintf(&b, "%s (%d):\n", title, len(paths))
		for _, p := range paths {
			b.WriteString("  " + p + "\n")
		}
	}
	list("Restored to the version before the change", r.Restored)
	list("Deleted (the agent had created them)", r.Removed)
	list("Left alone: changed since the agent wrote them, undo would lose that work", r.Conflicts)
	list("Cannot be restored: the previous version was too large to keep", r.Unsaved)
	if b.Len() == 0 {
		return "Nothing was changed."
	}
	return strings.TrimRight(b.String(), "\n")
}
