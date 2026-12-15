package bridge

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// IPC 清单：把 AppService 每个方法的“线上形态”（参数个数/类型、返回的 JSON 形状）从 Go 反射导出成
// frontend/src/shared/ipc/ipc-manifest.json。前端的静态对拍（frontend/scripts/ipc-callsites.test.cjs）
// 直接读这份清单检查每个调用点，所以前后端之间的事实只有一个来源：Go 的真实签名。
//
// 清单过期（改了 Go 签名没重新生成）本测试会失败；重新生成：
//
//	go test ./internal/bridge -run TestIPCManifestIsUpToDate -update-ipc
var updateIPCManifest = flag.Bool("update-ipc", false, "rewrite frontend/src/shared/ipc/ipc-manifest.json")

type shapeField struct {
	Name      string `json:"name"`
	Shape     any    `json:"shape"`
	OmitEmpty bool   `json:"omitempty,omitempty"`
}

// wireShape 返回类型 t 序列化成 JSON 后的形状：标量用字符串，其余用对象。
// seen 防止自引用类型无限展开；depth 限制展开层数（深处一律记为 "any"）。
func wireShape(t reflect.Type, seen map[reflect.Type]bool, depth int) any {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "bool"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "int"
	case reflect.Float32, reflect.Float64:
		return "float"
	case reflect.Interface:
		return "any"
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return "bytes"
		}
		return map[string]any{"kind": "array", "elem": wireShape(t.Elem(), seen, depth)}
	case reflect.Map:
		return map[string]any{"kind": "map", "elem": wireShape(t.Elem(), seen, depth)}
	case reflect.Struct:
		if depth <= 0 || seen[t] {
			return "any"
		}
		if t.PkgPath() == "time" { // time.Time 在 JSON 里是字符串
			return "string"
		}
		seen[t] = true
		defer delete(seen, t)
		var fields []shapeField
		collectFields(t, seen, depth-1, &fields)
		sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })
		return map[string]any{"kind": "object", "name": t.Name(), "fields": fields}
	}
	return "any"
}

func collectFields(t reflect.Type, seen map[reflect.Type]bool, depth int, out *[]shapeField) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			ft := f.Type
			for ft.Kind() == reflect.Ptr {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct { // 内嵌结构体：字段提升
				collectFields(ft, seen, depth, out)
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		*out = append(*out, shapeField{
			Name:      name,
			Shape:     wireShape(f.Type, seen, depth),
			OmitEmpty: strings.Contains(","+opts+",", ",omitempty,") || strings.Contains(","+opts+",", ",omitzero,"),
		})
	}
}

type manifestMethod struct {
	Name    string `json:"name"`
	Params  []any  `json:"params"`
	Returns any    `json:"returns,omitempty"` // 第一个非 error 返回值的形状
	HasErr  bool   `json:"error,omitempty"`
	// MapKeys 仅在返回 map[string]any（或其切片）时出现：方法体及同包辅助函数里出现过的字符串 key 上界。
	MapKeys []string `json:"mapKeys,omitempty"`
}

// returnsDynamicMap 报告返回形状是否是 map[string]any 或它的切片（形状只有运行时才知道）。
func returnsDynamicMap(shape any) bool {
	m, ok := shape.(map[string]any)
	if !ok {
		return false
	}
	switch m["kind"] {
	case "map":
		return m["elem"] == "any"
	case "array":
		return returnsDynamicMap(m["elem"])
	}
	return false
}

func buildIPCManifest(t testing.TB) []manifestMethod {
	pkgStringConsts = map[string]string{} // 清单必须与测试执行顺序无关
	idx := parseBridgePackage(t)
	ms := appServiceMethods()
	names := make([]string, 0, len(ms))
	for n := range ms {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []manifestMethod
	for _, n := range names {
		mt := ms[n].Type
		m := manifestMethod{Name: n, Params: []any{}}
		for i := 1; i < mt.NumIn(); i++ {
			if mt.In(i).String() == "context.Context" {
				continue
			}
			m.Params = append(m.Params, wireShape(mt.In(i), map[reflect.Type]bool{}, 4))
		}
		for i := 0; i < mt.NumOut(); i++ {
			if mt.Out(i).String() == "error" {
				m.HasErr = true
				continue
			}
			if m.Returns == nil {
				m.Returns = wireShape(mt.Out(i), map[reflect.Type]bool{}, 4)
			}
		}
		if returnsDynamicMap(m.Returns) {
			m.MapKeys = mapKeysFor(idx, n)
		}
		out = append(out, m)
	}
	return out
}

func TestIPCManifestIsUpToDate(t *testing.T) {
	want, err := json.MarshalIndent(map[string]any{
		"methods":    buildIPCManifest(t),
		"events":     buildEventManifest(t),
		"jsonParams": buildJSONParams(t),
		"enums":      buildEnumManifest(t),
	}, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	want = append(bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n")), '\n')
	path := filepath.Join("..", "..", "frontend", "src", "shared", "ipc", "ipc-manifest.json")
	if *updateIPCManifest {
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v\n清单不存在：go test ./internal/bridge -run TestIPCManifestIsUpToDate -update-ipc", err)
	}
	if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
		t.Fatalf("ipc-manifest.json 与 AppService 的真实签名不一致（改了 Go 的 IPC 签名却没重新生成）。\n" +
			"重新生成：go test ./internal/bridge -run TestIPCManifestIsUpToDate -update-ipc，然后让前端 npm test 通过")
	}
}
