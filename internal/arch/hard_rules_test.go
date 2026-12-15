package arch_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"agentgo/internal/arch"
)

// TestHardRules enforces the dependency rules documented in ARCHITECTURE.md: only the assembly,
// the entrypoints and the embeddable host may import bridge, and an asset package may not import
// the agent. The scan covers every tree that holds Go code, not only internal/.
func TestHardRules(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	var violations []string

	for _, top := range []string{"internal", "pkg", "cmd", "products", "mods"} {
		_ = filepath.WalkDir(filepath.Join(root, top), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			dir := filepath.ToSlash(filepath.Dir(rel))
			srcPkg := pathToInternalPkg(rel)
			f, perr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if perr != nil {
				return nil
			}
			for _, imp := range f.Imports {
				target := strings.Trim(imp.Path.Value, `"`)
				if target == "agentgo/internal/bridge" && !arch.BridgeImporters[dir] {
					violations = append(violations, rel+": must not import bridge ("+dir+" is not in arch.BridgeImporters)")
				}
				if target == "agentgo/internal/agent" {
					switch srcPkg {
					case "apps", "workflow", "tools":
						violations = append(violations, rel+": asset package must not import agent")
					case "agent", "":
						// the agent itself, and entrypoints that drive it
					}
				}
			}
			return nil
		})
	}

	sort.Strings(violations)
	if len(violations) > 0 {
		t.Fatalf("hard rules (%d):\n%s", len(violations), strings.Join(violations, "\n"))
	}
}
