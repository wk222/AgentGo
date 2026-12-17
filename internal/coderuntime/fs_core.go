package coderuntime

// The file tools (view, write, edit, multiedit) share one small engine: a
// per-session record of what was viewed, a freshness check against it, and a
// single persist step that every mutation goes through (secret guard,
// approval, backup, write, journal). Approval is one hook (FSOptions.Approve);
// the governance layer above is the real gate.

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultReadLimit is how many lines view returns when limit is not given.
	DefaultReadLimit = 200
	// MaxViewSize caps the bytes one view call may return.
	MaxViewSize = 200 * 1024
	// MaxLineLength truncates very long lines in view output.
	MaxLineLength = 2000
)

// FSRequest is what Approve is asked about.
type FSRequest struct {
	SessionID   string
	CallID      string
	Tool        string // view | write | edit | multiedit
	Action      string // read | write
	Path        string // absolute
	Description string
	// DryRun marks a preview: the call would change Path but nothing is written.
	// Approval still runs, because seeing a preview is not permission to write.
	DryRun bool
}

// FSOptions configures NewFSTools.
type FSOptions struct {
	WorkDir string
	// Approve gates reads outside WorkDir and every write. nil allows all.
	Approve func(ctx context.Context, req FSRequest) bool
	// AfterChange runs after a successful write/edit and returns text (for
	// example language-server diagnostics) appended to the tool result.
	AfterChange func(ctx context.Context, sessionID, callID, path string) string
	// OnRead runs after a successful view, e.g. to warm up a language server.
	OnRead func(ctx context.Context, path string)
	// BackupDir receives a copy of a file's previous bytes before an overwrite.
	// Empty means <WorkDir>/.agentgo/overwrite-backups.
	BackupDir string
	// DisableBackup turns the pre-overwrite backup off.
	DisableBackup bool
	// Journal, when set, records every successful write/edit/multiedit so a
	// session's file changes can be listed and undone (see journal.go).
	Journal *Journal
	// DisableSecretGuard lets the agent write credential-shaped content.
	// AGENTGO_ALLOW_SECRET_WRITES=1 does the same without code changes.
	DisableSecretGuard bool
	// ReadLimit is how many lines view returns when the model gives no limit.
	// Zero means DefaultReadLimit.
	ReadLimit int
}

// readLimit is the number of lines view shows by default.
func (o FSOptions) readLimit() int {
	if o.ReadLimit > 0 {
		return o.ReadLimit
	}
	return DefaultReadLimit
}

type fsTools struct {
	opts FSOptions
	root string

	viewedMu sync.Mutex
	viewed   map[string]fileFingerprint // session + path -> the file fingerprint when it was last viewed

	// locks serialises the check-approve-write sequence on one file (fs_lock.go).
	locks pathLocks
}

// NewFSTools returns the view, write, edit and multiedit tools (plus the
// change-journal tools when a journal is configured).
func NewFSTools(opts FSOptions) []Tool {
	return newFSTools(opts).tools()
}

// NewFSToolsWithRangeEditApplier returns the file tools together with the
// transaction primitive used by structured refactoring tools such as
// lsp_rename. The applier is part of the same fsTools instance, so writes keep
// the same approval, backup, journal, freshness and diagnostics behaviour.
func NewFSToolsWithRangeEditApplier(opts FSOptions) ([]Tool, RangeEditApplier) {
	t := newFSTools(opts)
	return t.tools(), t.applyRangeEdits
}

func newFSTools(opts FSOptions) *fsTools {
	t := &fsTools{opts: opts, viewed: map[string]fileFingerprint{}}
	t.root, _ = filepath.Abs(opts.WorkDir)
	switch {
	case opts.DisableBackup:
		t.opts.BackupDir = ""
	case opts.BackupDir == "":
		t.opts.BackupDir = filepath.Join(t.root, ".agentgo", "overwrite-backups")
	}
	return t
}

func (t *fsTools) tools() []Tool {
	out := []Tool{t.viewTool(), t.writeTool(), t.editTool(), t.multiEditTool(), t.multiFileEditTool(), t.applyPatchTool()}
	if t.opts.Journal != nil {
		out = append(out, t.changesTool(), t.revertTool())
	}
	return out
}

func (t *fsTools) approve(ctx context.Context, r FSRequest) bool {
	return t.opts.Approve == nil || t.opts.Approve(ctx, r)
}

