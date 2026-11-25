package pathgrant

// Keeping the grants across restarts.
//
// Why: a grant answers "this folder outside the workspace may be used", and the
// person gave that answer by approving a call. Forgetting it at exit means the same
// folder asks again tomorrow, in every new conversation, for as long as the work
// continues — which is exactly the friction that makes a per-call approval policy
// feel wrong. The answer is durable; the safety rules are not relaxed by it.
//
// What stays true after this file:
//   - Forbidden() is still checked on every Grant and every Allowed(), so a
//     folder that must stay closed cannot be granted by writing to the file.
//   - A grant is still per workspace root: the same folder granted for one project
//     does not silently open for another.
//   - The file records when a grant was made, so a stale one can be recognised
//     (and the settings view can show it) instead of looking brand new.

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// grantFileVersion is the on-disk format. A file with another version is ignored
// rather than half-read: the grants are a convenience, and asking again is a
// correct recovery while misreading a future format is not.
const grantFileVersion = 1

// persistedGrant is one line of the file. Root and Path are the resolved
// spellings, so a load can compare them directly.
type persistedGrant struct {
	Root      string `json:"root"`
	Path      string `json:"path"`
	GrantedAt int64  `json:"granted_at"`
}

type grantFile struct {
	Version int              `json:"version"`
	Grants  []persistedGrant `json:"grants"`
}

// grantStore is the file behind a Registry. A nil store keeps everything in
// memory (tests, and any caller that never sets a path).
type grantStore struct {
	mu   sync.Mutex
	path string
}

// SetStoreFile points the registry at a JSON file and loads what is there.
//
// An empty path keeps the registry memory-only, which is what a test or an
// embedded use wants. A file that cannot be read or parsed is logged and
// ignored: losing remembered grants costs one extra prompt, while refusing to
// start would cost the whole session.
func (r *Registry) SetStoreFile(path string) {
	if r == nil {
		return
	}
	if path == "" {
		r.mu.Lock()
		r.store = nil
		r.mu.Unlock()
		return
	}
	st := &grantStore{path: path}
	loaded := loadGrants(path)

	r.mu.Lock()
	r.store = st
	if len(loaded) > 0 {
		for _, g := range loaded {
			rootKey := norm(g.Root)
			// Forbidden is checked at load too: a file edited by hand must not be
			// able to open a folder the program refuses to grant.
			if r.forbiddenLocked(g.Path) != "" {
				log.Printf("[pathgrant] ignoring a remembered grant for a refused location: %s", g.Path)
				continue
			}
			r.grants[rootKey] = append(r.grants[rootKey], g.Path)
		}
	}
	r.mu.Unlock()
}

// loadGrants reads the file, returning nothing on any problem.
func loadGrants(path string) []persistedGrant {
	b, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("[pathgrant] cannot read %s: %v", path, err)
		}
		return nil
	}
	var f grantFile
	if err := json.Unmarshal(b, &f); err != nil {
		log.Printf("[pathgrant] ignoring malformed grant file %s: %v", path, err)
		return nil
	}
	if f.Version != grantFileVersion {
		log.Printf("[pathgrant] ignoring grant file %s with version %d", path, f.Version)
		return nil
	}
	return f.Grants
}

// savedGrants writes every grant the registry holds. The caller holds r.mu.
func (r *Registry) saveLocked() {
	if r.store == nil || r.store.path == "" {
		return
	}
	f := grantFile{Version: grantFileVersion}
	now := time.Now().Unix()
	for root, paths := range r.grants {
		for _, p := range paths {
			f.Grants = append(f.Grants, persistedGrant{Root: root, Path: p, GrantedAt: now})
		}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		log.Printf("[pathgrant] cannot encode grants: %v", err)
		return
	}
	// Write beside the target and rename, so a crash mid-write leaves the previous
	// file intact rather than a truncated one.
	path := r.store.path
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		log.Printf("[pathgrant] cannot create the folder for %s: %v", path, err)
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		log.Printf("[pathgrant] cannot write %s: %v", tmp, err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		log.Printf("[pathgrant] cannot replace %s: %v", path, err)
	}
}
