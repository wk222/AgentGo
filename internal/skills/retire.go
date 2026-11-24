package skills

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// A skill library only helps while it is lived in. Skills the person or the assistant saved pile up,
// each one adds a line to the catalog the model reads every turn, and an old one keeps giving advice
// that nobody has checked for months. So the loader counts how often a workspace skill is activated,
// can list the ones nobody has used for a long time, and can retire one: move it to a folder the
// loader does not read, from where it can be restored. Nothing is deleted.

// DefaultIdleDays is how long a skill may sit unused before a review calls it dormant.
const DefaultIdleDays = 60

// retiredDir is where retired skills go, inside the workspace's own skills folder.
const retiredDir = ".retired"

// Use is how often a skill was activated and when it last was (unix seconds).
type Use struct {
	Count int   `json:"count"`
	Last  int64 `json:"last"`
}

// SetUsageFile names the JSON file the activation counts are kept in. Without one nothing is counted.
func (l *Loader) SetUsageFile(path string) {
	l.mu.Lock()
	l.usageFile = path
	l.mu.Unlock()
}

func (l *Loader) usagePath() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.usageFile
}

// Usage returns the activation counts by skill id.
func (l *Loader) Usage() map[string]Use {
	out := map[string]Use{}
	path := l.usagePath()
	if path == "" {
		return out
	}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &out) // a damaged file counts as "never used", and the next activation rewrites it
	}
	if out == nil {
		out = map[string]Use{}
	}
	return out
}

// RecordUse counts one activation of a workspace skill. Built-in skills are not counted: they are not
// the person's to retire. Best effort: a failure to write must never get in the way of the skill.
func (l *Loader) RecordUse(id string, now time.Time) {
	path := l.usagePath()
	if path == "" {
		return
	}
	if s, ok := l.Get(id); !ok || s.Scope != ScopeWorkspace {
		return
	}
	l.useMu.Lock()
	defer l.useMu.Unlock()
	all := l.Usage()
	u := all[id]
	u.Count++
	u.Last = now.Unix()
	all[id] = u
	raw, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, raw, 0o644) != nil {
		return
	}
	if os.Rename(tmp, path) != nil {
		_ = os.Remove(tmp)
	}
}

// Review is one workspace skill as a periodic clean-up sees it.
type Review struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Uses     int    `json:"uses"`
	LastUsed int64  `json:"last_used,omitempty"` // 0: never activated since counting began
	IdleDays int    `json:"idle_days"`           // days since it was last used, or since it was last edited if never used
	Dormant  bool   `json:"dormant"`
}

// Review lists the workspace skills, the longest idle first. A skill counts as dormant once it has gone
// idleDays (DefaultIdleDays when 0) without being activated; one that was never activated is measured from
// the day its SKILL.md was last edited, so a skill saved yesterday is not dormant yet.
func (l *Loader) Review(now time.Time, idleDays int) []Review {
	if idleDays <= 0 {
		idleDays = DefaultIdleDays
	}
	usage := l.Usage()
	var out []Review
	for _, s := range l.List() {
		if s.Scope != ScopeWorkspace {
			continue
		}
		u := usage[s.ID]
		since := time.Unix(u.Last, 0)
		if u.Last == 0 {
			info, err := os.Stat(filepath.Join(s.Dir, "SKILL.md"))
			if err != nil {
				continue
			}
			since = info.ModTime()
		}
		idle := int(now.Sub(since).Hours() / 24)
		if idle < 0 {
			idle = 0
		}
		out = append(out, Review{ID: s.ID, Name: s.Name, Uses: u.Count, LastUsed: u.Last, IdleDays: idle, Dormant: idle >= idleDays})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IdleDays != out[j].IdleDays {
			return out[i].IdleDays > out[j].IdleDays
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (l *Loader) retiredRoot() string { return filepath.Join(l.root, "skills", retiredDir) }

// Retire moves a workspace skill to the retired folder (skills/.retired/<name>-<date>) and returns where
// it went. The loader no longer reads it; Restore brings it back.
func (l *Loader) Retire(name string, now time.Time) (string, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "skill:")
	s, ok := l.Get("skill:" + name)
	if !ok {
		l.Reload()
		s, ok = l.Get("skill:" + name)
	}
	if !ok {
		return "", fmt.Errorf("no skill named %q", name)
	}
	if s.Scope != ScopeWorkspace || s.Dir == "" {
		return "", fmt.Errorf("%q is built into the program or comes from another folder; only skills saved in this workspace can be retired", name)
	}
	rel, err := filepath.Rel(l.root, s.Dir)
	if err != nil || !filepath.IsLocal(rel) || filepath.Clean(rel) == "." {
		return "", fmt.Errorf("the folder of %q is outside this workspace", name)
	}
	if err := os.MkdirAll(l.retiredRoot(), 0o755); err != nil {
		return "", err
	}
	dest := filepath.Join(l.retiredRoot(), fmt.Sprintf("%s-%s", safeFolder(name), now.Format("20060102")))
	for n := 2; ; n++ { // retiring twice in a day must not overwrite the first
		if _, err := os.Stat(dest); errors.Is(err, os.ErrNotExist) {
			break
		}
		dest = filepath.Join(l.retiredRoot(), fmt.Sprintf("%s-%s-%d", safeFolder(name), now.Format("20060102"), n))
	}
	if err := os.Rename(s.Dir, dest); err != nil {
		return "", err
	}
	l.Reload()
	return dest, nil
}

// Retired lists the names of the skills in the retired folder, newest retirement first.
func (l *Loader) Retired() []string {
	entries, err := os.ReadDir(l.retiredRoot())
	if err != nil {
		return nil
	}
	type item struct {
		name string
		mod  time.Time
	}
	var items []item
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		items = append(items, item{e.Name(), info.ModTime()})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod.After(items[j].mod) })
	names := make([]string, 0, len(items))
	for _, it := range items {
		names = append(names, it.name)
	}
	return names
}

// Restore moves a retired skill back into skills/<name>. `name` is the skill's name or the exact folder
// name shown by Retired; of several retirements of one skill the newest is restored. It refuses when a
// skill of that name is already there, rather than overwrite it.
func (l *Loader) Restore(name string) (string, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "skill:")
	if name == "" {
		return "", errors.New("say which skill to restore")
	}
	var folder string
	for _, f := range l.Retired() { // newest first
		if f == name || retiredBaseName(f) == safeFolder(name) {
			folder = f
			break
		}
	}
	if folder == "" {
		return "", fmt.Errorf("nothing retired under the name %q", name)
	}
	base := retiredBaseName(folder)
	dest := filepath.Join(l.root, "skills", base)
	if _, err := os.Stat(dest); err == nil {
		return "", fmt.Errorf("skills/%s already exists; rename or retire it first", base)
	}
	if err := os.Rename(filepath.Join(l.retiredRoot(), folder), dest); err != nil {
		return "", err
	}
	l.Reload()
	return dest, nil
}

// safeFolder keeps a skill name usable as a folder name.
func safeFolder(name string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r > 127:
			return r
		}
		return '-'
	}, name)
}

// retiredBaseName removes the "-yyyymmdd" or "-yyyymmdd-N" suffix Retire adds.
func retiredBaseName(folder string) string {
	parts := strings.Split(folder, "-")
	for i := len(parts) - 1; i >= 1; i-- {
		p := parts[i]
		if len(p) == 8 && allDigits(p) {
			return strings.Join(parts[:i], "-")
		}
	}
	return folder
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}
