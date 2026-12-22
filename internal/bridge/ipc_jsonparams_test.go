package bridge

import (
	"database/sql"
	"encoding"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/agentpack"
	"agentgo/internal/memory"
	"agentgo/internal/workflow"
)

// IPC 里“字符串里装 JSON”的参数（例如 UpsertSubagent(defJSON)）是最隐蔽的一类边界：
// Wails 只看到 string，参数个数、类型都对得上；真正的结构在字符串里，Go 用 json.Unmarshal 解，
// 前端拼错 key（system_prompt 写成 systemPrompt）不会报错，只是该字段悄悄丢了。
//
// 这里把每个这样的参数登记到 jsonStringParams，并把它在 Go 侧解码成的类型导出成 schema 写进清单，
// 前端 ipc-json.cjs 再拿 TS 实参的 key 去对。AST 守卫保证：以后谁新增了“[]byte(参数)”式的解码，
// 不登记这里测试就红，不会再出现“登记表悄悄落后于代码”。

type jsonSchema struct {
	Kind   string                 `json:"kind"` // object | array | map | scalar | any
	Name   string                 `json:"name,omitempty"`
	Fields map[string]*jsonSchema `json:"fields,omitempty"` // object：json key -> 子 schema
	Elem   *jsonSchema            `json:"elem,omitempty"`   // array / map
}

var (
	jsonUnmarshalerType = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()
	textUnmarshalerType = reflect.TypeOf((*encoding.TextUnmarshaler)(nil)).Elem()
)

const jsonSchemaDepth = 6

// schemaOf 按 encoding/json 的规则导出类型的 JSON 结构：tag 改名、"-" 跳过、匿名嵌入提升、
// 自定义解码（Unmarshaler）一律当 any，因为它们的结构从类型上看不出来。
func schemaOf(t reflect.Type, depth int, seen map[reflect.Type]bool) *jsonSchema {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	anySchema := &jsonSchema{Kind: "any", Name: t.String()}
	if pt := reflect.PtrTo(t); pt.Implements(jsonUnmarshalerType) || pt.Implements(textUnmarshalerType) {
		return anySchema
	}
	switch t.Kind() {
	case reflect.Interface:
		return anySchema
	case reflect.Struct:
		if depth <= 0 || seen[t] {
			return anySchema
		}
		seen[t] = true
		defer delete(seen, t)
		fields := map[string]*jsonSchema{}
		collectJSONFields(t, fields, depth, seen)
		return &jsonSchema{Kind: "object", Name: t.Name(), Fields: fields}
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 { // []byte：JSON 里是 base64 字符串
			return &jsonSchema{Kind: "scalar", Name: "base64"}
		}
		return &jsonSchema{Kind: "array", Elem: schemaOf(t.Elem(), depth-1, seen)}
	case reflect.Map:
		return &jsonSchema{Kind: "map", Elem: schemaOf(t.Elem(), depth-1, seen)}
	}
	return &jsonSchema{Kind: "scalar", Name: t.Kind().String()}
}

func collectJSONFields(t reflect.Type, out map[string]*jsonSchema, depth int, seen map[reflect.Type]bool) {
	var embedded []reflect.Type
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			ft := f.Type
			for ft.Kind() == reflect.Ptr {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				embedded = append(embedded, ft) // 无 tag 的匿名结构体：字段提升到外层
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		out[name] = schemaOf(f.Type, depth-1, seen)
	}
	for _, et := range embedded { // 外层同名字段优先，和 encoding/json 一致
		sub := map[string]*jsonSchema{}
		collectJSONFields(et, sub, depth, seen)
		for k, v := range sub {
			if _, taken := out[k]; !taken {
				out[k] = v
			}
		}
	}
}

type jsonParamSpec struct {
	Method string
	Param  string       // Go 形参名
	Type   reflect.Type // 解码目标类型；nil = 自由格式（Go 这里不按结构解码）
	Free   string       // 自由格式时必须写原因
	Via    bool         // 解码发生在方法体之外（后台任务 / 引擎里），AST 守卫看不到
}

