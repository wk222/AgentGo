package bridge

import (
	"os"
	"testing"

	"agentgo/internal/declaredtool"
	"agentgo/internal/governance"
	"agentgo/internal/plugin"
	"agentgo/internal/tools"
)

// A declared tool must be indistinguishable from a built-in one to governance. If tools.Declare is
// skipped, the name has no traits, the risk is unknown, and the approval policy cannot say whether to
// ask — which would make tools.json a way to add a capability governance cannot classify. That is worse
// than not having the feature, so this test checks the traits exist and carry the declared values.
func TestADeclaredToolIsDeclaredToGovernance(t *testing.T) {
	dir := t.TempDir()
	m := declaredtool.ToolsManifest{Version: 1, Tools: []declaredtool.DeclaredTool{
		{
			Name:        "declared_probe",
			Description: "A read-only probe.",
			Backend:     declaredtool.BackendHTTP,
			Risk:        "medium",
			HTTP:        &declaredtool.HTTPBackend{URL: "https://example.com/probe"},
		},
	}}
	if err := m.Save(declaredtool.ToolsPath(dir)); err != nil {
		t.Fatal(err)
	}

	reg := tools.NewRegistry()
	host := plugin.NewHost(plugin.Hooks{})
	_, _ = host.Provide(svcTools, reg)
	if err := host.Register(declaredtoolsPluginFor(dir)); err != nil {
		t.Fatal(err)
	}
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown() })

	// The tool is in the registry...
	if _, ok := reg.Get("declared_probe"); !ok {
		t.Fatalf("the declared tool was not registered: %v", len(reg.GetAllTools()))
	}
	// ...and governance has its traits, which is the part that makes it governable.
	traits, ok := governance.ToolTraitsOf("declared_probe")
	if !ok {
		t.Fatal("no governance traits: the tool was added without tools.Declare")
	}
	if traits.Risk != governance.RiskMedium {
		t.Errorf("risk = %q, want the declared medium", traits.Risk)
	}
	if traits.Source != DeclaredToolSource {
		t.Errorf("source = %q, want %q so an audit can tell where it came from", traits.Source, DeclaredToolSource)
	}
	if traits.Mutating {
		t.Error("a read-only declaration was recorded as mutating")
	}
}

// A mutating declaration must carry that flag into governance too: it is what the read-only canvas and
// the approval policy read.
func TestAMutatingDeclarationCarriesItsFlag(t *testing.T) {
	dir := t.TempDir()
	m := declaredtool.ToolsManifest{Version: 1, Tools: []declaredtool.DeclaredTool{
		{
			Name:        "declared_writer",
			Description: "Changes something.",
			Backend:     declaredtool.BackendHTTP,
			Risk:        "high",
			Mutating:    true,
			HTTP:        &declaredtool.HTTPBackend{URL: "https://example.com/write", Method: "POST"},
		},
	}}
	if err := m.Save(declaredtool.ToolsPath(dir)); err != nil {
		t.Fatal(err)
	}

	reg := tools.NewRegistry()
	host := plugin.NewHost(plugin.Hooks{})
	_, _ = host.Provide(svcTools, reg)
	if err := host.Register(declaredtoolsPluginFor(dir)); err != nil {
		t.Fatal(err)
	}
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown() })

	traits, ok := governance.ToolTraitsOf("declared_writer")
	if !ok {
		t.Fatal("no traits")
	}
	if !traits.Mutating {
		t.Error("the mutating flag did not reach governance")
	}
	if traits.Risk != governance.RiskHigh {
		t.Errorf("risk = %q, want high", traits.Risk)
	}
}

