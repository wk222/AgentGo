package capability

// A machine-readable inventory of what this AgentGo can do.
//
// Why it exists: another agent (or a script, or a person reading a terminal) that
// wants to hand work to AgentGo has no way to discover its capabilities short of
// reading this repository. The bus already knows every tool, workflow, app, agent
// and channel; the inventory is that knowledge in a shape a caller can read.
//
// The shape follows the Gemini API CLI's --usage schema (E:\gemini-api-cli-main,
// internal/usage/schema.go): one self-describing document, grouped by kind, with
// the fields a caller needs to decide whether a capability fits — never a
// reference into the source tree.
//
// Two rules the document keeps:
//   - It reports, it does not grant. Reading an inventory never authorizes a call;
//     governance still decides every one.
//   - It is stable. Callers cache it, so fields are added, never repurposed, and
//     the schema version moves when the meaning of an existing field would change.

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// InventorySchemaVersion is the meaning of the fields in an Inventory. A caller
// that has cached an older document can tell whether it needs to re-read one.
const InventorySchemaVersion = 1

// Inventory is the whole capability surface in one document.
type Inventory struct {
	SchemaVersion int    `json:"schema_version"`
	Product       string `json:"product"`
	Summary       string `json:"summary"`
	// Kinds lists the kinds that may appear, so a caller can iterate without
	// inspecting the groups first.
	Kinds []string `json:"kinds"`
	// Capabilities are grouped by kind; each group is sorted by name.
	Capabilities map[string][]InventoryItem `json:"capabilities"`
	// Counts is a convenience so a caller can size the document without walking it.
	Counts map[string]int `json:"counts"`
	// Notes carries what a caller should know before using the document: it
	// describes, it does not authorize.
	Notes []string `json:"notes,omitempty"`
}

// InventoryItem is one capability, flattened to what a caller decides on.
type InventoryItem struct {
	Name string `json:"name"`
	// Description is the one-line summary the asset carries, if any.
	Description string `json:"description,omitempty"`
	// Scope is who the asset is for (agent, global, integration…).
	Scope string `json:"scope,omitempty"`
	// Risk is low / medium / high / critical when the asset declared one.
	Risk string `json:"risk,omitempty"`
	// Status is published / deprecated / … so a caller does not plan around a
	// retired capability.
	Status string `json:"status,omitempty"`
	// Source says where it came from (system, plugin name), for judging fit.
	Source string `json:"source,omitempty"`
	// Version is the asset's own version.
	Version string `json:"version,omitempty"`
	// Recommended marks the capabilities worth trying first.
	Recommended bool `json:"recommended,omitempty"`
	// Params is the tool's parameter JSON Schema, present only when the caller
	// asked for schemas (see BuildInventoryWithSchemas). It is omitted by
	// default because the whole document is 78 KB without it and several hundred
	// KB with it: a caller that only needs the list should not pay for the schemas.
	Params json.RawMessage `json:"params,omitempty"`
	// Metadata is the asset's remaining declared facts, kept verbatim.
	Metadata map[string]string `json:"metadata,omitempty"`
}

// InventoryKinds is the display order and the closed set of groups.
var InventoryKinds = []string{"tool", "skill", "workflow", "app", "agent", "channel", "memory"}

// BuildInventory renders the bus as an Inventory. product and summary label the
// document ("agentgo", "local-first desktop agent runtime"); an empty product
// becomes "agentgo".
//
// Deprecated capabilities are included and flagged rather than hidden: a caller
// that already used one needs to see that it is going away, which it cannot do if
// the entry silently disappears.
func (b *Bus) BuildInventory(product, summary string) Inventory {
	return b.buildInventory(product, summary, nil)
}

// SchemaProvider returns the parameter JSON Schema of one tool, or nil when the tool
// has none or is unknown. The bus takes it as a function rather than importing the
// tool registry: capability only describes assets, and a tool's schema lives with
// the tool (capability must not depend on tools, or tools could never depend on
// capability).
type SchemaProvider func(toolName string) json.RawMessage

// BuildInventoryWithSchemas is BuildInventory with each tool's parameter schema
// included, for a caller that wants to know how to call a tool and not only that it
// exists. The schemas make the document several times larger, so this is opt-in.
func (b *Bus) BuildInventoryWithSchemas(product, summary string, schemas SchemaProvider) Inventory {
	return b.buildInventory(product, summary, schemas)
}

