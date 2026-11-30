package workspace

import (
	"agentgo/internal/processutil"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Copy-on-write session workspaces.
//
// Each session can work in a private copy of the workspace instead of the
// shared root, so parallel sessions never see each other's half-finished
// edits. The fork starts as a full copy of the base — which makes deletions
// detectable later (present in base, missing in fork) — and carries a
// manifest of the base state at fork time, so merge-back can tell three
// things apart per path:
//
//   - unchanged in base since the fork: safe to apply the session's version
//   - changed in base since the fork AND changed in the fork: conflict
//   - changed only in base: keep the base version, the session never touched it
//
// Copy strategy: copy-on-write clones where the filesystem supports them
// (cp --reflink on btrfs/xfs/btrfs, cp -c on APFS), falling back to a plain
// copy. overlayfs was considered and rejected: the merged view only exists
// inside the mount namespace that created it, so every command of the
// session would have to run inside that namespace — a much more invasive
// change than a copy, for a workspace that is usually a few dozen MB.
//
// .git and other heavy or stateful directories are never copied: the fork
// is for the agent's file edits, not a git clone. VCS operations keep
// happening in the base workspace (or not at all); the diff that matters
// is file content.

// cowMetaFile is the manifest written into the fork's metadata directory.
const cowMetaFile = "cow-manifest.json"

// SkipDir reports whether dir should be excluded from fork copies and diffs.
func cowSkipDir(name string) bool {
	switch name {
	case ".git", "node_modules", ".agentgo-forks", "__pycache__", ".hg", ".svn":
		return true
	}
	return false
}

type cowManifest struct {
	Base      string                 `json:"base"`
	CreatedAt time.Time              `json:"created_at"`
	Strategy  string                 `json:"strategy"`
	Files     map[string]cowFileStat `json:"files"` // base state at fork time, keyed by slash-relative path
}

type cowFileStat struct {
	Size  int64  `json:"size"`
	Hash  string `json:"hash"` // sha256 of content; empty for files larger than the hash budget
	Mtime int64  `json:"mtime"`
}

// hashBudgetBytes caps per-file hashing work during manifest and diff scans.
// Files larger than this are compared by size+mtime only.
const hashBudgetBytes = 32 << 20

// COWFork is one session's private copy of a workspace.
type COWFork struct {
	Base     string `json:"base"`     // shared workspace root the fork was taken from
	Dir      string `json:"dir"`      // the session-facing writable copy
	MetaDir  string `json:"meta_dir"` // manifest lives here, outside Dir so it survives edits
	Strategy string `json:"strategy"` // "reflink" or "copy"
}

// ForkCOW creates a private copy of base inside parentDir/<name> and writes
// the base-state manifest into parentDir/<name>.meta. parentDir must be
// outside base (otherwise the copy recurses).
func ForkCOW(base, parentDir, name string) (*COWFork, error) {
	baseAbs, err := NormalizeRoot(base)
	if err != nil {
		return nil, err
	}
	parentAbs, err := filepath.Abs(parentDir)
	if err != nil {
		return nil, err
	}
	if rel, err := filepath.Rel(baseAbs, parentAbs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("cow: fork parent %s must not live inside the workspace %s", parentAbs, baseAbs)
	}
	if err := os.MkdirAll(parentAbs, 0o755); err != nil {
		return nil, err
	}
	dir := filepath.Join(parentAbs, name)
	metaDir := filepath.Join(parentAbs, name+".meta")
	if _, err := os.Stat(dir); err == nil {
		return nil, fmt.Errorf("cow: fork directory already exists: %s", dir)
	}

	strategy, err := copyTree(baseAbs, dir)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("cow: copy workspace: %w", err)
	}
	manifest, err := scanTree(baseAbs)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("cow: scan base: %w", err)
	}
	manifest.Base = baseAbs
	manifest.CreatedAt = time.Now()
	manifest.Strategy = strategy
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(metaDir, cowMetaFile), raw, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		_ = os.RemoveAll(metaDir)
		return nil, err
	}
	return &COWFork{Base: baseAbs, Dir: dir, MetaDir: metaDir, Strategy: strategy}, nil
}

