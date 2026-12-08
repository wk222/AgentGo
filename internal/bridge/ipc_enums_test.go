package bridge

import (
	"go/ast"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// 字符串枚举参数：个数/类型对拍查不出“拼错的枚举值”。这类参数必须登记在这里，
// 并满足两条机械规则：
//  1. Go 实现里必须有证据表明非法值会报错（switch 的 case 覆盖登记值且 default 返回错误），
//     不许静默走默认分支——SetArmorBreakConfig 曾把任意字符串都当 auto，就是这么漏的。
//  2. 清单（ipc-manifest.json 的 enums）会把可选值导出给前端，contract.ts 的字面量联合
//     与调用点字面量由 frontend/scripts/ipc-enums.test.cjs 对拍。
//
// 发现网（TestIPCEnumSwitchesAreRegistered）：凡 AppService 的 string 形参在实现里被
// switch 到 ≥2 个字符串字面量，就必须已登记且取值集与 switch 完全一致，新枚举跑不掉。
// 只认 switch、不认 if == 链，这是已知边界（见 docs/ipc-全盘审计-2026-12-08.md）。

type ipcEnumParam struct {
	Method     string
	Param      string
	Values     []string
	AllowEmpty bool   // "" 合法：表示默认/未指定
	Note       string // 条件校验等补充说明
}

var ipcEnumParams = []ipcEnumParam{
	{Method: "ManageUserProposition", Param: "action", Values: []string{"confirm", "delete"}},
	{Method: "SetGovernanceControlMode", Param: "mode", Values: []string{"strict", "balanced", "open"}},
	{Method: "SetArmorBreakConfig", Param: "mode", Values: []string{"auto", "on", "off"}},
	{Method: "GetCapabilityInventory", Param: "format", Values: []string{"json", "text"}, AllowEmpty: true},
	{Method: "SetProactiveControl", Param: "action", Values: []string{"enable", "disable", "pause", "pause_tomorrow", "resume", "preset", "toggle_screen", "toggle_im", "toggle_tray"}},
	{Method: "SetProactiveControl", Param: "preset", Values: []string{"observe", "prepare", "autonomous"}, AllowEmpty: true, Note: "仅 action=preset 时校验"},
	{Method: "ActOnProactiveItem", Param: "action", Values: []string{"accept", "apply_prepare", "run_task", "run_workflow", "spawn_expert", "open_app", "promote_workflow", "promote_cron", "promote_app", "start_durable_task", "ignore", "discard_prepare", "reject", "mute", "undo_autonomous"}},
}

type manifestEnum struct {
	Method     string   `json:"method"`
	Param      string   `json:"param"`
	Index      int      `json:"index"`
	Values     []string `json:"values"`
	AllowEmpty bool     `json:"allowEmpty,omitempty"`
	Note       string   `json:"note,omitempty"`
}

// appServiceDecl 找 AppService 上名为 name 的方法声明。
func appServiceDecl(idx funcIndex, name string) *ast.FuncDecl {
	for _, fd := range idx[name] {
		if fd.Recv == nil || len(fd.Recv.List) == 0 {
			continue
		}
		if strings.Contains(exprString(fd.Recv.List[0].Type), "AppService") {
			return fd
		}
	}
	return nil
}

func exprString(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.StarExpr:
		return exprString(x.X)
	case *ast.SelectorExpr:
		return exprString(x.X) + "." + x.Sel.Name
	}
	return ""
}

// jsParamIndex 返回形参在 JS 可见参数中的下标（跳过 context.Context）；找不到返回 -1。
func jsParamIndex(fd *ast.FuncDecl, param string) int {
	n := -1
	for _, field := range fd.Type.Params.List {
		if exprString(field.Type) == "context.Context" {
			continue
		}
		for _, id := range field.Names {
			n++
			if id.Name == param {
				return n
			}
		}
	}
	return -1
}

func paramNames(fd *ast.FuncDecl) []string {
	var out []string
	for _, field := range fd.Type.Params.List {
		for _, id := range field.Names {
			out = append(out, id.Name)
		}
	}
	return out
}

