package agent

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"agentgo/internal/config"
)

// schemaChatBody is a chat-completions request with one tool whose parameters are params.
func schemaChatBody(params string) []byte {
	return []byte(`{"model":"m","messages":[{"role":"user","content":"hi <b> & \"you\""}],"tools":[` +
		`{"type":"function","function":{"name":"plain","description":"d","parameters":{"type":"object","properties":{"a":{"type":"string"}}}}},` +
		`{"type":"function","function":{"name":"edit","description":"d","parameters":` + params + `}}` +
		`],"stream":true,"stream_options":{"include_usage":true}}`)
}

// schemaDecode returns body as generic JSON, failing the test when it is not JSON.
func schemaDecode(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, body)
	}
	return m
}

// schemaAt walks nested objects and arrays by key or index.
func schemaAt(t *testing.T, v any, path ...any) any {
	t.Helper()
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				t.Fatalf("no object before %q", k)
			}
			v = m[k]
		case int:
			l, ok := v.([]any)
			if !ok || k >= len(l) {
				t.Fatalf("no list element %d", k)
			}
			v = l[k]
		}
	}
	return v
}

const schemaRowsParams = `{"type":"object","properties":{"rows":{"type":"array","items":{"type":"array","items":true}}},"required":["rows"]}`

// A bare true where a schema belongs is written {} and nothing else about the request moves. This is the
// request that kimi-k3 refused with "this model does not support function calling".
func TestABareTrueSchemaBecomesTheEmptySchema(t *testing.T) {
	body := schemaChatBody(schemaRowsParams)
	got := normalizeToolSchemas(body)

	slot := schemaAt(t, schemaDecode(t, got), "tools", 1, "function", "parameters", "properties", "rows", "items", "items")
	if m, ok := slot.(map[string]any); !ok || len(m) != 0 {
		t.Fatalf("items is %#v, want {}", slot)
	}
	if bytes.Contains(got, []byte(`"items":true`)) {
		t.Fatalf("a bare true is still in the request: %s", got)
	}
	// Everything outside that one tool's parameters is the original bytes, so a prefix cache is not disturbed.
	i := bytes.Index(body, []byte(`"parameters":{"type":"object","properties":{"rows"`))
	j := bytes.Index(body, []byte(`],"stream":true`))
	for _, keep := range [][]byte{body[:i], body[j:]} {
		if !bytes.Contains(got, keep) {
			t.Fatalf("the request changed outside the tool's parameters:\nwant to keep: %s\ngot: %s", keep, got)
		}
	}
	// The other tool is untouched, byte for byte.
	plain := `{"type":"function","function":{"name":"plain","description":"d","parameters":{"type":"object","properties":{"a":{"type":"string"}}}}}`
	if !strings.Contains(string(got), plain) {
		t.Fatalf("a tool with nothing to fix was rewritten: %s", got)
	}
}

// The Responses API keeps a tool's parameters one level up.
func TestAResponsesToolIsFixedToo(t *testing.T) {
	body := []byte(`{"model":"m","input":[],"tools":[{"type":"function","name":"edit","strict":false,"parameters":` + schemaRowsParams + `}]}`)
	got := normalizeToolSchemas(body)
	slot := schemaAt(t, schemaDecode(t, got), "tools", 0, "parameters", "properties", "rows", "items", "items")
	if m, ok := slot.(map[string]any); !ok || len(m) != 0 {
		t.Fatalf("items is %#v, want {}", slot)
	}
}

// Only a place that holds a schema is rewritten. A boolean that is data, or a keyword that takes a boolean,
// is not a schema and stays.
func TestOnlySchemaSlotsAreRewritten(t *testing.T) {
	params := `{"type":"object",` +
		`"additionalProperties":true,` +
		`"properties":{` +
		`"items":true,` +
		`"flag":{"type":"boolean","default":true,"enum":[true,false],"const":true},` +
		`"either":{"anyOf":[true,{"type":"string"}]},` +
		`"neg":{"not":true},` +
		`"tuple":{"type":"array","items":[true,{"type":"number"}],"additionalItems":true},` +
		`"deep":{"type":"object","properties":{"x":{"items":true}},"additionalProperties":{"items":true}}}}`
	got := schemaDecode(t, normalizeToolSchemas(schemaChatBody(params)))
	p := func(path ...any) any {
		return schemaAt(t, got, append([]any{"tools", 1, "function", "parameters"}, path...)...)
	}
	empty := map[string]any{}

	for name, slot := range map[string]any{
		"a property called items":    p("properties", "items"),
		"anyOf member":               p("properties", "either", "anyOf", 0),
		"not":                        p("properties", "neg", "not"),
		"tuple member":               p("properties", "tuple", "items", 0),
		"additionalItems":            p("properties", "tuple", "additionalItems"),
		"items below properties":     p("properties", "deep", "properties", "x", "items"),
		"items inside an additional": p("properties", "deep", "additionalProperties", "items"),
	} {
		if !reflect.DeepEqual(slot, empty) {
			t.Errorf("%s is %#v, want {}", name, slot)
		}
	}
	if p("additionalProperties") != true {
		t.Errorf("additionalProperties was rewritten: %#v", p("additionalProperties"))
	}
	flag := p("properties", "flag").(map[string]any)
	if flag["default"] != true || flag["const"] != true || !reflect.DeepEqual(flag["enum"], []any{true, false}) {
		t.Errorf("data was rewritten: %#v", flag)
	}
	// A schema that was already an object is left as it was.
	if schemaAt(t, got, "tools", 1, "function", "parameters", "properties", "either", "anyOf", 1, "type") != "string" {
		t.Error("an object schema changed")
	}
}

