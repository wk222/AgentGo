package coderuntime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Models that speak tool calls as text (and some gateways that translate a
// model's native calls) hand over numbers, booleans and lists as strings:
// "offset": "50", "edits": "[{...}]". Real runs through such a gateway lost
// calls to "cannot unmarshal string into ... of type int", and one model then
// stopped using the view tool altogether. The arguments mean what they say, so
// the tools should take them.

func callWithArgs(t *testing.T, tool Tool, args string) ToolResult {
	t.Helper()
	res, err := tool.Run(context.Background(), "s1", "c1", args)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestViewAcceptsNumbersSentAsStrings(t *testing.T) {
	tools, _, path := dryFixture(t)
	args := `{"file_path":` + quoteJSON(path) + `,"offset":"1","limit":"1"}`

	res := callWithArgs(t, tools.viewTool(), args)

	if res.IsError {
		t.Fatalf("a string-typed offset/limit should be understood: %s", res.Content)
	}
	if !strings.Contains(res.Content, "beta") || strings.Contains(res.Content, "alpha") || strings.Contains(res.Content, "gamma") {
		t.Fatalf("offset 1, limit 1 should show only the second line:\n%s", res.Content)
	}
}

func TestMultiEditAcceptsEditsSentAsAJSONString(t *testing.T) {
	tools, _, path := dryFixture(t)
	tools.markViewed("s1", path)
	edits := `[{"old_string":"alpha","new_string":"ALPHA"}]`
	args := `{"file_path":` + quoteJSON(path) + `,"edits":` + quoteJSON(edits) + `}`

	res := callWithArgs(t, tools.multiEditTool(), args)

	if res.IsError {
		t.Fatalf("edits sent as a JSON string should be understood: %s", res.Content)
	}
	if got := readFile(t, path); !strings.HasPrefix(got, "ALPHA\n") {
		t.Fatalf("the edit was not applied: %q", got)
	}
}

func TestNestedBooleanSentAsAStringInsideEdits(t *testing.T) {
	tools, dir, _ := dryFixture(t)
	path := filepath.Join(dir, "rep.txt")
	if err := os.WriteFile(path, []byte("x x x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tools.markViewed("s1", path)
	args := `{"file_path":` + quoteJSON(path) + `,"edits":[{"old_string":"x","new_string":"y","replace_all":"true"}]}`

	res := callWithArgs(t, tools.multiEditTool(), args)

	if res.IsError {
		t.Fatalf("a string-typed replace_all should be understood: %s", res.Content)
	}
	if got := readFile(t, path); got != "y y y\n" {
		t.Fatalf("replace_all was not honoured: %q", got)
	}
}

func TestEmptyStringForANumberMeansNotGiven(t *testing.T) {
	tools, _, path := dryFixture(t)
	args := `{"file_path":` + quoteJSON(path) + `,"offset":"","limit":""}`

	res := callWithArgs(t, tools.viewTool(), args)

	if res.IsError || !strings.Contains(res.Content, "alpha") {
		t.Fatalf("empty strings should fall back to the defaults: %s", res.Content)
	}
}

func TestNonsenseStillGetsTheOriginalError(t *testing.T) {
	tools, _, path := dryFixture(t)
	args := `{"file_path":` + quoteJSON(path) + `,"offset":"a few"}`

	res := callWithArgs(t, tools.viewTool(), args)

	if !res.IsError || !strings.Contains(res.Content, "offset") {
		t.Fatalf("an offset that is not a number must still be reported by name: %q", res.Content)
	}
}

func TestStringFieldsAreLeftAlone(t *testing.T) {
	var a editArgs
	if err := DecodeArgs(`{"file_path":"a.txt","old_string":"123","new_string":"true"}`, &a); err != nil {
		t.Fatal(err)
	}
	if a.OldString != "123" || a.NewString != "true" {
		t.Fatalf("text meant as text must stay text: %+v", a)
	}
}

func quoteJSON(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}
