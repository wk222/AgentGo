package extension_test

import (
	"context"
	"testing"

	"agentgo/internal/extension"
)

type fakeExt struct{ id string }

func (f *fakeExt) Manifest() extension.Manifest {
	return extension.Manifest{ID: f.id, Label: f.id}
}
func (f *fakeExt) Start(context.Context, extension.Host) error { return nil }
func (f *fakeExt) Call(context.Context, string, string) map[string]any {
	return map[string]any{"ok": true}
}
func (f *fakeExt) Stop() {}

func TestRegistryDedupesAndFindsByID(t *testing.T) {
	extension.Register(&fakeExt{id: "demo-ext"})
	extension.Register(&fakeExt{id: "demo-ext"})
	extension.Register(nil)
	ext, ok := extension.Find("demo-ext")
	if !ok || ext.Manifest().ID != "demo-ext" {
		t.Fatalf("registered extension not found: %v %v", ext, ok)
	}
	if _, ok := extension.Find("missing"); ok {
		t.Fatal("unknown id must not be found")
	}
	count := 0
	for _, e := range extension.All() {
		if e.Manifest().ID == "demo-ext" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("duplicate registration must be ignored, got %d", count)
	}
}

func TestEnvNamespaceAndEnableSwitch(t *testing.T) {
	if got := extension.EnvKey("cloud-pc", "auto_llm"); got != "AGENTGO_EXT_CLOUD_PC_AUTO_LLM" {
		t.Fatalf("EnvKey = %q", got)
	}
	t.Setenv("AGENTGO_EXT_DEMO_EXT", "off")
	if extension.Enabled("demo-ext") {
		t.Fatal("AGENTGO_EXT_DEMO_EXT=off must disable the extension")
	}
	t.Setenv("AGENTGO_EXT_DEMO_EXT", "")
	if !extension.Enabled("demo-ext") {
		t.Fatal("unset switch must enable the extension")
	}
}