// resolve anchors a model-supplied path at the workspace. A leading slash counts
// as absolute on every OS: models write POSIX-style paths on Windows too.
func (t *fsTools) resolve(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	if runtime.GOOS == "windows" && strings.HasPrefix(filepath.ToSlash(p), "/") {
		return p
	}
	return filepath.Join(t.opts.WorkDir, p)
}

func (t *fsTools) outsideWorkDir(abs string) bool {
	a, err := filepath.Abs(abs)
	if err != nil {
		return true
	}
	rel, err := filepath.Rel(t.root, a)
	return err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// --- what the session has viewed ---------------------------------------------

func viewKey(sessionID, path string) string { return sessionID + "\x00" + filepath.Clean(path) }

type fileFingerprint struct {
	modTime time.Time
	size    int64
	sum     [sha256.Size]byte
}

func fingerprint(info os.FileInfo) fileFingerprint {
	return fileFingerprint{modTime: info.ModTime(), size: info.Size()}
}

func fingerprintContents(path string, info os.FileInfo) fileFingerprint {
	f := fingerprint(info)
	if b, err := os.ReadFile(path); err == nil {
		f.sum = sha256.Sum256(b)
	}
	return f
}

func (t *fsTools) markViewed(sessionID, path string) {
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	t.viewedMu.Lock()
	t.viewed[viewKey(sessionID, path)] = fingerprintContents(path, info)
	t.viewedMu.Unlock()
}

func (t *fsTools) viewedFingerprint(sessionID, path string) (fileFingerprint, bool) {
	t.viewedMu.Lock()
	defer t.viewedMu.Unlock()
	seen, ok := t.viewed[viewKey(sessionID, path)]
	return seen, ok
}

// verifyFresh refuses a change to a file the session never viewed or whose
// contents moved on disk since the view. Size and high-precision mtime are the
// fast check; the hash catches same-size writes inside the filesystem timestamp
// granularity.
func (t *fsTools) verifyFresh(sessionID, path string, info os.FileInfo) *ToolResult {
	seen, ok := t.viewedFingerprint(sessionID, path)
	if !ok {
		r := neverViewed(path)
		return &r
	}
	if now := fingerprintContents(path, info); now != seen {
		r := changedAfterView(path, now.modTime, seen.modTime)
		return &r
	}
	return nil
}

// --- line endings ------------------------------------------------------------

// splitEOL returns text with LF endings and whether it used CRLF.
func splitEOL(s string) (text string, crlf bool) {
	if strings.Contains(s, "\r\n") {
		return strings.ReplaceAll(s, "\r\n", "\n"), true
	}
	return s, false
}

// splitLinesEOL splits text without inventing a line after a trailing newline.
// endings[i] is the terminator of lines[i], or "" for an unterminated final line.
func splitLinesEOL(s string) (lines, endings []string) {
	for len(s) > 0 {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			lines = append(lines, strings.TrimSuffix(s, "\r"))
			endings = append(endings, "")
			return lines, endings
		}
		line, eol := s[:i], "\n"
		if strings.HasSuffix(line, "\r") {
			line = strings.TrimSuffix(line, "\r")
			eol = "\r\n"
		}
		lines = append(lines, line)
		endings = append(endings, eol)
		s = s[i+1:]
	}
	return lines, endings
}

func dominantEOL(endings []string) string {
	crlf, lf := 0, 0
	for _, e := range endings {
		if e == "\r\n" {
			crlf++
		} else if e == "\n" {
			lf++
		}
	}
	if crlf > lf {
		return "\r\n"
	}
	return "\n"
}

