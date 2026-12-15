package capability

import (
	"encoding/json"
	"strings"
	"testing"
)

// A caller that knows a tool exists but not how to call it still has to guess its
// arguments, and a guess it cannot check is how a call arrives with the wrong names.
// The schema is the answer, and it is opt-in because it multiplies the document.
func TestSchemasAreOptInAndBelongToToolsOnly(t *testing.T) {
	b := NewBus()
	b.Register("tool", "code_edit", "agent", map[string]string{"description": "change a file"})
	b.Register("workflow", "weekly", "global", map[string]string{"description": "a workflow"})

	schema := json.RawMessage(`{"type":"object","properties":{"file_path":{"type":"string"}}}`)
	provider := func(name string) json.RawMessage {
		if name == "code_edit" {
			return schema
		}
		return nil
	}

	// Without the option: no params anywhere.
	plain := b.BuildInventory("agentgo", "")
	for _, it := range plain.Capabilities["tool"] {
		if len(it.Params) != 0 {
			t.Errorf("%s: params should be absent by default", it.Name)
		}
	}

	// With it: the tool carries its schema, a non-tool kind does not.
	withSchemas := b.BuildInventoryWithSchemas("agentgo", "", provider)
	var edit InventoryItem
	for _, it := range withSchemas.Capabilities["tool"] {
		if it.Name == "code_edit" {
			edit = it
		}
	}
	if len(edit.Params) == 0 {
		t.Fatal("code_edit should carry its schema")
	}
	if !strings.Contains(string(edit.Params), "file_path") {
		t.Errorf("schema should name the argument: %s", edit.Params)
	}
	for _, it := range withSchemas.Capabilities["workflow"] {
		if len(it.Params) != 0 {
			t.Errorf("%s is not a tool and must not get a schema", it.Name)
		}
	}
}

// An unknown tool, or one that has no schema, must not invent one.
func TestAMissingSchemaIsLeftEmpty(t *testing.T) {
	b := NewBus()
	b.Register("tool", "get_current_time", "agent", nil)

	inv := b.BuildInventoryWithSchemas("agentgo", "", func(string) json.RawMessage { return nil })
	items := inv.Capabilities["tool"]
	if len(items) != 1 {
		t.Fatalf("items = %v", items)
	}
	if len(items[0].Params) != 0 {
		t.Errorf("no provider answer means no params, got %s", items[0].Params)
	}
	// And it still marshals: an empty RawMessage must not break the document.
	if _, err := inv.JSON(); err != nil {
		t.Fatalf("marshal: %v", err)
	}
}

// The document keeps its shape with schemas on: a caller written against the plain
// form must not break.
func TestSchemasDoNotChangeTheRestOfTheDocument(t *testing.T) {
	b := NewBus()
	b.Register("tool", "t1", "agent", map[string]string{"description": "d"})

	plain := b.BuildInventory("agentgo", "s")
	rich := b.BuildInventoryWithSchemas("agentgo", "s", func(string) json.RawMessage {
		return json.RawMessage(`{"type":"object"}`)
	})

	if plain.SchemaVersion != rich.SchemaVersion {
		t.Error("schema version must not move because params were included")
	}
	if plain.Product != rich.Product || plain.Summary != rich.Summary {
		t.Error("identity fields must match")
	}
	if len(rich.Kinds) != len(plain.Kinds) {
		t.Errorf("kinds changed: %v vs %v", rich.Kinds, plain.Kinds)
	}
	if rich.Counts["tool"] != plain.Counts["tool"] {
		t.Error("counts must not change")
	}
}

// The text form is for a person and stays readable: schemas are a JSON contract, not
// something to paste into a terminal listing.
func TestTheTextFormStaysShortWithSchemas(t *testing.T) {
	b := NewBus()
	b.Register("tool", "code_edit", "agent", map[string]string{"description": "change a file"})
	text := b.BuildInventoryWithSchemas("agentgo", "", func(string) json.RawMessage {
		return json.RawMessage(`{"type":"object","properties":{"deeply":{"type":"object"}}}`)
	}).Text()
	if strings.Contains(text, "properties") {
		t.Errorf("the text form should not print a schema:\n%s", text)
	}
	if !strings.Contains(text, "code_edit") {
		t.Error("it should still name the tool")
	}
}