// LoadCOWFork re-opens an existing fork from its directory names.
func LoadCOWFork(parentDir, name string) (*COWFork, error) {
	dir := filepath.Join(parentDir, name)
	metaDir := filepath.Join(parentDir, name+".meta")
	raw, err := os.ReadFile(filepath.Join(metaDir, cowMetaFile))
	if err != nil {
		return nil, fmt.Errorf("cow: read manifest: %w", err)
	}
	var m cowManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("cow: parse manifest: %w", err)
	}
	return &COWFork{Base: m.Base, Dir: dir, MetaDir: metaDir, Strategy: m.Strategy}, nil
}

// Remove deletes the fork copy and its metadata. The base is never touched.
func (f *COWFork) Remove() error {
	err1 := os.RemoveAll(f.Dir)
	err2 := os.RemoveAll(f.MetaDir)
	if err1 != nil {
		return err1
	}
	return err2
}

// COWChangeKind classifies one path of a fork-vs-base diff.
type COWChangeKind string

const (
	COWAdded     COWChangeKind = "added"      // exists only in the fork
	COWModified  COWChangeKind = "modified"   // differs between fork and base
	COWDeleted   COWChangeKind = "deleted"    // present in base, removed in the fork
	COWConflict  COWChangeKind = "conflict"   // changed in both since the fork
	COWBaseMoved COWChangeKind = "base_moved" // changed only in base; informational, never applied
)

// COWChange is one differing path. Content hashes let callers preview.
type COWChange struct {
	Path string        `json:"path"`
	Kind COWChangeKind `json:"kind"`
}