var jsonStringParams = []jsonParamSpec{
	{Method: "ApplyMemoryTruthResolution", Param: "resolutionJSON", Type: reflect.TypeOf(memory.TruthResolution{})},
	{Method: "ExportExtensionPack", Param: "reqJSON", Type: reflect.TypeOf(exportPackReqDTO{})},
	{Method: "SaveTeamProfile", Param: "profileJSON", Type: reflect.TypeOf(agent.TeamProfile{})},
	{Method: "ExtensionVersions", Param: "payload", Type: reflect.TypeOf(agentpack.VersionRequest{})},
	{Method: "ResolveA2UIInteraction", Param: "dataJSON", Free: "原样放进 InteractionResult.Data（[]byte），由 A2UI 组件自己约定结构，Go 这里不解码"},
	// 透传型：方法体里不解码，结构由下游（扩展 / 内部应用 / 工作流节点 / 中断点）自己定义，不是固定契约。登记是为了让清单成为完整的人工分类目录。
	{Method: "AnswerQuestion", Param: "answerJSON", Free: "名字叫 JSON，实际是用户选的答案文本，原样作为 resumeData 交给被中断的运行", Via: true},
	{Method: "CallInnerAppAPI", Param: "payloadJSON", Free: "内部应用自定义 action 的载荷，原样转交", Via: true},
	{Method: "CallInnerAppSessionAPI", Param: "payloadJSON", Free: "内部应用自定义 action 的载荷，原样转交", Via: true},
	{Method: "ExtensionCall", Param: "payload", Free: "扩展自定义 action 的载荷，原样转交给扩展进程", Via: true},
	{Method: "ResumeWorkflow", Param: "resumeJSON", Free: "恢复数据的结构由被中断的工作流节点定义，原样交给工作流引擎", Via: true},
	{Method: "ResumeWorkflowFromGeneration", Param: "resumeJSON", Free: "同上：从更早的暂停点恢复时，恢复数据仍由被中断的节点定义", Via: true},
	{Method: "RunSwarm", Param: "agentIDsJSON", Type: reflect.TypeOf([]string(nil))},
	{Method: "SaveProactiveSettings", Param: "payloadJSON", Type: reflect.TypeOf(saveProactiveReq{})},
	{Method: "SaveWorkflowFlowgram", Param: "flowgramJSON", Type: reflect.TypeOf(workflow.FlowgramDocument{})},
	{Method: "StartSwarmTask", Param: "agentIDsJSON", Type: reflect.TypeOf([]string(nil)), Via: true},
	{Method: "UpdateMemory", Param: "recordJSON", Type: reflect.TypeOf(memory.Record{})},
	{Method: "UpsertSubagent", Param: "defJSON", Type: reflect.TypeOf(agent.SubagentDef{})},
}

// 被 AST 守卫扫到、但不是 JSON 的 string 参数。
var notJSONStringParams = map[string]string{
	"ImportChatFile.base64Data":   "base64，不是 JSON",
	"UploadAttachment.base64Data": "base64，不是 JSON",
	"SaveTeamExpert.text":         "专家文件的 Markdown 原文，不是 JSON",
}

func jpRecv(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return ""
	}
	t := fd.Recv.List[0].Type
	if s, ok := t.(*ast.StarExpr); ok {
		t = s.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

func jpCallName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return jpCallName(x.X) + "." + x.Sel.Name
	case *ast.ArrayType:
		if id, ok := x.Elt.(*ast.Ident); ok {
			return "[]" + id.Name
		}
	}
	return "?"
}

// appServiceParams 返回每个 AppService 导出方法的 JS 侧形参名（去掉 Wails 注入的 ctx）以及哪些是 string。
func appServiceParams(idx funcIndex) (names map[string][]string, isString map[string]map[string]bool) {
	names, isString = map[string][]string{}, map[string]map[string]bool{}
	for _, fds := range idx {
		for _, fd := range fds {
			if jpRecv(fd) != "AppService" || !fd.Name.IsExported() {
				continue
			}
			m := fd.Name.Name
			isString[m] = map[string]bool{}
			for _, f := range fd.Type.Params.List {
				if sel, ok := f.Type.(*ast.SelectorExpr); ok && jpCallName(sel) == "context.Context" {
					continue
				}
				id, isIdent := f.Type.(*ast.Ident)
				for _, n := range f.Names {
					names[m] = append(names[m], n.Name)
					if isIdent && id.Name == "string" {
						isString[m][n.Name] = true
					}
				}
			}
		}
	}
	return
}