// restoreLineEndings gives unchanged lines their original terminator. Changed
// or added lines use the file's dominant terminator. Small files use the
// existing line LCS; large files use exact prefix/suffix alignment to avoid
// quadratic memory while covering the normal local-edit case.
func restoreLineEndings(beforeLF, afterLF, raw string) string {
	afterLines, _ := splitLinesEOL(afterLF)
	rawLines, rawEndings := splitLinesEOL(raw)
	if len(afterLines) == 0 || len(rawLines) == 0 {
		return afterLF
	}
	dominant := dominantEOL(rawEndings)
	use := make([]string, len(afterLines))
	for i := range use {
		use[i] = dominant
	}
	if len(rawLines) <= diffMaxLines && len(afterLines) <= diffMaxLines && len(raw) <= diffMaxBytes && len(afterLF) <= diffMaxBytes {
		oi, ni := 0, 0
		for _, op := range diffOps(rawLines, afterLines) {
			switch op.kind {
			case opKeep:
				if oi < len(rawEndings) && ni < len(use) {
					use[ni] = rawEndings[oi]
				}
				oi++
				ni++
			case opDel:
				oi++
			case opAdd:
				ni++
			}
		}
	} else {
		prefix := 0
		for prefix < len(rawLines) && prefix < len(afterLines) && rawLines[prefix] == afterLines[prefix] {
			use[prefix] = rawEndings[prefix]
			prefix++
		}
		suffix := 0
		for suffix < len(rawLines)-prefix && suffix < len(afterLines)-prefix && rawLines[len(rawLines)-1-suffix] == afterLines[len(afterLines)-1-suffix] {
			use[len(use)-1-suffix] = rawEndings[len(rawEndings)-1-suffix]
			suffix++
		}
	}
	terminated := strings.HasSuffix(afterLF, "\n")
	var b strings.Builder
	b.Grow(len(afterLF) + len(afterLines))
	for i, line := range afterLines {
		b.WriteString(line)
		e := use[i]
		if i == len(afterLines)-1 && !terminated {
			e = ""
		} else if e == "" {
			e = dominant
		}
		b.WriteString(e)
	}
	return b.String()
}

// --- the one mutation path ---------------------------------------------------

// change describes one file mutation, after the checks on the old contents.
type change struct {
	tool    string // view-facing tool name for approval and the journal
	path    string
	desc    string // shown to the approver
	before  []byte // the previous bytes, when they could be read
	existed bool
	readOK  bool // before holds the file's real previous bytes
	after   []byte
	// dryRun makes persist stop before touching the disk and hand the caller a
	// preview instead (see PreviewChange).
	dryRun bool
}

// PreviewChange describes what a dry-run call would have done, without doing it.
type PreviewChange struct {
	Path    string
	Existed bool
	Added   int
	Removed int
	Diff    string
	// Message is the one-line summary the tool returns to the model.
	Message string
}

// persist is where every mutation lands: secret guard, approval, parent
// directories, backup, write, journal and the "viewed" mark. refusal is
// non-nil when the change was not made for a reason the model should see.
//
// c.dryRun stops after the read-only checks: the caller gets the diff it would
// have produced, and nothing on disk changes (no parent folders, no backup, no
// journal entry, no "viewed" mark). Every check a real write would face still
// runs, so a dry run answers "would this be allowed, and what would it look
// like", not "pretend everything is fine".
func (t *fsTools) persist(ctx context.Context, sessionID, callID string, c change) (note string, refusal *ToolResult, err error) {
	if r := t.guardContent(c.path, string(c.before), string(c.after)); r != nil {
		return "", r, nil
	}
	req := FSRequest{SessionID: sessionID, CallID: callID, Tool: c.tool, Action: "write", Path: c.path, Description: c.desc, DryRun: c.dryRun}
	if !t.approve(ctx, req) {
		r := errResult(refusedByUser)
		return "", &r, nil
	}
	if c.dryRun {
		// Nothing below this point runs: the preview is the whole result.
		return "", nil, nil
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return "", nil, fmt.Errorf("cannot create the parent folders of %s: %w", c.path, err)
	}
	saved := ""
	if c.existed {
		saved = t.backupBeforeOverwrite(c.path)
	}
	if err := os.WriteFile(c.path, c.after, 0o644); err != nil {
		return "", nil, fmt.Errorf("cannot write %s: %w", c.path, err)
	}
	t.record(ctx, sessionID, callID, c)
	t.markViewed(sessionID, c.path)
	return backupNote(saved), nil, nil
}

// record journals a change. A file whose previous bytes were never read is
// journalled as not restorable.
func (t *fsTools) record(ctx context.Context, sessionID, callID string, c change) {
	j := t.opts.Journal
	if j == nil {
		return
	}
	meta := ChangeMetadata{PatchHash: PatchHashFromContext(ctx), RunID: RunIDFromContext(ctx), CheckpointID: CheckpointIDFromContext(ctx)}
	if c.existed && !c.readOK {
		j.recordChange(sessionID, callID, c.tool, c.path, nil, true, false, c.after, meta)
		return
	}
	j.RecordWithMetadata(sessionID, callID, c.tool, c.path, c.before, c.existed, c.after, meta)
}

func (t *fsTools) afterChange(ctx context.Context, sessionID, callID, path string) string {
	if t.opts.AfterChange == nil {
		return ""
	}
	return t.opts.AfterChange(ctx, sessionID, callID, path)
}