// enumSearchFuncs 返回方法体及一层同包被调用者的声明（按名解析，含其它接收者上的同名方法）。
func enumSearchFuncs(idx funcIndex, fd *ast.FuncDecl) []*ast.FuncDecl {
	out := []*ast.FuncDecl{fd}
	seen := map[*ast.FuncDecl]bool{fd: true}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		var name string
		switch f := call.Fun.(type) {
		case *ast.Ident:
			name = f.Name
		case *ast.SelectorExpr:
			name = f.Sel.Name
		}
		for _, callee := range idx[name] {
			if !seen[callee] {
				seen[callee] = true
				out = append(out, callee)
			}
		}
		return true
	})
	return out
}

func stringLit(e ast.Expr) (string, bool) {
	bl, ok := e.(*ast.BasicLit)
	if !ok || bl.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(bl.Value)
	return s, err == nil
}

// switchSets 收集一组函数里每个 switch 的字符串 case 字面量集与 default 是否报错。
type switchInfo struct {
	cases    map[string]bool
	defError bool
}

func collectSwitches(funcs []*ast.FuncDecl) []switchInfo {
	var out []switchInfo
	for _, fd := range funcs {
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok {
				return true
			}
			info := switchInfo{cases: map[string]bool{}}
			for _, stmt := range sw.Body.List {
				cc, ok := stmt.(*ast.CaseClause)
				if !ok {
					continue
				}
				if cc.List == nil { // default
					info.defError = stmtsReturnError(cc.Body)
					continue
				}
				for _, e := range cc.List {
					if s, ok := stringLit(e); ok {
						info.cases[s] = true
					}
				}
			}
			if len(info.cases) > 0 {
				out = append(out, info)
			}
			return true
		})
	}
	return out
}

// stmtsReturnError 判断语句块里是否出现明确的报错返回：fmt.Errorf / errors.New，或
// map 字面量里的 "success": false。
func stmtsReturnError(stmts []ast.Stmt) bool {
	found := false
	for _, st := range stmts {
		ast.Inspect(st, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Errorf" || sel.Sel.Name == "New") {
					found = true
				}
			case *ast.KeyValueExpr:
				if k, ok := stringLit(x.Key); ok && k == "success" {
					if id, ok := x.Value.(*ast.Ident); ok && id.Name == "false" {
						found = true
					}
				}
			}
			return true
		})
	}
	return found
}

func coversAll(cases map[string]bool, values []string) bool {
	for _, v := range values {
		if !cases[v] {
			return false
		}
	}
	return true
}

// TestIPCEnumParamsAreEnforced 逐条核对登记表：方法与形参真实存在，且实现里有
// “case 覆盖登记值 + default 报错”的证据。
func TestIPCEnumParamsAreEnforced(t *testing.T) {
	idx := parseBridgePackage(t)
	methods := appServiceMethods()
	seen := map[string]bool{}
	for _, e := range ipcEnumParams {
		key := e.Method + "." + e.Param
		if seen[key] {
			t.Errorf("%s 重复登记", key)
		}
		seen[key] = true
		if _, ok := methods[e.Method]; !ok {
			t.Errorf("%s：AppService 没有这个方法", key)
			continue
		}
		fd := appServiceDecl(idx, e.Method)
		if fd == nil {
			t.Errorf("%s：找不到方法声明", key)
			continue
		}
		if jsParamIndex(fd, e.Param) < 0 {
			t.Errorf("%s：方法没有这个形参", key)
			continue
		}
		if len(e.Values) == 0 {
			t.Errorf("%s：登记值为空", key)
			continue
		}
		ok := false
		for _, sw := range collectSwitches(enumSearchFuncs(idx, fd)) {
			if coversAll(sw.cases, e.Values) && sw.defError {
				ok = true
				break
			}
		}
		if !ok {
			t.Errorf("%s：实现里没找到覆盖 %v 且 default 报错的 switch（非法枚举值可能被静默默认）", key, e.Values)
		}
	}
}

// unwrapTag 取 switch 标签最终比较的标识符：穿透 strings.ToLower/TrimSpace 等包装调用。
func unwrapTag(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.CallExpr:
		for _, a := range x.Args {
			if s := unwrapTag(a); s != "" {
				return s
			}
		}
	}
	return ""
}