// isDecodeCall 报告调用是否把实参当字节 / reader / JSON 来消费。
func isDecodeCall(fn string) bool {
	low := strings.ToLower(fn)
	return fn == "[]byte" || fn == "strings.NewReader" ||
		strings.Contains(low, "unmarshal") || strings.Contains(low, "decode") || strings.Contains(low, "json")
}

// flatParamNames 返回函数形参名（按位置，去掉 context.Context）。
func flatParamNames(fd *ast.FuncDecl) []string {
	var out []string
	for _, f := range fd.Type.Params.List {
		if jpCallName(f.Type) == "context.Context" {
			continue
		}
		for _, n := range f.Names {
			out = append(out, n.Name)
		}
	}
	return out
}

// decodesParam 报告 fd 里形参 param 是否被当 JSON / 字节解码，沿着“把它原样传给同包辅助函数”的链最多追 depth 层。
// 例如 RunSwarm 把 agentIDsJSON 交给 parseAgentIDs(raw)，真正的 []byte(raw) 在后者里。
func (idx funcIndex) decodesParam(fd *ast.FuncDecl, param string, depth int, seen map[*ast.FuncDecl]bool) bool {
	if seen[fd] {
		return false
	}
	seen[fd] = true
	hit := false
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		ce, ok := n.(*ast.CallExpr)
		if !ok || hit {
			return !hit
		}
		fn := jpCallName(ce.Fun)
		for i, a := range ce.Args {
			id, ok := a.(*ast.Ident)
			if !ok || id.Name != param {
				continue
			}
			if isDecodeCall(fn) {
				hit = true
				return false
			}
			if depth <= 0 {
				continue
			}
			name := fn
			if k := strings.LastIndex(fn, "."); k >= 0 {
				name = fn[k+1:]
			}
			for _, callee := range idx[name] {
				ps := flatParamNames(callee)
				if i < len(ps) && idx.decodesParam(callee, ps[i], depth-1, seen) {
					hit = true
					return false
				}
			}
		}
		return true
	})
	return hit
}

// decodedStringParams 扫出所有“AppService 方法的 string 形参被当 JSON / 字节解码”的位置，键为 "方法.形参"。
func decodedStringParams(idx funcIndex) map[string]bool {
	_, isString := appServiceParams(idx)
	out := map[string]bool{}
	for _, fds := range idx {
		for _, fd := range fds {
			if jpRecv(fd) != "AppService" || !fd.Name.IsExported() {
				continue
			}
			for p := range isString[fd.Name.Name] {
				if idx.decodesParam(fd, p, 2, map[*ast.FuncDecl]bool{}) {
					out[fd.Name.Name+"."+p] = true
				}
			}
		}
	}
	return out
}

func TestJSONStringParamsAreRegistered(t *testing.T) {
	idx := parseBridgePackage(t)
	names, isString := appServiceParams(idx)
	found := decodedStringParams(idx)
	reg := map[string]jsonParamSpec{}
	for _, p := range jsonStringParams {
		key := p.Method + "." + p.Param
		if _, dup := reg[key]; dup {
			t.Errorf("%s 重复登记", key)
		}
		reg[key] = p
		if !isString[p.Method][p.Param] {
			t.Errorf("%s：AppService.%s 里没有名为 %s 的 string 形参（改名了？）", key, p.Method, p.Param)
		}
		if p.Type == nil && p.Free == "" {
			t.Errorf("%s：自由格式必须写 Free 原因", key)
		}
		if !p.Via && !found[key] {
			t.Errorf("%s：方法体里已经没有解码这个参数的代码了。解码挪走了就标 Via: true，不用了就删掉登记", key)
		}
	}
	var missing []string
	for key := range found {
		if _, ok := reg[key]; ok {
			continue
		}
		if _, ok := notJSONStringParams[key]; ok {
			continue
		}
		missing = append(missing, key)
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("这些 string 参数在方法体里被当 JSON/字节解码，但没有登记到 jsonStringParams（前端拼错字段会悄悄丢数据）：\n  %s\n"+
			"登记它（给出解码目标类型），再 go test ./internal/bridge -run TestIPCManifestIsUpToDate -update-ipc；确实不是 JSON 就加进 notJSONStringParams 并写原因",
			strings.Join(missing, "\n  "))
	}
	for key := range notJSONStringParams {
		if !found[key] {
			t.Errorf("notJSONStringParams 里的 %s 已经不会被扫到，删掉这条豁免", key)
		}
	}
	// 登记的形参必须在 JS 侧真的存在，且 Wails 看到的类型是 string。
	ms := appServiceMethods()
	for _, p := range jsonStringParams {
		m, ok := ms[p.Method]
		if !ok {
			t.Errorf("%s 不是 AppService 的方法", p.Method)
			continue
		}
		pos := -1
		for i, n := range names[p.Method] {
			if n == p.Param {
				pos = i
			}
		}
		if pos < 0 {
			continue
		}
		var js []reflect.Type
		for i := 1; i < m.Type.NumIn(); i++ {
			if m.Type.In(i).String() != "context.Context" {
				js = append(js, m.Type.In(i))
			}
		}
		if pos >= len(js) || js[pos].Kind() != reflect.String {
			t.Errorf("%s.%s 在 Wails 里不是 string 形参", p.Method, p.Param)
		}
	}
}

