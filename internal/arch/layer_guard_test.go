package arch_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"agentgo/internal/arch"
)

func TestEveryInternalPackageRegistered(t *testing.T) {
	root := filepath.Join("..", "..", "internal")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if name == "arch" {
			continue
		}
		if _, ok := arch.PackageLayer[name]; !ok {
			t.Errorf("package internal/%s is not registered in arch.PackageLayer", name)
		}
	}
}

func TestNoUpwardInternalImports(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	var violations []string

	_ = filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		if strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		srcPkg := pathToInternalPkg(rel)
		if srcPkg == "" || srcPkg == "arch" {
			return nil
		}
		srcLayer, ok := arch.PackageLayer[srcPkg]
		if !ok {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Errorf("parse %s: %v", rel, err)
			return nil
		}
		for _, imp := range f.Imports {
			target := strings.Trim(imp.Path.Value, `"`)
			if !strings.HasPrefix(target, "agentgo/internal/") {
				continue
			}
			tgtPkg := strings.TrimPrefix(target, "agentgo/internal/")
			if tgtPkg == "arch" {
				continue
			}
			tgtLayer, ok := arch.PackageLayer[tgtPkg]
			if !ok {
				violations = append(violations, rel+": imports unregistered "+target)
				continue
			}
			if tgtLayer > srcLayer {
				violations = append(violations,
					rel+" ["+arch.LayerLabel(srcLayer)+"] imports "+target+" ["+arch.LayerLabel(tgtLayer)+"]")
			}
		}
		return nil
	})

	if len(violations) > 0 {
		t.Fatalf("upward imports (%d):\n%s", len(violations), strings.Join(violations, "\n"))
	}
}

func TestArchPackageOnlyStdlib(t *testing.T) {
	root := filepath.Join(".")
	fset := token.NewFileSet()
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			imp, ok := n.(*ast.ImportSpec)
			if !ok {
				return true
			}
			p := strings.Trim(imp.Path.Value, `"`)
			if strings.HasPrefix(p, "agentgo/internal/") && p != "agentgo/internal/arch" {
				t.Errorf("arch must not import %s (%s)", p, path)
			}
			return true
		})
		return nil
	})
}

func TestCMDOnlyImportsBridge(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()

	// What each entrypoint may import: the committed table plus this machine's own
	// entrypoints (mods/ is not in the repository, so those can only be declared locally).
	allowed := make(map[string][]string, len(arch.CMDAllowedImports))
	for dir, list := range arch.CMDAllowedImports {
		allowed[dir] = list
	}
	for dir, list := range localCMDImports(t) {
		allowed[dir] = list
	}

	// An entrypoint nobody declared would not be covered at all.
	var undeclared []string
	for _, dir := range entryDirs(t, root) {
		if _, ok := allowed[dir]; !ok {
			undeclared = append(undeclared, dir)
		}
	}
	if len(undeclared) > 0 {
		t.Fatalf("these entrypoints are not declared in arch.CMDAllowedImports: %s", strings.Join(undeclared, ", "))
	}

	for dir, list := range allowed {
		ok := make(map[string]bool, len(list))
		for _, imp := range list {
			ok[imp] = true
		}
		_ = filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			f, perr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if perr != nil {
				return nil
			}
			for _, imp := range f.Imports {
				p := strings.Trim(imp.Path.Value, `"`)
				if !strings.HasPrefix(p, "agentgo/internal/") || ok[p] {
					continue
				}
				t.Errorf("%s imports %s; %s may only import %v", path, p, dir, list)
			}
			return nil
		})
	}
}

// localCMDImports reads cmd_imports.local.txt: one entrypoint per line, either the directory
// alone (it may import no agentgo/internal package) or "dir => a, b" for the ones that may.
// mods/ is git-ignored, so a mod's entrypoints can only be declared here; a fresh clone has no
// such file. Same arrangement as process_spawn_exempt.local.txt.
func localCMDImports(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	b, err := os.ReadFile("cmd_imports.local.txt")
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		dir, rest, hasArrow := strings.Cut(line, "=>")
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		list := []string{}
		if hasArrow {
			for _, imp := range strings.Split(rest, ",") {
				if imp = strings.TrimSpace(imp); imp != "" {
					list = append(list, imp)
				}
			}
		}
		out[dir] = list
	}
	return out
}

// entryDirs lists every directory that holds a main package: cmd/*, products/*/cmd/* and
// mods/*/cmd/*.
func entryDirs(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	add := func(base, prefix string) {
		entries, err := os.ReadDir(filepath.Join(root, base))
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() {
				out = append(out, prefix+e.Name())
			}
		}
	}
	add("cmd", "cmd/")
	for _, tree := range []string{"products", "mods"} {
		trees, err := os.ReadDir(filepath.Join(root, tree))
		if err != nil {
			continue
		}
		for _, p := range trees {
			if !p.IsDir() {
				continue
			}
			add(filepath.Join(tree, p.Name(), "cmd"), tree+"/"+p.Name()+"/cmd/")
		}
	}
	sort.Strings(out)
	return out
}

func pathToInternalPkg(rel string) string {
	// internal/apps/foo.go -> apps
	parts := strings.Split(rel, "/")
	if len(parts) < 2 || parts[0] != "internal" {
		return ""
	}
	return parts[1]
}
