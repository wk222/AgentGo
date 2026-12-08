package bridge

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// 返回 map[string]any 的 IPC 方法没有静态类型，前端读哪些 key 全凭契约里手写的 TS。
// 这里用 go/ast 把方法体（以及它沿名字能追到的同包辅助函数）里出现过的字符串 key 全部收集起来，
// 写进清单的 mapKeys；前端对拍检查“TS 读的 key 必须出现在 mapKeys 里”。
// 这是上界近似：key 来自别的包或运行时拼出来的，会漏报成“TS 独有”，由人工分诊，不会漏掉真正的拼写漂移。

type funcIndex map[string][]*ast.FuncDecl

func parseBridgePackage(t testing.TB) funcIndex {
	t.Helper()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi fs.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatalf("parse bridge package: %v", err)
	}
	idx := funcIndex{}
	for _, pkg := range pkgs {
		for _, f := range pkg.Files {
			recordStringConsts(f)
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
					idx[fd.Name.Name] = append(idx[fd.Name.Name], fd)
				}
			}
		}
	}
	return idx
}

// collectKeys 收集 fn 及其（最多 depth 层）被调用者里出现过的字符串 map key。
func (idx funcIndex) collectKeys(fn *ast.FuncDecl, depth int, seen map[*ast.FuncDecl]bool, keys map[string]bool) {
	if seen[fn] {
		return
	}
	seen[fn] = true
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CompositeLit:
			if _, isMap := x.Type.(*ast.MapType); isMap {
				for _, el := range x.Elts {
					if kv, ok := el.(*ast.KeyValueExpr); ok {
						addStringKey(kv.Key, keys)
					}
				}
			}
		case *ast.AssignStmt:
			for _, lhs := range x.Lhs {
				if ie, ok := lhs.(*ast.IndexExpr); ok {
					addStringKey(ie.Index, keys)
				}
			}
		case *ast.CallExpr:
			if depth <= 0 {
				return true
			}
			var name string
			switch f := x.Fun.(type) {
			case *ast.Ident:
				name = f.Name
			case *ast.SelectorExpr:
				name = f.Sel.Name
			}
			for _, callee := range idx[name] {
				idx.collectKeys(callee, depth-1, seen, keys)
			}
		}
		return true
	})
}

// pkgStringConsts 记录被扫描包里的字符串常量（名字 -> 值），让 m[someConst] = ... 这类用常量当 key 的写法也能被收集到。
var pkgStringConsts = map[string]string{}

func recordStringConsts(f *ast.File) {
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, sp := range gd.Specs {
			vs := sp.(*ast.ValueSpec)
			for i, id := range vs.Names {
				if i < len(vs.Values) {
					if bl, ok := vs.Values[i].(*ast.BasicLit); ok && bl.Kind == token.STRING {
						if s, err := strconv.Unquote(bl.Value); err == nil {
							pkgStringConsts[id.Name] = s
						}
					}
				}
			}
		}
	}
}

func addStringKey(e ast.Expr, keys map[string]bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			if s, err := strconv.Unquote(x.Value); err == nil {
				keys[s] = true
			}
		}
	case *ast.Ident:
		if s, ok := pkgStringConsts[x.Name]; ok {
			keys[s] = true
		}
	case *ast.SelectorExpr: // pkg.Const
		if s, ok := pkgStringConsts[x.Sel.Name]; ok {
			keys[s] = true
		}
	}
}

// mapKeysFor 返回方法 name 可能产出的 map key 上界（排序后）。
func mapKeysFor(idx funcIndex, name string) []string {
	keys := map[string]bool{}
	for _, fn := range idx[name] {
		if fn.Recv == nil {
			continue
		}
		idx.collectKeys(fn, 4, map[*ast.FuncDecl]bool{}, keys)
	}
	out := make([]string, 0, len(keys))
	for k := range keys {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestMapKeyCollectorFindsLiteralAndAssignedKeys(t *testing.T) {
	src := `package p
type S struct{}
func (s *S) A() map[string]any { m := map[string]any{"x": 1}; m["y"] = 2; return s.help(m) }
func (s *S) help(m map[string]any) map[string]any { m["z"] = 3; return m }
func (s *S) B() map[string]any { return map[string]any{"only": 1} }
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	idx := funcIndex{}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok {
			idx[fd.Name.Name] = append(idx[fd.Name.Name], fd)
		}
	}
	if got := strings.Join(mapKeysFor(idx, "A"), ","); got != "x,y,z" {
		t.Fatalf("A keys = %q, want x,y,z (literal + assigned + helper)", got)
	}
	if got := strings.Join(mapKeysFor(idx, "B"), ","); got != "only" {
		t.Fatalf("B keys = %q, want only (must not leak A's keys)", got)
	}
}
