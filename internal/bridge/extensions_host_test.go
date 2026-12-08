package bridge

import (
	"context"
	"testing"

	"agentgo/internal/extension"
)

type fakeExtension struct{ id string }

func (f *fakeExtension) Manifest() extension.Manifest {
	return extension.Manifest{ID: f.id, Label: "Fake", Contributes: []string{"settings-card"}}
}
func (f *fakeExtension) Start(context.Context, extension.Host) error { return nil }
func (f *fakeExtension) Call(_ context.Context, action, payload string) map[string]any {
	return map[string]any{"ok": true, "action": action, "payload": payload}
}
func (f *fakeExtension) Stop() {}

func TestExtensionCallRoutesByID(t *testing.T) {
	ext := &fakeExtension{id: "fake-ext-for-test"}
	runningExtensions.Store(ext.id, ext)
	t.Cleanup(func() { runningExtensions.Delete(ext.id) })

	s := &AppService{}
	res := s.ExtensionCall(context.Background(), "fake-ext-for-test", "status", "{}")
	if res["ok"] != true || res["action"] != "status" {
		t.Fatalf("ExtensionCall should route to the running extension: %v", res)
	}
	res = s.ExtensionCall(context.Background(), "not-installed", "status", "{}")
	if res["ok"] != false {
		t.Fatalf("unknown extension must answer not-enabled: %v", res)
	}
}

func TestExtensionPluginSkipsDisabledAndNilRuntime(t *testing.T) {
	ext := &fakeExtension{id: "fake-ext-for-test"}
	if _, ok := extensionPlugin(nil, ext); ok {
		t.Fatal("nil runtime must skip extension assembly")
	}
	t.Setenv("AGENTGO_EXT_FAKE_EXT_FOR_TEST", "off")
	rt := &Runtime{}
	if _, ok := extensionPlugin(rt, ext); ok {
		t.Fatal("AGENTGO_EXT_<ID>=off must skip the extension")
	}
}