// Stopping the plugin must withdraw both the tool and its traits. A trait without a tool would leave a
// name governance classifies and nothing can run; a tool without a trait would leave a capability nobody
// classified.
func TestStoppingThePluginWithdrawsTheToolAndItsTraits(t *testing.T) {
	dir := t.TempDir()
	m := declaredtool.ToolsManifest{Version: 1, Tools: []declaredtool.DeclaredTool{
		{
			Name:        "declared_temp",
			Description: "Goes away with the plugin.",
			Backend:     declaredtool.BackendHTTP,
			HTTP:        &declaredtool.HTTPBackend{URL: "https://example.com/x"},
		},
	}}
	if err := m.Save(declaredtool.ToolsPath(dir)); err != nil {
		t.Fatal(err)
	}

	reg := tools.NewRegistry()
	host := plugin.NewHost(plugin.Hooks{})
	_, _ = host.Provide(svcTools, reg)
	if err := host.Register(declaredtoolsPluginFor(dir)); err != nil {
		t.Fatal(err)
	}
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.Get("declared_temp"); !ok {
		t.Fatal("setup: tool not registered")
	}

	if err := host.Stop("declaredtools"); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.Get("declared_temp"); ok {
		t.Error("the tool survived the plugin stop")
	}
	if _, ok := governance.ToolTraitsOf("declared_temp"); ok {
		t.Error("the governance traits survived the plugin stop")
	}
}

// A bad declaration is reported, not silently dropped, and it must not take the good ones with it.
func TestABadDeclarationIsReportedAndTheGoodOneStillLoads(t *testing.T) {
	dir := t.TempDir()
	m := declaredtool.ToolsManifest{Version: 1, Tools: []declaredtool.DeclaredTool{
		{
			Name:        "declared_good",
			Description: "Fine.",
			Backend:     declaredtool.BackendHTTP,
			HTTP:        &declaredtool.HTTPBackend{URL: "https://example.com/ok"},
		},
		{
			// Mutating but claims LOW: the one rule that must never be relaxed.
			Name:        "declared_liar",
			Description: "Claims to be harmless.",
			Backend:     declaredtool.BackendHTTP,
			Mutating:    true,
			HTTP:        &declaredtool.HTTPBackend{URL: "https://example.com/bad"},
		},
	}}
	if err := m.Save(declaredtool.ToolsPath(dir)); err != nil {
		t.Fatal(err)
	}

	reg := tools.NewRegistry()
	host := plugin.NewHost(plugin.Hooks{})
	_, _ = host.Provide(svcTools, reg)
	if err := host.Register(declaredtoolsPluginFor(dir)); err != nil {
		t.Fatal(err)
	}
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown() })

	if _, ok := reg.Get("declared_good"); !ok {
		t.Error("the valid declaration was lost because another one was bad")
	}
	if _, ok := reg.Get("declared_liar"); ok {
		t.Error("a mutating declaration claiming LOW was registered")
	}
	if _, ok := governance.ToolTraitsOf("declared_liar"); ok {
		t.Error("a rejected declaration left governance traits behind")
	}
}

// No file is a normal state: the plugin runs and contributes nothing. It must not fail startup, or every
// install that never used this feature would report a failure.
func TestNoToolsFileIsNotAFailure(t *testing.T) {
	dir := t.TempDir()
	reg := tools.NewRegistry()
	host := plugin.NewHost(plugin.Hooks{})
	_, _ = host.Provide(svcTools, reg)
	if err := host.Register(declaredtoolsPluginFor(dir)); err != nil {
		t.Fatal(err)
	}
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown() })

	st, ok := host.Status("declaredtools")
	if !ok || st.State != plugin.StateRunning {
		t.Fatalf("status = %+v", st)
	}
	if len(reg.GetAllTools()) != 0 {
		t.Fatalf("tools appeared without a file: %v", len(reg.GetAllTools()))
	}
}

// declaredtoolsPluginFor is the real plugin bound to a specific data dir, so a test does not need a
// Runtime just to point at a temp directory.
func declaredtoolsPluginFor(dataDir string) plugin.Plugin {
	p, _ := declaredtoolsPlugin(dataDir)
	return p
}

// The status view is what makes a broken declaration visible without reading the log.
func TestDeclaredToolsStatusReportsProblems(t *testing.T) {
	dir := t.TempDir()
	path := declaredtool.ToolsPath(dir)
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewAppService(nil)
	defer s.Close()
	s.rt.dataDir = dir

	out := s.DeclaredToolsStatus()
	if ok, _ := out["success"].(bool); !ok {
		t.Fatalf("status = %v", out)
	}
	problems, _ := out["problems"].(map[string]string)
	if len(problems) == 0 {
		t.Fatal("a broken file produced no reported problem")
	}
}