// swallowedParamDecodes 找出方法体里“把形参当 JSON 解码、却把错误丢掉”的写法：
// `_ = json.Unmarshal([]byte(p), &x)` 或者裸调用 `json.Unmarshal([]byte(p), &x)`。
// 前端发来坏 JSON 时这会悄悄当成“空值”继续执行：存下空画布、换掉群聊成员……比直接报错危险得多。
func swallowedParamDecodes(fd *ast.FuncDecl, params map[string]bool) []string {
	var out []string
	mentionsParam := func(e ast.Expr) string {
		hit := ""
		ast.Inspect(e, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && params[id.Name] {
				hit = id.Name
			}
			return hit == ""
		})
		return hit
	}
	isUnmarshal := func(e ast.Expr) (*ast.CallExpr, bool) {
		ce, ok := e.(*ast.CallExpr)
		if !ok || jpCallName(ce.Fun) != "json.Unmarshal" || len(ce.Args) == 0 {
			return nil, false
		}
		return ce, true
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.ExprStmt:
			if ce, ok := isUnmarshal(x.X); ok {
				if p := mentionsParam(ce.Args[0]); p != "" {
					out = append(out, fd.Name.Name+"."+p)
				}
			}
		case *ast.AssignStmt:
			if len(x.Rhs) == 1 {
				if ce, ok := isUnmarshal(x.Rhs[0]); ok {
					blank := true
					for _, l := range x.Lhs {
						if id, ok := l.(*ast.Ident); !ok || id.Name != "_" {
							blank = false
						}
					}
					if p := mentionsParam(ce.Args[0]); blank && p != "" {
						out = append(out, fd.Name.Name+"."+p)
					}
				}
			}
		}
		return true
	})
	return out
}

