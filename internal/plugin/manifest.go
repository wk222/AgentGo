package plugin

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// A plugin list on disk answers a question the binary cannot: which plugins this installation runs,
// and with what settings. Without it the set is whatever happened to be compiled in, so a person can
// turn one off but cannot say "run these, with these options", and cannot see the list without
// reading Go code.
//
// This is not a loader for arbitrary code. Every entry names a plugin the binary already knows how to
// build — the manifest chooses and configures, it does not introduce new code. Loading code from disk
// would be a different decision with a different risk: a single-binary desktop app that executes
// whatever it finds in a folder has given up the property that its behaviour is what shipped. What
// comes from disk is the composition.
//
// The file is optional. No file means the built-in list, which is what every existing install has.

// ManifestEntry is one plugin's presence and settings.
type ManifestEntry struct {
	// Name is the plugin's registered name. Required.
	Name string `json:"name"`
	// Disabled keeps the plugin out of the tree without removing the entry, so a person can turn it
	// back on without remembering its name.
	Disabled bool `json:"disabled,omitempty"`
	// Settings is handed to the plugin as-is. Each plugin reads the keys it knows and ignores the
	// rest, so one file can carry settings for plugins this build does not have — which is what makes
	// a shared or copied manifest survive a version change.
	Settings map[string]any `json:"settings,omitempty"`
	// Note is for the person reading the file later.
	Note string `json:"note,omitempty"`
}

// Manifest is the whole file.
type Manifest struct {
	// Version is the manifest format version. A future format bump can migrate rather than guess.
	Version int             `json:"version,omitempty"`
	Plugins []ManifestEntry `json:"plugins"`
	// Source is where this was read from. Not part of the file; filled in by Load so a dump can say
	// which manifest is in effect.
	Source string `json:"-"`
}

// ManifestFileName is the file inside the data directory.
const ManifestFileName = "plugins.json"

// LoadManifest reads the manifest at path. A missing file returns an empty manifest and no error: the
// caller's fallback is the built-in list, and a first run has no file.
//
// A file that exists but cannot be parsed is an error, not an empty manifest. Silently ignoring a
// broken manifest would run a composition nobody wrote, which is worse than refusing to start with a
// message naming the file.
func LoadManifest(path string) (Manifest, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return Manifest{}, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Manifest{}, nil
		}
		return Manifest{}, fmt.Errorf("plugin manifest %s: %w", path, err)
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return Manifest{}, fmt.Errorf("plugin manifest %s: %w", path, err)
	}
	if err := m.validate(); err != nil {
		return Manifest{}, fmt.Errorf("plugin manifest %s: %w", path, err)
	}
	m.Source = path
	return m, nil
}

// validate rejects a manifest that cannot mean what it says. A duplicate name is the one real case:
// two entries for one plugin would make "is it disabled" answerable two ways.
func (m Manifest) validate() error {
	seen := map[string]struct{}{}
	for i, e := range m.Plugins {
		name := strings.TrimSpace(e.Name)
		if name == "" {
			return fmt.Errorf("entry %d has no name", i)
		}
		if _, dup := seen[name]; dup {
			return fmt.Errorf("entry %d repeats %q", i, name)
		}
		seen[name] = struct{}{}
	}
	return nil
}

// Entry returns one plugin's entry.
func (m Manifest) Entry(name string) (ManifestEntry, bool) {
	for _, e := range m.Plugins {
		if e.Name == name {
			return e, true
		}
	}
	return ManifestEntry{}, false
}

// Disables reports whether the manifest turns this plugin off.
func (m Manifest) Disables(name string) bool {
	e, ok := m.Entry(name)
	return ok && e.Disabled
}

// Names lists the entries in file order, for a dump.
func (m Manifest) Names() []string {
	out := make([]string, 0, len(m.Plugins))
	for _, e := range m.Plugins {
		out = append(out, e.Name)
	}
	return out
}

// Settings returns one plugin's settings, or nil.
func (m Manifest) Settings(name string) map[string]any {
	if e, ok := m.Entry(name); ok {
		return e.Settings
	}
	return nil
}

// Missing returns the manifest entries naming a plugin the caller does not have. A manifest that
// travels between installs will mention plugins one of them lacks, and reporting that is the
// difference between "it did nothing" and "it named something this build does not have".
func (m Manifest) Missing(known []string) []string {
	have := make(map[string]struct{}, len(known))
	for _, k := range known {
		have[k] = struct{}{}
	}
	var out []string
	for _, e := range m.Plugins {
		if _, ok := have[e.Name]; !ok {
			out = append(out, e.Name)
		}
	}
	sort.Strings(out)
	return out
}

// Save writes the manifest, creating the directory. It writes to a temporary file and renames, so a
// crash leaves either the old file or the new one and never a half-written list.
func (m Manifest) Save(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("plugin manifest: empty path")
	}
	if m.Version == 0 {
		m.Version = 1
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ManifestPath is where the manifest lives in a data directory.
func ManifestPath(dataDir string) string {
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, ManifestFileName)
}
