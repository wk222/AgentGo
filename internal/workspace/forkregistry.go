package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// ForkRegistry hands out per-session copy-on-write workspace forks.
// Forks are allocated lazily — a session that never edits anything never
// pays for a copy — and live under <dataDir>/session-forks/<sessionID>.
// The registry itself is in-memory only; LoadCOWFork re-opens whatever
// survived on disk, so a restart does not strand the session's edits.
type ForkRegistry struct {
	mu       sync.Mutex
	base     string
	parent   string
	forks    map[string]*COWFork
	disabled map[string]bool // allocation already failed for this session; don't retry every run
}

// NewForkRegistry prepares a registry forking base into parentDir.
func NewForkRegistry(base, parentDir string) *ForkRegistry {
	return &ForkRegistry{
		base:     base,
		parent:   parentDir,
		forks:    map[string]*COWFork{},
		disabled: map[string]bool{},
	}
}

// ForkFor returns the session's fork, allocating one on first use.
// A nil fork with nil error means the session is opted out or allocation
// previously failed (the caller then falls back to the shared root).
func (r *ForkRegistry) ForkFor(sessionID string) (*COWFork, error) {
	if r == nil || sessionID == "" {
		return nil, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if f, ok := r.forks[sessionID]; ok {
		return f, nil
	}
	if r.disabled[sessionID] {
		return nil, nil
	}
	name := sanitizeForkName(sessionID)
	// Re-open a surviving fork first: the process may have restarted.
	if f, err := LoadCOWFork(r.parent, name); err == nil {
		if samePath(f.Base, r.base) {
			r.forks[sessionID] = f
			return f, nil
		}
		// The workspace moved since the fork was taken: a stale fork merged
		// later would write into a tree it was never diffed against. Drop it.
		_ = f.Remove()
	}
	f, err := ForkCOW(r.base, r.parent, name)
	if err != nil {
		r.disabled[sessionID] = true
		return nil, fmt.Errorf("cow: allocate session workspace: %w", err)
	}
	r.forks[sessionID] = f
	return f, nil
}

// Peek returns the session's fork if one exists, without allocating.
// Unlike ForkFor it does not resurrect forks from disk — used by status and
// merge paths, where allocating a copy just to inspect it would be wasteful.
func (r *ForkRegistry) Peek(sessionID string) *COWFork {
	if r == nil || sessionID == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if f, ok := r.forks[sessionID]; ok {
		return f
	}
	name := sanitizeForkName(sessionID)
	if f, err := LoadCOWFork(r.parent, name); err == nil && samePath(f.Base, r.base) {
		r.forks[sessionID] = f
		return f
	}
	return nil
}

// Forget drops the in-memory handle after the fork was merged or discarded.
// The next ForkFor allocates a fresh fork against the post-merge base.
func (r *ForkRegistry) Forget(sessionID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.forks, sessionID)
	delete(r.disabled, sessionID)
}

func samePath(a, b string) bool {
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return a == b
	}
	if ea, err := filepath.EvalSymlinks(aa); err == nil {
		aa = ea
	}
	if eb, err := filepath.EvalSymlinks(bb); err == nil {
		bb = eb
	}
	return aa == bb
}

func sanitizeForkName(sessionID string) string {
	out := make([]rune, 0, len(sessionID))
	for _, r := range sessionID {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			out = append(out, r)
		default:
			out = append(out, '_')
		}
	}
	if len(out) == 0 {
		return "session"
	}
	if len(out) > 64 {
		out = out[:64]
	}
	return string(out)
}

// ForksParentDir is the conventional location of the session-fork tree.
func ForksParentDir(dataDir string) string {
	return filepath.Join(dataDir, "session-forks")
}

// CleanOrphanedForks removes fork directories whose manifest can no longer be
// read; returns the number removed. Intact forks are never touched here —
// they carry unmerged work.
func CleanOrphanedForks(parentDir string) (int, error) {
	entries, err := os.ReadDir(parentDir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, e := range entries {
		if !e.IsDir() || filepath.Ext(e.Name()) == ".meta" {
			continue
		}
		if _, err := LoadCOWFork(parentDir, e.Name()); err != nil {
			if err := os.RemoveAll(filepath.Join(parentDir, e.Name())); err == nil {
				_ = os.RemoveAll(filepath.Join(parentDir, e.Name()+".meta"))
				removed++
			}
		}
	}
	return removed, nil
}