func (b *Bus) buildInventory(product, summary string, schemas SchemaProvider) Inventory {
	if strings.TrimSpace(product) == "" {
		product = "agentgo"
	}
	inv := Inventory{
		SchemaVersion: InventorySchemaVersion,
		Product:       product,
		Summary:       summary,
		Kinds:         append([]string(nil), InventoryKinds...),
		Capabilities:  make(map[string][]InventoryItem, len(InventoryKinds)),
		Counts:        make(map[string]int, len(InventoryKinds)),
		Notes: []string{
			"This document describes capabilities; it does not authorize them. Every invocation is still decided by governance.",
			"Risk is the asset's own declaration, not a promise about a particular call: arguments can make a low-risk tool dangerous.",
			"Deprecated entries are listed and flagged so a caller can migrate instead of discovering the removal later.",
		},
	}
	if b == nil {
		return inv
	}

	byKind := make(map[string][]Grant, len(InventoryKinds))
	for _, g := range b.List("") {
		byKind[g.Kind] = append(byKind[g.Kind], g)
	}
	for _, kind := range InventoryKinds {
		grants := byKind[kind]
		items := make([]InventoryItem, 0, len(grants))
		for _, g := range grants {
			items = append(items, inventoryItem(g, kind, schemas))
		}
		sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
		inv.Capabilities[kind] = items
		inv.Counts[kind] = len(items)
	}

	// A kind the bus registered but InventoryKinds does not name would otherwise
	// vanish from the document, which is the one thing an inventory must not do.
	var extra []string
	for kind := range byKind {
		if !containsKind(InventoryKinds, kind) {
			extra = append(extra, kind)
		}
	}
	if len(extra) > 0 {
		sort.Strings(extra)
		for _, kind := range extra {
			grants := byKind[kind]
			items := make([]InventoryItem, 0, len(grants))
			for _, g := range grants {
				items = append(items, inventoryItem(g, kind, schemas))
			}
			sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
			inv.Capabilities[kind] = items
			inv.Counts[kind] = len(items)
			inv.Kinds = append(inv.Kinds, kind)
		}
		inv.Notes = append(inv.Notes,
			"Kinds beyond the documented list were registered at run time: "+strings.Join(extra, ", ")+".")
	}
	return inv
}

// inventoryItem renders one grant as an item. kind is passed through so a tool can
// get its parameter schema while any other kind of asset carries none.
func inventoryItem(g Grant, kind string, schemas SchemaProvider) InventoryItem {
	it := InventoryItem{
		Name:        g.Name,
		Description: g.Metadata["description"],
		Scope:       g.Scope,
		Risk:        strings.ToLower(g.RiskLevel),
		Status:      string(g.Status),
		Source:      g.Source,
		Version:     g.Version,
		Recommended: g.Recommended,
		Metadata:    inventoryMeta(g.Metadata),
	}
	if schemas != nil && kind == "tool" {
		it.Params = schemas(g.Name)
	}
	return it
}

// JSON renders the inventory as indented JSON, the form a caller parses.
func (inv Inventory) JSON() ([]byte, error) { return json.MarshalIndent(inv, "", "  ") }

// Text renders the inventory for a terminal or a chat card: one line per
// capability, grouped. It is a summary, not the contract — callers that need
// fields read JSON().
func (inv Inventory) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (inventory schema v%d)\n", inv.Product, inv.SchemaVersion)
	if inv.Summary != "" {
		fmt.Fprintf(&b, "%s\n", inv.Summary)
	}
	for _, kind := range inv.Kinds {
		items := inv.Capabilities[kind]
		if len(items) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n%s (%d)\n", kind, len(items))
		for _, it := range items {
			line := "  " + it.Name
			var tags []string
			if it.Risk != "" && it.Risk != "low" {
				tags = append(tags, it.Risk+" risk")
			}
			if it.Status != "" && it.Status != string(StatusPublished) {
				tags = append(tags, it.Status)
			}
			if it.Recommended {
				tags = append(tags, "recommended")
			}
			if len(tags) > 0 {
				line += "  [" + strings.Join(tags, ", ") + "]"
			}
			if it.Description != "" {
				line += "  " + clipInventory(it.Description, 90)
			}
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

// inventoryMeta drops the keys the item already exposes as fields, so the
// document does not say the same thing twice.
func inventoryMeta(meta map[string]string) map[string]string {
	if len(meta) == 0 {
		return nil
	}
	out := make(map[string]string, len(meta))
	for k, v := range meta {
		switch k {
		case "description", "risk", "status":
			continue
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func containsKind(kinds []string, kind string) bool {
	for _, k := range kinds {
		if k == kind {
			return true
		}
	}
	return false
}

func clipInventory(s string, max int) string {
	one := strings.Join(strings.Fields(s), " ")
	if len([]rune(one)) <= max {
		return one
	}
	return string([]rune(one)[:max-1]) + "…"
}
