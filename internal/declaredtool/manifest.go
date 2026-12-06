package declaredtool

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Tools live in one file next to the plugin manifest: the person editing a capability and the person
// editing the composition are the same person, and two files in two places means one of them is stale.
const ToolsFileName = "tools.json"

// ToolsManifest is the whole file.
type ToolsManifest struct {
	// Version is the format version, stamped on save.
	Version int            `json:"version,omitempty"`
	Tools   []DeclaredTool `json:"tools"`
	// Source is where this was read from; filled in by Load so a dump can name the file.
	Source string `json:"-"`
}

// ToolsPath is where the file lives in a data directory.
func ToolsPath(dataDir string) string {
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, ToolsFileName)
}

// LoadTools reads the declarations at path. A missing file is empty and no error: a first run has none,
// and the built-in tools do not need this file to exist.
//
// A file that exists but cannot be parsed is an error, for the same reason the plugin manifest's is: a
// broken file that silently yields nothing would run a set of tools nobody wrote.
func LoadTools(path string) (ToolsManifest, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return ToolsManifest{}, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ToolsManifest{}, nil
		}
		return ToolsManifest{}, fmt.Errorf("tools manifest %s: %w", path, err)
	}
	var m ToolsManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return ToolsManifest{}, fmt.Errorf("tools manifest %s: %w", path, err)
	}
	m.Source = path
	return m, nil
}

// Save writes the file atomically, so a crash leaves the old file or the new one.
func (m ToolsManifest) Save(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("tools manifest: empty path")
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

// Enabled returns the declarations that should be offered, in file order. A disabled declaration is kept
// in the file but not returned.
func (m ToolsManifest) Enabled() []DeclaredTool {
	out := make([]DeclaredTool, 0, len(m.Tools))
	for _, t := range m.Tools {
		if t.Disabled {
			continue
		}
		out = append(out, t)
	}
	return out
}

// Names lists every declared name, for a dump.
func (m ToolsManifest) Names() []string {
	out := make([]string, 0, len(m.Tools))
	for _, t := range m.Tools {
		out = append(out, t.Name)
	}
	return out
}

// LoadResult is what loading produced: the tools that can be used, and everything that could not.
//
// Both halves matter. A declaration that failed must be reported, not dropped: the person who wrote it
// needs to know why the tool is missing, and "it did not appear" is not an explanation.
type LoadResult struct {
	Tools []*Tool
	// Problems maps a tool name to why it could not be used.
	Problems map[string]string
	// Duplicates names declarations that appeared more than once.
	Duplicates []string
	// Source is the file these came from, empty when there was none.
	Source string
}

// Load reads the file and builds every tool that validates. It never fails for one bad declaration: one
// bad entry must not remove the others, which is the same rule the plugin host follows for a failed
// plugin.
func Load(dataDir string) LoadResult {
	path := ToolsPath(dataDir)
	m, err := LoadTools(path)
	if err != nil {
		// A broken file is reported as one problem rather than as zero tools with no reason.
		return LoadResult{Problems: map[string]string{"(file)": err.Error()}}
	}
	return CompileManifest(m)
}

// CompileManifest validates and compiles an in-memory ToolsManifest using the same governance
// checks as Load. Used by both tools.json and composable extension packs.
func CompileManifest(m ToolsManifest) LoadResult {
	result := LoadResult{
		Problems: map[string]string{},
		Source:   m.Source,
	}

	problems, dups := ValidateManifest(m.Tools)
	for name, why := range problems {
		result.Problems[name] = why
	}
	result.Duplicates = dups
	for _, dup := range dups {
		result.Problems[dup] = "declared more than once; only the first is used"
	}

	seen := map[string]struct{}{}
	for _, decl := range m.Enabled() {
		name := strings.TrimSpace(decl.Name)
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		if _, bad := problems[name]; bad {
			continue
		}
		tool, err := NewTool(decl)
		if err != nil {
			result.Problems[name] = err.Error()
			continue
		}
		result.Tools = append(result.Tools, tool)
	}
	return result
}

// Names sorted, for a stable dump.
func (r LoadResult) Names() []string {
	out := make([]string, 0, len(r.Tools))
	for _, t := range r.Tools {
		out = append(out, t.Declaration().Name)
	}
	sort.Strings(out)
	return out
}

// ProblemNames sorted, so a dump does not reorder itself between runs.
func (r LoadResult) ProblemNames() []string {
	out := make([]string, 0, len(r.Problems))
	for name := range r.Problems {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