// Diff compares the fork against the base using the fork-time manifest.
// Ordering is stable (sorted by path).
func (f *COWFork) Diff() ([]COWChange, error) {
	manifest, err := f.manifest()
	if err != nil {
		return nil, err
	}
	nowBase, err := scanTree(f.Base)
	if err != nil {
		return nil, fmt.Errorf("cow: scan base: %w", err)
	}
	nowFork, err := scanTree(f.Dir)
	if err != nil {
		return nil, fmt.Errorf("cow: scan fork: %w", err)
	}
	paths := map[string]struct{}{}
	for p := range nowBase.Files {
		paths[p] = struct{}{}
	}
	for p := range nowFork.Files {
		paths[p] = struct{}{}
	}
	var out []COWChange
	for p := range paths {
		forkStat, forkHas := nowFork.Files[p]
		curBase, baseHas := nowBase.Files[p]
		orig, existedAtFork := manifest.Files[p]

		// Did the fork itself move this path, relative to what the copy started as?
		forkTouched := forkHas != existedAtFork ||
			(forkHas && existedAtFork && !sameStat(orig, forkStat))
		// Did the base move since the fork was taken?
		baseMoved := baseHas != existedAtFork ||
			(baseHas && existedAtFork && !sameStat(orig, curBase))

		switch {
		case forkTouched && baseMoved:
			out = append(out, COWChange{Path: p, Kind: COWConflict})
		case !forkTouched && baseMoved:
			out = append(out, COWChange{Path: p, Kind: COWBaseMoved})
		case !forkTouched:
			// identical on both sides: no change at all
		case !forkHas:
			out = append(out, COWChange{Path: p, Kind: COWDeleted})
		case !existedAtFork:
			out = append(out, COWChange{Path: p, Kind: COWAdded})
		default:
			out = append(out, COWChange{Path: p, Kind: COWModified})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// MergeResult reports what Merge applied.
type MergeResult struct {
	Applied   []COWChange `json:"applied"`
	Conflicts []COWChange `json:"conflicts"` // left untouched in both trees
}

// Merge applies every non-conflicting fork change back into the base.
// Conflicting paths are reported and skipped — nothing is overwritten when
// both sides moved. Merge is idempotent for the paths it applied.
func (f *COWFork) Merge() (*MergeResult, error) {
	diff, err := f.Diff()
	if err != nil {
		return nil, err
	}
	res := &MergeResult{}
	for _, c := range diff {
		switch c.Kind {
		case COWConflict:
			res.Conflicts = append(res.Conflicts, c)
		case COWAdded, COWModified:
			src := filepath.Join(f.Dir, filepath.FromSlash(c.Path))
			dst := filepath.Join(f.Base, filepath.FromSlash(c.Path))
			if err := copyFile(src, dst); err != nil {
				return res, fmt.Errorf("cow: merge %s: %w", c.Path, err)
			}
			res.Applied = append(res.Applied, c)
		case COWDeleted:
			if err := os.Remove(filepath.Join(f.Base, filepath.FromSlash(c.Path))); err != nil && !os.IsNotExist(err) {
				return res, fmt.Errorf("cow: merge delete %s: %w", c.Path, err)
			}
			res.Applied = append(res.Applied, c)
		}
	}
	return res, nil
}

func (f *COWFork) manifest() (*cowManifest, error) {
	raw, err := os.ReadFile(filepath.Join(f.MetaDir, cowMetaFile))
	if err != nil {
		return nil, fmt.Errorf("cow: read manifest: %w", err)
	}
	var m cowManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("cow: parse manifest: %w", err)
	}
	return &m, nil
}

func sameStat(a, b cowFileStat) bool {
	if a.Size != b.Size {
		return false
	}
	if a.Hash != "" && b.Hash != "" {
		return a.Hash == b.Hash
	}
	// Hash budget exceeded on at least one side: size+mtime is the best available signal.
	return a.Mtime == b.Mtime
}

// scanTree walks root and stats every regular file, skipping noise directories.
func scanTree(root string) (*cowManifest, error) {
	m := &cowManifest{Files: map[string]cowFileStat{}}
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if path != root && cowSkipDir(info.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		st := cowFileStat{Size: info.Size(), Mtime: info.ModTime().UnixNano()}
		if info.Size() <= hashBudgetBytes {
			if h, err := hashFile(path); err == nil {
				st.Hash = h
			}
		}
		m.Files[filepath.ToSlash(rel)] = st
		return nil
	})
	return m, err
}

func hashFile(path string) (string, error) {
	fh, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer fh.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(fh, hashBudgetBytes)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// copyTree copies root into dst, preferring copy-on-write clones.
// Returns the strategy actually used.
func copyTree(root, dst string) (string, error) {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return "", err
	}
	if runtime.GOOS != "windows" {
		if reflinkCopyTree(root, dst) == nil {
			if err := pruneSkippedDirs(dst); err != nil {
				return "", err
			}
			return "reflink", nil
		}
	}
	// Portable floor: walk and copy file by file (skips noise as it goes).
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if info.IsDir() {
			if path != root && cowSkipDir(info.Name()) {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), info.Mode().Perm())
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		return copyFile(path, filepath.Join(dst, rel))
	})
	if err != nil {
		return "", err
	}
	return "copy", nil
}

// reflinkCopyTree shells out to the platform's copy-on-write clone.
// Excludes are not supported by cp, so skipped dirs are pruned afterwards.
func reflinkCopyTree(root, dst string) error {
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		cmd = exec.Command("cp", "-c", "-R", root+"/.", dst)
	} else {
		cmd = exec.Command("cp", "--reflink=auto", "-a", root+"/.", dst)
	}
	processutil.HideWindow(cmd)
	return cmd.Run()
}

func pruneSkippedDirs(dir string) error {
	for _, name := range []string{".git", "node_modules", "__pycache__", ".hg", ".svn"} {
		// These can nest at any depth; a full walk finds them all.
		err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() && info.Name() == name && path != dir {
				if err := os.RemoveAll(path); err != nil {
					return err
				}
				return filepath.SkipDir
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	// Keep mtimes aligned so sameStat can use them for large files.
	return os.Chtimes(dst, time.Now(), info.ModTime())
}
