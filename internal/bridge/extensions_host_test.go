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

// ReadLLM exposes the API key, so it must answer only for extensions that declare "read-llm",
// and only when a usable model is configured.
func TestExtensionHostReadLLMIsPermissionGated(t *testing.T) {
	rt := &Runtime{llm: LLMConfig{APIBase: "https://llm.example/v1", APIKey: "sk-test", Model: "m1"}}

	denied := &extensionHost{rt: rt}
	if _, _, _, ok := denied.ReadLLM(); ok {
		t.Fatal("没有声明 read-llm 权限的扩展不能拿到模型密钥")
	}
	allowed := &extensionHost{rt: rt, readLLM: true}
	base, key, model, ok := allowed.ReadLLM()
	if !ok || base != "https://llm.example/v1" || key != "sk-test" || model != "m1" {
		t.Fatalf("声明了权限应拿到当前模型: %q %q %q %v", base, key, model, ok)
	}
	empty := &extensionHost{rt: &Runtime{llm: LLMConfig{APIBase: "https://llm.example/v1"}}, readLLM: true}
	if _, _, _, ok := empty.ReadLLM(); ok {
		t.Fatal("没配模型名时不能当作可用")
	}
	if _, _, _, ok := (&extensionHost{readLLM: true}).ReadLLM(); ok {
		t.Fatal("没有 runtime 不能 panic，也不能返回可用")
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
