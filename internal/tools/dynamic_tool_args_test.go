package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"
)

func runDynamic(t *testing.T, def DynamicToolDef, call string) dynamicInvokeOutput {
	t.Helper()
	tl, err := NewPythonDynamicTool(def, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := tl.(einotool.InvokableTool).InvokableRun(context.Background(), call)
	if err != nil {
		t.Fatal(err)
	}
	var out dynamicInvokeOutput
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("output %q: %v", raw, err)
	}
	return out
}

const pctParams = `{"type":"object","properties":{"a":{"type":"number"},"b":{"type":"number"}},"required":["a","b"]}`

// The model is shown the parameters the definition declares and its call arrives as args. It used to be shown a single
// string parameter, so a call with the declared a and b reached the script as an empty args and died with KeyError.
func TestAGeneratedToolTakesTheParametersItDeclares(t *testing.T) {
	def := DynamicToolDef{Name: "pct", Description: "百分比", Parameters: pctParams, Code: "print(round(args['a']/args['b']*100,1))"}

	tl, err := NewPythonDynamicTool(def, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info, _ := tl.Info(context.Background())
	js, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil || js.Properties == nil || js.Properties.Len() != 2 {
		t.Fatalf("the model should see properties a and b: %+v %v", js, err)
	}

	for name, call := range map[string]string{
		"declared parameters":       `{"a":7,"b":20}`,
		"old arguments as a string": `{"arguments":"{\"a\":7,\"b\":20}"}`,
		"old arguments inline":      `{"arguments":{"a":7,"b":20}}`,
	} {
		if out := runDynamic(t, def, call); strings.TrimSpace(out.Stdout) != "35.0" || out.ExitCode != 0 {
			t.Errorf("%s: %+v", name, out)
		}
	}
}

// A definition that declares nothing keeps the single string parameter, and an empty call is an empty args.
func TestAGeneratedToolWithoutDeclaredParametersKeepsTheArgumentsString(t *testing.T) {
	def := DynamicToolDef{Name: "bare", Description: "无参数", Parameters: "{}", Code: "print(len(args))"}
	tl, err := NewPythonDynamicTool(def, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info, _ := tl.Info(context.Background())
	js, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil || js.Properties == nil || js.Properties.Len() != 1 {
		t.Fatalf("one string parameter: %+v %v", js, err)
	}
	if _, ok := js.Properties.Get(legacyArgumentsParam); !ok {
		t.Error("the parameter is named arguments")
	}
	for _, call := range []string{``, `{}`, `{"arguments":""}`} {
		if out := runDynamic(t, def, call); strings.TrimSpace(out.Stdout) != "0" {
			t.Errorf("call %q: %+v", call, out)
		}
	}
}