// aliasesOf 收集函数里“由 param 派生”的本地名字（x := param、x = strings.ToLower(param) 等）。
func aliasesOf(fd *ast.FuncDecl, param string) map[string]bool {
	alias := map[string]bool{param: true}
	changed := true
	for changed {
		changed = false
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			as, ok := n.(*ast.AssignStmt)
			if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
				return true
			}
			id, ok := as.Lhs[0].(*ast.Ident)
			if !ok || alias[id.Name] {
				return true
			}
			if unwrapTag(as.Rhs[0]) != "" && alias[unwrapTag(as.Rhs[0])] {
				alias[id.Name] = true
				changed = true
			}
			return true
		})
	}
	return alias
}

// TestIPCEnumSwitchesAreRegistered 是发现网：AppService 的 string 形参只要在实现
// （含一层同名被调用者）里被 switch 到 ≥2 个字符串字面量，就必须已登记且取值集一致。
func TestIPCEnumSwitchesAreRegistered(t *testing.T) {
	idx := parseBridgePackage(t)
	registered := map[string]ipcEnumParam{}
	for _, e := range ipcEnumParams {
		registered[e.Method+"."+e.Param] = e
	}
	visited := map[*ast.FuncDecl]bool{}
	for name := range appServiceMethods() {
		fd := appServiceDecl(idx, name)
		if fd == nil || visited[fd] {
			continue
		}
		visited[fd] = true
		mt := appServiceMethods()[name]
		// 反射形参（跳过接收者与 context.Context）与 AST 形参名一一对应。
		var astNames []string
		for _, p := range paramNames(fd) {
			astNames = append(astNames, p)
		}
		funcs := enumSearchFuncs(idx, fd)
		for i := 1; i < mt.Type.NumIn(); i++ {
			if mt.Type.In(i).Kind().String() != "string" {
				continue
			}
			// AST 名：fd 形参里第 i-1 个（fd 形参不含接收者）；同名被调用者的同名形参视为同一参数。
			ai := i - 1
			if ai >= len(astNames) {
				continue
			}
			param := astNames[ai]
			discovered := map[string]bool{}
			for _, f := range funcs {
				alias := aliasesOf(f, param)
				ast.Inspect(f.Body, func(n ast.Node) bool {
					sw, ok := n.(*ast.SwitchStmt)
					if !ok || sw.Tag == nil {
						return true
					}
					if !alias[unwrapTag(sw.Tag)] {
						return true
					}
					for _, stmt := range sw.Body.List {
						if cc, ok := stmt.(*ast.CaseClause); ok {
							for _, e := range cc.List {
								if s, ok := stringLit(e); ok {
									discovered[s] = true
								}
							}
						}
					}
					return true
				})
			}
			nonEmpty := map[string]bool{}
			for v := range discovered {
				if v != "" {
					nonEmpty[v] = true
				}
			}
			if len(nonEmpty) < 2 {
				continue
			}
			key := name + "." + param
			reg, ok := registered[key]
			if !ok {
				t.Errorf("%s：switch 发现枚举取值 %v，但未在 ipcEnumParams 登记", key, sortedKeys(nonEmpty))
				continue
			}
			if !coversAll(nonEmpty, reg.Values) || !coversAll(stringSet(reg.Values), sortedKeys(nonEmpty)) {
				t.Errorf("%s：登记值 %v 与 switch 实际取值 %v 不一致", key, reg.Values, sortedKeys(nonEmpty))
			}
			if discovered[""] && !reg.AllowEmpty {
				t.Errorf("%s：switch 含空串分支，但登记未标 AllowEmpty", key)
			}
		}
	}
}

func stringSet(vals []string) map[string]bool {
	out := map[string]bool{}
	for _, v := range vals {
		out[v] = true
	}
	return out
}

// buildEnumManifest 把登记表导出进清单，供前端对拍 contract.ts 与调用点字面量。
func buildEnumManifest(t testing.TB) []manifestEnum {
	t.Helper()
	idx := parseBridgePackage(t)
	out := []manifestEnum{}
	for _, e := range ipcEnumParams {
		fd := appServiceDecl(idx, e.Method)
		if fd == nil {
			t.Fatalf("enum %s.%s: method decl not found", e.Method, e.Param)
		}
		out = append(out, manifestEnum{
			Method: e.Method, Param: e.Param, Index: jsParamIndex(fd, e.Param),
			Values: e.Values, AllowEmpty: e.AllowEmpty, Note: e.Note,
		})
	}
	return out
}