// What is inside a rewritten schema goes out the way it came in: numbers with any number of digits, and the
// text of a description with <, > and & in it (real tools have them).
func TestWhatIsInsideAFixedSchemaSurvives(t *testing.T) {
	params := `{"type":"object","properties":{"n":{"type":"integer","maximum":12345678901234567890,"minimum":-0.50,"description":"cell rules: > , < , & 中文","items":true}}}`
	got := string(normalizeToolSchemas(schemaChatBody(params)))
	if strings.Contains(got, `"items":true`) {
		t.Fatalf("the schema was not rewritten: %s", got)
	}
	for _, want := range []string{`12345678901234567890`, `-0.50`, `cell rules: > , < , & 中文`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s was changed: %s", want, got)
		}
	}
}

// A request with nothing to fix, or that is not a request this understands, comes back as it was.
func TestARequestWithNothingToFixIsLeftAlone(t *testing.T) {
	for name, body := range map[string][]byte{
		"no tools":                []byte(`{"model":"m","messages":[]}`),
		"nothing to rewrite":      schemaChatBody(`{"type":"object","properties":{"a":{"type":"string"}},"additionalProperties":true}`),
		"empty tools":             []byte(`{"model":"m","tools":[]}`),
		"tools is not a list":     []byte(`{"model":"m","tools":5}`),
		"a tool is not an object": []byte(`{"model":"m","tools":[5,"x",null]}`),
		"not json":                []byte(`hello`),
		"a list":                  []byte(`[1,2,3]`),
		"empty":                   nil,
	} {
		if got := normalizeToolSchemas(body); !bytes.Equal(got, body) {
			t.Errorf("%s: the body changed:\nwant %s\ngot  %s", name, body, got)
		}
	}
}

// Spacing and line breaks in the request do not matter, and the pieces around the rewritten value stay.
func TestARequestWithWhitespaceIsFixedToo(t *testing.T) {
	body := []byte("{\n  \"model\" : \"m\" ,\n  \"tools\" :\n  [ { \"type\":\"function\", \"function\" : {\n \"name\":\"t\",\n \"parameters\" : { \"type\":\"array\", \"items\" : true } } } ],\n  \"stream\": true\n}\n")
	got := normalizeToolSchemas(body)
	if !bytes.HasSuffix(got, []byte("\"stream\": true\n}\n")) || !bytes.HasPrefix(got, []byte("{\n  \"model\" : \"m\" ,\n  \"tools\" :\n  ")) {
		t.Fatalf("the surroundings changed: %q", got)
	}
	if v := schemaAt(t, schemaDecode(t, got), "tools", 0, "function", "parameters", "items"); !reflect.DeepEqual(v, map[string]any{}) {
		t.Fatalf("items is %#v, want {}", v)
	}
}

// valueSpan returns exactly the bytes of the value, found by key path.
func TestValueSpanFindsAValueByItsPath(t *testing.T) {
	raw := []byte(` { "a" : 1, "b" : { "c" :  [1, {"d": "x"}] , "e": "}" }, "f": true } `)
	for _, tc := range []struct {
		path []string
		want string
	}{
		{[]string{"a"}, `1`},
		{[]string{"b"}, `{ "c" :  [1, {"d": "x"}] , "e": "}" }`},
		{[]string{"b", "c"}, `[1, {"d": "x"}]`},
		{[]string{"b", "e"}, `"}"`},
		{[]string{"f"}, `true`},
	} {
		s, e, ok := valueSpan(raw, tc.path...)
		if !ok || string(raw[s:e]) != tc.want {
			t.Errorf("%v: got %q (found %v), want %q", tc.path, raw[s:e], ok, tc.want)
		}
	}
	for _, path := range [][]string{{"missing"}, {"a", "x"}, {"b", "missing"}, {"f", "x"}} {
		if _, _, ok := valueSpan(raw, path...); ok {
			t.Errorf("%v should not be found", path)
		}
	}
}

// The request that leaves the machine, and the copy kept for debugging, are the rewritten one, and the
// length the gateway is told matches it.
func TestTheTransportSendsAndRecordsTheRewrittenRequest(t *testing.T) {
	var got []byte
	var length int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = io.ReadAll(r.Body)
		length = r.ContentLength
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	dir := t.TempDir()
	old := config.DumpLLMDir.Get()
	config.DumpLLMDir.Set(dir)
	t.Cleanup(func() { config.DumpLLMDir.Set(old) })

	resp, err := newResilientLLMClient(5*time.Second, false).Post(srv.URL, "application/json", bytes.NewReader(schemaChatBody(schemaRowsParams)))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	if bytes.Contains(got, []byte(`"items":true`)) {
		t.Fatalf("the gateway received a bare true: %s", got)
	}
	if length != int64(len(got)) {
		t.Fatalf("Content-Length %d does not match the %d bytes sent", length, len(got))
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(files) != 1 {
		t.Fatalf("dumped %d request files, want 1", len(files))
	}
	if dumped, _ := os.ReadFile(files[0]); !bytes.Equal(dumped, got) {
		t.Fatalf("the dump is not what was sent:\ndumped %s\nsent   %s", dumped, got)
	}
}
