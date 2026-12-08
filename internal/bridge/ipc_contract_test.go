package bridge

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// 前后端之间的 IPC 契约（frontend/src/shared/ipc/contract.ts）是手写的，Go 侧签名一变、
// 前端就可能对不上；对不上要到运行时才炸（could not parse argument #N）。
// 这里把两边在测试期对拍，并禁止 variadic：Wails 绑定把 ...T 当作 []T 解析，
// JS 实参稍有偏差就会失败，而且 variadic 不能表达"可选参数"的意图。

type tsArg struct {
	name     string
	typ      string
	optional bool
}

var tsEntryRe = regexp.MustCompile(`(?m)^\s+(\w+): M<\[`)

// parseContract 取出 contract.ts 里每个方法的形参表。
func parseContract(t *testing.T) map[string][]tsArg {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "shared", "ipc", "contract.ts"))
	if err != nil {
		t.Fatalf("read contract.ts: %v", err)
	}
	src := string(b)
	out := map[string][]tsArg{}
	for _, m := range tsEntryRe.FindAllStringSubmatchIndex(src, -1) {
		name := src[m[2]:m[3]]
		start := m[1]
		depth, end := 1, -1
		for i := start; i < len(src) && end < 0; i++ {
			switch src[i] {
			case '[':
				depth++
			case ']':
				depth--
				if depth == 0 {
					end = i
				}
			}
		}
		if end < 0 {
			t.Fatalf("contract entry %s: unbalanced brackets", name)
		}
		out[name] = splitTSArgs(src[start:end])
	}
	return out
}

func splitTSArgs(s string) []tsArg {
	var parts []string
	depth, last := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<', '[', '{', '(':
			depth++
		case '>', ']', '}', ')':
			if s[i] == '>' && i > 0 && s[i-1] == '=' { // =>
				continue
			}
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, s[last:i])
				last = i + 1
			}
		}
	}
	parts = append(parts, s[last:])
	var args []tsArg
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		i := strings.Index(p, ":")
		if i < 0 {
			continue
		}
		n := strings.TrimSpace(p[:i])
		a := tsArg{typ: strings.TrimSpace(p[i+1:])}
		if strings.HasSuffix(n, "?") {
			a.optional = true
			n = strings.TrimSuffix(n, "?")
		}
		a.name = n
		args = append(args, a)
	}
	return args
}

// kindOK 报告 TS 类型能否被 Go 形参类型接收；无法判断的复杂类型（struct/map/any）放行。
func kindOK(goT reflect.Type, ts string) bool {
	isArr := strings.HasSuffix(ts, "[]") || strings.HasPrefix(ts, "Array<") || strings.HasPrefix(ts, "readonly ")
	isStrLit := strings.HasPrefix(ts, "'") || strings.HasPrefix(ts, "\"")
	switch goT.Kind() {
	case reflect.String:
		return ts == "string" || isStrLit || (strings.Contains(ts, "|") && !strings.Contains(ts, "number") && !strings.Contains(ts, "boolean") && !isArr)
	case reflect.Bool:
		return ts == "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return ts == "number"
	case reflect.Slice:
		if goT.Elem().Kind() == reflect.Uint8 { // []byte: JSON 里是 base64 字符串
			return ts == "string"
		}
		return isArr
	}
	return true
}

func appServiceMethods() map[string]reflect.Method {
	t := reflect.TypeOf(&AppService{})
	out := map[string]reflect.Method{}
	for i := 0; i < t.NumMethod(); i++ {
		m := t.Method(i)
		if strings.HasPrefix(m.Name, "Service") { // 生命周期钩子，不是 IPC
			continue
		}
		out[m.Name] = m
	}
	return out
}

// 桌面版每一次 IPC 都走 Call.ByName(SVC + '.' + 方法名)，Wails 按 "包路径.类型名.方法名" 注册（bindings.go: fqn）。
// 前端的 SVC 是手写常量：模块名、包路径或类型名一变，所有桌面调用同时失败，而浏览器版会忽略前缀，测试发现不了。
func TestFrontendServiceNameMatchesWailsRegistration(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "shared", "ipc", "runtime.ts"))
	if err != nil {
		t.Fatalf("read runtime.ts: %v", err)
	}
	m := regexp.MustCompile(`(?m)^export const SVC = '([^']+)'`).FindSubmatch(b)
	if m == nil {
		t.Fatal("runtime.ts 里找不到 `export const SVC = '...'`（改了写法？同步更新这条测试）")
	}
	rt := reflect.TypeOf(AppService{})
	if want := rt.PkgPath() + "." + rt.Name(); string(m[1]) != want {
		t.Fatalf("前端 SVC = %q，Wails 注册的服务名是 %q：桌面版所有 IPC 都会找不到方法", m[1], want)
	}
}

func TestAppServiceHasNoVariadicIPCMethods(t *testing.T) {
	var bad []string
	for name, m := range appServiceMethods() {
		if m.Type.IsVariadic() {
			bad = append(bad, name)
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Fatalf("AppService 的 IPC 方法禁止 variadic（Wails 把 ...T 当 []T 解析，JS 传标量会 'cannot unmarshal string into []string'）；"+
			"请改成显式参数：%v", bad)
	}
}

func TestIPCContractMatchesAppService(t *testing.T) {
	contract := parseContract(t)
	if len(contract) < 100 {
		t.Fatalf("contract.ts 只解析出 %d 个方法，解析器可能坏了", len(contract))
	}
	methods := appServiceMethods()
	var problems []string
	for name, args := range contract {
		m, ok := methods[name]
		if !ok {
			if reason, allowed := contractOnlyAllowlist[name]; allowed && reason != "" {
				continue
			}
			problems = append(problems, name+": contract.ts 有、AppService 没有")
			continue
		}
		mt := m.Type
		var goIn []reflect.Type
		for i := 1; i < mt.NumIn(); i++ { // 0 是 receiver
			if mt.In(i).String() == "context.Context" {
				continue
			}
			goIn = append(goIn, mt.In(i))
		}
		if len(goIn) != len(args) {
			problems = append(problems, name+": 参数个数 Go="+ctoa(len(goIn))+" contract="+ctoa(len(args)))
			continue
		}
		for i, a := range args {
			if a.optional {
				problems = append(problems, name+": 第 "+ctoa(i+1)+" 个参数在 contract 里是可选的，但 Go 签名是定长，请去掉 ?")
			}
			if !kindOK(goIn[i], a.typ) {
				problems = append(problems, name+": 第 "+ctoa(i+1)+" 个参数 Go="+goIn[i].String()+" contract="+a.typ)
			}
		}
	}
	sort.Strings(problems)
	if len(problems) > 0 {
		t.Fatalf("IPC 契约与 AppService 不一致（%d 处）：\n  %s", len(problems), strings.Join(problems, "\n  "))
	}
}

// contractOnlyAllowlist 列出 contract.ts 里有、AppService 里没有的方法及原因（空原因不算豁免）。
var contractOnlyAllowlist = map[string]string{}

func ctoa(n int) string { return strconv.Itoa(n) }