func TestAppServiceNeverSwallowsJSONDecodeErrorsOfParams(t *testing.T) {
	idx := parseBridgePackage(t)
	_, isString := appServiceParams(idx)
	var bad []string
	for _, fds := range idx {
		for _, fd := range fds {
			if jpRecv(fd) == "AppService" && fd.Name.IsExported() {
				bad = append(bad, swallowedParamDecodes(fd, isString[fd.Name.Name])...)
			}
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Fatalf("这些 IPC 方法把参数当 JSON 解码却丢掉了错误（坏 JSON 会被当成空值悄悄执行），请检查 err 并返回 success:false：\n  %s", strings.Join(bad, "\n  "))
	}
}

// 变异：同样的检查必须能抓住合成的坏写法，也不能误伤正确写法。
func TestSwallowedDecodeDetectorCatchesTheBadPatterns(t *testing.T) {
	src := `package p
import "encoding/json"
type S struct{}
func (s *S) Blank(raw string) { var v []string; _ = json.Unmarshal([]byte(raw), &v) }
func (s *S) Bare(raw string) { var v []string; json.Unmarshal([]byte(raw), &v) }
func (s *S) Checked(raw string) error { var v []string; if err := json.Unmarshal([]byte(raw), &v); err != nil { return err }; return nil }
func (s *S) Assigned(raw string) error { var v []string; err := json.Unmarshal([]byte(raw), &v); return err }
func (s *S) NotAParam(other []byte) { var v []string; _ = json.Unmarshal(other, &v) }
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok {
			got[fd.Name.Name] = swallowedParamDecodes(fd, map[string]bool{"raw": true})
		}
	}
	for name, want := range map[string]int{"Blank": 1, "Bare": 1, "Checked": 0, "Assigned": 0, "NotAParam": 0} {
		if len(got[name]) != want {
			t.Errorf("%s: 检测到 %v，期望 %d 处", name, got[name], want)
		}
	}
}

type manifestJSONParam struct {
	Method string      `json:"method"`
	Param  string      `json:"param"`
	Index  int         `json:"index"`
	Schema *jsonSchema `json:"schema,omitempty"` // nil = 自由格式
	Free   string      `json:"free,omitempty"`
}

func buildJSONParams(t testing.TB) []manifestJSONParam {
	idx := parseBridgePackage(t)
	names, _ := appServiceParams(idx)
	var out []manifestJSONParam
	for _, p := range jsonStringParams {
		mp := manifestJSONParam{Method: p.Method, Param: p.Param, Index: -1, Free: p.Free}
		for i, n := range names[p.Method] {
			if n == p.Param {
				mp.Index = i
			}
		}
		if mp.Index < 0 {
			t.Fatalf("%s.%s：找不到形参位置", p.Method, p.Param)
		}
		if p.Type != nil {
			mp.Schema = schemaOf(p.Type, jsonSchemaDepth, map[reflect.Type]bool{})
		}
		out = append(out, mp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Method != out[j].Method {
			return out[i].Method < out[j].Method
		}
		return out[i].Param < out[j].Param
	})
	return out
}

// ---- 用 encoding/json 自己当裁判，检验导出的 schema ----

// schemaPaths 列出 schema 里每一个 key 的路径；数组 / map 的元素层用 "[]" / "{}" 占位。
func schemaPaths(s *jsonSchema, prefix []string, out *[][]string) {
	switch s.Kind {
	case "object":
		for k, c := range s.Fields {
			p := append(append([]string{}, prefix...), k)
			*out = append(*out, p)
			schemaPaths(c, p, out)
		}
	case "array":
		schemaPaths(s.Elem, append(append([]string{}, prefix...), "[]"), out)
	case "map":
		schemaPaths(s.Elem, append(append([]string{}, prefix...), "{}"), out)
	}
}

// pathDoc 生成只含这一条路径、叶子为 null 的 JSON 文档。leaf 非空时替换最后一个 key。
func pathDoc(path []string, leaf string) string {
	last := path[len(path)-1]
	if leaf != "" {
		last = leaf
	}
	inner := fmt.Sprintf("{%q:null}", last)
	for i := len(path) - 2; i >= 0; i-- {
		switch path[i] {
		case "[]":
			inner = "[" + inner + "]"
		case "{}":
			inner = `{"x":` + inner + "}"
		default:
			inner = fmt.Sprintf("{%q:%s}", path[i], inner)
		}
	}
	return inner
}

func decodesStrict(t reflect.Type, doc string) error {
	dec := json.NewDecoder(strings.NewReader(doc))
	dec.DisallowUnknownFields()
	return dec.Decode(reflect.New(t).Interface())
}

func verifySchemaAgainstEncodingJSON(t *testing.T, label string, typ reflect.Type) {
	t.Helper()
	s := schemaOf(typ, jsonSchemaDepth, map[reflect.Type]bool{})
	var paths [][]string
	schemaPaths(s, nil, &paths)
	for _, p := range paths {
		if err := decodesStrict(typ, pathDoc(p, "")); err != nil && strings.Contains(err.Error(), "unknown field") {
			t.Errorf("%s：schema 说 %v 存在，但 encoding/json 不认：%v", label, p, err)
		}
		if err := decodesStrict(typ, pathDoc(p, p[len(p)-1]+"_zz")); err == nil || !strings.Contains(err.Error(), "unknown field") {
			t.Errorf("%s：%v 的改名版本本该是未知字段，encoding/json 却放过了（schema 漏列了子结构？）：%v", label, p, err)
		}
	}
}

type jpInner struct {
	Deep string `json:"deep"`
}
type jpEmbedded struct {
	FromEmbedded int    `json:"from_embedded"`
	Shadow       string `json:"shadow"`
}
type jpSample struct {
	jpEmbedded
	Name    string `json:"name,omitempty"`
	Skipped string `json:"-"`
	hidden  string
	NoTag   string
	Ptr     *jpInner           `json:"ptr"`
	List    []jpInner          `json:"list"`
	Dict    map[string]jpInner `json:"dict"`
	Raw     json.RawMessage    `json:"raw"`
	At      time.Time          `json:"at"`
	Any     any                `json:"any"`
	Shadow  int                `json:"shadow"`
}

func TestJSONSchemaFollowsEncodingJSONRules(t *testing.T) {
	_ = jpSample{}.hidden
	s := schemaOf(reflect.TypeOf(jpSample{}), jsonSchemaDepth, map[reflect.Type]bool{})
	var keys []string
	for k := range s.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if got, want := strings.Join(keys, ","), "NoTag,any,at,dict,from_embedded,list,name,ptr,raw,shadow"; got != want {
		t.Fatalf("top-level keys = %s\nwant          = %s", got, want)
	}
	if s.Fields["shadow"].Name != "int" {
		t.Errorf("外层 shadow(int) 应当压过嵌入的 shadow(string)，得到 %s", s.Fields["shadow"].Name)
	}
	if s.Fields["raw"].Kind != "any" || s.Fields["at"].Kind != "any" || s.Fields["any"].Kind != "any" {
		t.Errorf("RawMessage / time.Time / any 应当是 any: %+v", s.Fields)
	}
	if s.Fields["list"].Elem.Fields["deep"] == nil || s.Fields["dict"].Elem.Fields["deep"] == nil || s.Fields["ptr"].Fields["deep"] == nil {
		t.Errorf("嵌套结构（切片 / map / 指针）的子字段没导出来")
	}
	verifySchemaAgainstEncodingJSON(t, "jpSample", reflect.TypeOf(jpSample{}))
}

// 每个登记的真实类型都要被 encoding/json 本身交叉验证：schema 漏列或多列任何一层 key 都会红。
func TestRegisteredJSONSchemasAgreeWithEncodingJSON(t *testing.T) {
	for _, p := range jsonStringParams {
		if p.Type == nil {
			continue
		}
		verifySchemaAgainstEncodingJSON(t, p.Method+"."+p.Param, p.Type)
	}
}

func TestParseAgentIDs(t *testing.T) {
	for _, raw := range []string{"", "  ", "\n"} {
		if ids, err := parseAgentIDs(raw); err != nil || len(ids) != 0 {
			t.Errorf("%q 应当是“没选人”，得到 %v %v", raw, ids, err)
		}
	}
	ids, err := parseAgentIDs(`["a","b"]`)
	if err != nil || strings.Join(ids, ",") != "a,b" {
		t.Errorf("正常数组解析失败：%v %v", ids, err)
	}
	for _, raw := range []string{`a,b`, `{"a":1}`, `"a"`, `[1,2]`, `["a"`} {
		if _, err := parseAgentIDs(raw); err == nil {
			t.Errorf("%q 不是字符串数组，必须报错而不是悄悄当成空列表", raw)
		}
	}
}

// 以前 SaveWorkflowFlowgram 吞掉 JSON 解码错误，把一份空画布存下去，覆盖用户原来的工作流。
func TestSaveWorkflowFlowgramRejectsBrokenJSONWithoutTouchingTheStore(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	wfs, err := workflow.NewStore(db)
	if err != nil {
		t.Fatalf("workflow.NewStore: %v", err)
	}
	svc := NewAppService(&Runtime{dataDir: t.TempDir(), wfStore: wfs})
	t.Cleanup(svc.Close)
	good := `{"nodes":[{"id":"start","type":"start","meta":{"position":{"x":1,"y":2}}}],"edges":[]}`
	if res := svc.SaveWorkflowFlowgram("wf-keep", good); res["success"] != true {
		t.Fatalf("正常保存失败：%+v", res)
	}
	before, err := wfs.GetFlowgram("wf-keep")
	if err != nil || len(before.Nodes) != 1 {
		t.Fatalf("基线不对：%+v %v", before, err)
	}
	for _, bad := range []string{`{"nodes": [`, `not json`, `{"nodes": "oops"}`} {
		res := svc.SaveWorkflowFlowgram("wf-keep", bad)
		if res["success"] == true {
			t.Fatalf("坏 JSON %q 不该保存成功：%+v", bad, res)
		}
		if msg, _ := res["error"].(string); !strings.Contains(msg, "画布 JSON 无效") {
			t.Errorf("错误信息应当指出是画布 JSON 无效，得到 %q", msg)
		}
		after, err := wfs.GetFlowgram("wf-keep")
		if err != nil || len(after.Nodes) != 1 {
			t.Fatalf("坏 JSON %q 把原画布覆盖了：%+v %v", bad, after, err)
		}
	}
}
