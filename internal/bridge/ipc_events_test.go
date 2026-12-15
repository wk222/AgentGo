package bridge

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// 事件（Go → 前端推送）的契约：事件名、engine 事件类型、载荷里可能出现的 key。
// 前端对拍（frontend/scripts/ipc-events.test.cjs）读清单里的 events 段：
//   - 前端监听的事件名必须是 Go 真的会发的事件名；
//   - 前端按 event.type 分支的取值必须是 engine.EventType 的常量之一；
//   - 前端从事件载荷里读的 key 必须在 Go 的载荷 key 上界里。

type eventManifest struct {
	Names       []string `json:"names"`
	EngineTypes []string `json:"engineTypes"`
	PayloadKeys []string `json:"payloadKeys"`
}

// 载荷 key 的上界取自这些包里出现过的所有 map 字面量 key / m["key"] 赋值（含它们的 json tag）。
var eventPayloadPackages = []string{".", "../engine", "../agent"}

func parseDirNoTests(t testing.TB, dir string) map[string]*ast.Package {
	t.Helper()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, dir, func(fi fs.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", dir, err)
	}
	return pkgs
}

func isEventName(s string) bool {
	i := strings.Index(s, ":")
	if i <= 0 || i == len(s)-1 || strings.ContainsAny(s, " /\\") {
		return false
	}
	for _, r := range s {
		if !(r == ':' || r == '_' || r == '-' || r == '.' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

func buildEventManifest(t testing.TB) eventManifest {
	pkgStringConsts = map[string]string{} // 清单必须与测试执行顺序无关
	names := map[string]bool{}
	types := map[string]bool{}
	keys := map[string]bool{}

	// 事件名：emitEvent("x:y", ...) / s.emit("x:y", ...) / app.Event.Emit("x:y", ...) 以及 Event* = "x:y" 常量。
	for _, dir := range []string{"../.."} {
		walkGo(t, dir, func(f *ast.File) {
			ast.Inspect(f, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.CallExpr:
					var fn string
					switch c := x.Fun.(type) {
					case *ast.Ident:
						fn = c.Name
					case *ast.SelectorExpr:
						fn = c.Sel.Name
					}
					if (fn == "emitEvent" || fn == "emit" || fn == "Emit") && len(x.Args) > 0 {
						if bl, ok := x.Args[0].(*ast.BasicLit); ok && bl.Kind == token.STRING {
							if s, err := strconv.Unquote(bl.Value); err == nil && isEventName(s) {
								names[s] = true
							}
						}
					}
				case *ast.ValueSpec:
					for i, id := range x.Names {
						if strings.Contains(strings.ToLower(id.Name), "event") && i < len(x.Values) {
							if bl, ok := x.Values[i].(*ast.BasicLit); ok && bl.Kind == token.STRING {
								if s, err := strconv.Unquote(bl.Value); err == nil && isEventName(s) {
									names[s] = true
								}
							}
						}
					}
				}
				return true
			})
		})
	}

	// engine.EventType 常量。
	for _, pkg := range parseDirNoTests(t, "../engine") {
		for _, f := range pkg.Files {
			for _, d := range f.Decls {
				gd, ok := d.(*ast.GenDecl)
				if !ok || gd.Tok != token.CONST {
					continue
				}
				for _, sp := range gd.Specs {
					vs := sp.(*ast.ValueSpec)
					if id, ok := vs.Type.(*ast.Ident); !ok || id.Name != "EventType" {
						continue
					}
					for _, v := range vs.Values {
						if bl, ok := v.(*ast.BasicLit); ok && bl.Kind == token.STRING {
							if s, err := strconv.Unquote(bl.Value); err == nil {
								types[s] = true
							}
						}
					}
				}
			}
		}
	}

	// 载荷 key 上界。先收齐字符串常量，再扫 key。
	for _, dir := range eventPayloadPackages {
		for _, pkg := range parseDirNoTests(t, dir) {
			for _, f := range pkg.Files {
				recordStringConsts(f)
			}
		}
	}
	for _, dir := range eventPayloadPackages {
		for _, pkg := range parseDirNoTests(t, dir) {
			for _, f := range pkg.Files {
				ast.Inspect(f, func(n ast.Node) bool {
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
					case *ast.Field:
						if x.Tag != nil {
							if tag, err := strconv.Unquote(x.Tag.Value); err == nil {
								if v, ok := lookupJSONTag(tag); ok {
									keys[v] = true
								}
							}
						}
					}
					return true
				})
			}
		}
	}
	return eventManifest{Names: sortedKeys(names), EngineTypes: sortedKeys(types), PayloadKeys: sortedKeys(keys)}
}

func lookupJSONTag(tag string) (string, bool) {
	const p = `json:"`
	i := strings.Index(tag, p)
	if i < 0 {
		return "", false
	}
	rest := tag[i+len(p):]
	j := strings.Index(rest, `"`)
	if j < 0 {
		return "", false
	}
	name, _, _ := strings.Cut(rest[:j], ",")
	if name == "" || name == "-" {
		return "", false
	}
	return name, true
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// walkGo 递归遍历 dir 下所有非测试 .go 文件（跳过 vendor / node_modules / 隐藏目录 / mods 私有目录）。
func walkGo(t testing.TB, dir string, visit func(*ast.File)) {
	t.Helper()
	fset := token.NewFileSet()
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == "node_modules" || name == "vendor" || name == "third_party" || (strings.HasPrefix(name, ".") && name != "." && name != "..") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, perr := parser.ParseFile(fset, path, nil, 0)
		if perr == nil {
			visit(f)
		}
		return nil
	})
}

func TestEventManifestCollectsKnownEvents(t *testing.T) {
	m := buildEventManifest(t)
	has := func(list []string, want string) bool {
		for _, s := range list {
			if s == want {
				return true
			}
		}
		return false
	}
	for _, n := range []string{"engine:event", "chat:paused", "terminal:data", "ui:navigate", "files:dropped"} {
		if !has(m.Names, n) {
			t.Errorf("event name %q not collected: %v", n, m.Names)
		}
	}
	for _, n := range []string{"status", "token", "tool_call", "tool_result", "approval_request", "done"} {
		if !has(m.EngineTypes, n) {
			t.Errorf("engine event type %q not collected: %v", n, m.EngineTypes)
		}
	}
	for _, k := range []string{"delta", "approval_id", "tool_name", "is_error"} {
		if !has(m.PayloadKeys, k) {
			t.Errorf("payload key %q not collected", k)
		}
	}
}
