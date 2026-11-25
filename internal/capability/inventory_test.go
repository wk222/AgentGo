package capability

import (
	"encoding/json"
	"strings"
	"testing"
)

func seededBus() *Bus {
	b := NewBus()
	b.Register("tool", "read_workspace_file", "agent", map[string]string{"description": "Read a file in the workspace"})
	b.Register("tool", "execute_bash", "agent", map[string]string{"description": "Run a command", "risk": "high"})
	b.Register("workflow", "weekly-report", "global", map[string]string{"description": "Build the weekly report"})
	b.Register("skill", "office-docx", "global", map[string]string{"description": "Write Word documents"})
	return b
}

// The document has to be self-describing: a caller reads the version and the
// kind list without inspecting the groups first.
func TestInventoryIsSelfDescribing(t *testing.T) {
	inv := seededBus().BuildInventory("", "test runtime")
	if inv.SchemaVersion != InventorySchemaVersion {
		t.Errorf("schema version = %d", inv.SchemaVersion)
	}
	if inv.Product != "agentgo" {
		t.Errorf("empty product should default to agentgo, got %q", inv.Product)
	}
	if len(inv.Kinds) == 0 {
		t.Fatal("kinds must be listed")
	}
	b, err := inv.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var round map[string]any
	if err := json.Unmarshal(b, &round); err != nil {
		t.Fatalf("the document must be valid JSON: %v", err)
	}
	for _, key := range []string{"schema_version", "product", "kinds", "capabilities", "counts"} {
		if _, ok := round[key]; !ok {
			t.Errorf("document is missing %q", key)
		}
	}
}

// Every registered capability appears, grouped by kind and sorted by name, with
// the fields a caller decides on.
func TestInventoryListsEveryCapability(t *testing.T) {
	inv := seededBus().BuildInventory("agentgo", "")

	tools := inv.Capabilities["tool"]
	if len(tools) != 2 {
		t.Fatalf("tools = %v", tools)
	}
	if tools[0].Name != "execute_bash" || tools[1].Name != "read_workspace_file" {
		t.Errorf("tools should be sorted by name, got %v, %v", tools[0].Name, tools[1].Name)
	}
	if tools[0].Description != "Run a command" {
		t.Errorf("description should come through, got %q", tools[0].Description)
	}
	if inv.Counts["tool"] != 2 || inv.Counts["workflow"] != 1 {
		t.Errorf("counts = %v", inv.Counts)
	}
	if len(inv.Capabilities["workflow"]) != 1 || inv.Capabilities["workflow"][0].Name != "weekly-report" {
		t.Errorf("workflow group = %v", inv.Capabilities["workflow"])
	}
}

// The document reports, it does not authorize: the note has to say so, because a
// caller that reads it as permission would be wrong.
func TestInventorySaysItDoesNotAuthorize(t *testing.T) {
	inv := seededBus().BuildInventory("agentgo", "")
	joined := strings.Join(inv.Notes, " ")
	if !strings.Contains(joined, "does not authorize") {
		t.Fatalf("notes should be explicit about authorization: %v", inv.Notes)
	}
}

// A kind the documented list does not name must still appear: an inventory that
// silently drops a whole group is worse than no inventory.
func TestInventoryKeepsUnexpectedKinds(t *testing.T) {
	b := NewBus()
	b.Register("tool", "a", "agent", nil)
	b.Register("experiment", "sweep-1", "global", map[string]string{"description": "a custom kind"})

	inv := b.BuildInventory("agentgo", "")
	items, ok := inv.Capabilities["experiment"]
	if !ok || len(items) != 1 || items[0].Name != "sweep-1" {
		t.Fatalf("custom kind was dropped: %v", inv.Capabilities)
	}
	if !containsKind(inv.Kinds, "experiment") {
		t.Errorf("kinds should mention the extra group: %v", inv.Kinds)
	}
	if !strings.Contains(strings.Join(inv.Notes, " "), "experiment") {
		t.Errorf("notes should say a kind was added at run time: %v", inv.Notes)
	}
}

// Deprecated assets are listed and flagged rather than hidden, so a caller that
// depends on one sees the migration coming.
func TestInventoryFlagsDeprecatedEntries(t *testing.T) {
	b := NewBus()
	g := b.Register("tool", "old_way", "agent", nil)
	if err := b.Deprecate(g.ID, "new_way"); err != nil {
		t.Fatal(err)
	}
	inv := b.BuildInventory("agentgo", "")
	items := inv.Capabilities["tool"]
	if len(items) != 1 {
		t.Fatalf("items = %v", items)
	}
	if items[0].Status != string(StatusDeprecated) {
		t.Errorf("status = %q, want deprecated", items[0].Status)
	}
}

// The text form is for a person: one line per capability, grouped, no JSON.
func TestInventoryTextIsReadable(t *testing.T) {
	text := seededBus().BuildInventory("agentgo", "test runtime").Text()
	for _, want := range []string{"agentgo", "tool (2)", "execute_bash", "workflow (1)", "weekly-report", "high risk"} {
		if !strings.Contains(text, want) {
			t.Errorf("text should mention %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "{") {
		t.Errorf("the text form should not be JSON:\n%s", text)
	}
}

// A nil bus still renders a valid, empty document: callers should not have to
// special-case a runtime that has registered nothing yet.
func TestInventoryOfAnEmptyBusIsStillValid(t *testing.T) {
	var b *Bus
	inv := b.BuildInventory("agentgo", "")
	if inv.SchemaVersion != InventorySchemaVersion {
		t.Error("schema version should be set")
	}
	if _, err := inv.JSON(); err != nil {
		t.Fatalf("empty inventory must still marshal: %v", err)
	}
}

// Metadata the item already shows as a field is not repeated inside metadata.
func TestInventoryDoesNotRepeatFieldsInMetadata(t *testing.T) {
	b := NewBus()
	b.Register("tool", "x", "agent", map[string]string{
		"description": "the summary", "risk": "high", "status": "published", "owner_team": "infra",
	})
	it := b.BuildInventory("agentgo", "").Capabilities["tool"][0]
	if it.Metadata["description"] != "" || it.Metadata["risk"] != "" || it.Metadata["status"] != "" {
		t.Errorf("fields repeated in metadata: %v", it.Metadata)
	}
	if it.Metadata["owner_team"] != "infra" {
		t.Errorf("other metadata should survive: %v", it.Metadata)
	}
}
