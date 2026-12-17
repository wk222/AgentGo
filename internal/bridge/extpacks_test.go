package bridge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentgo/internal/agent"
	"agentgo/internal/plugin"
	"agentgo/internal/tools"
)

func TestExtPacksLifecycleIPC(t *testing.T) {
	dataDir := t.TempDir()
	runner := &agent.Runner{}
	rt := (&Runtime{
		dataDir:     dataDir,
		toolReg:     tools.NewRegistry(),
		agentRunner: runner,
		skillLoader: newSkillLoader(t.TempDir(), dataDir),
	}).bindProactive()
	s := NewAppService(rt)
	defer s.Close()

	// Also provide svcAgent on this lightweight test host so prompt section registration exercises the full path.
	if _, err := s.plugins.Provide(svcAgent, runner); err != nil {
		// Ignore if already provided by another core plugin in test.
		_ = err
	}
	if err := s.plugins.Reload("extpacks"); err != nil {
		t.Fatalf("reload extpacks: %v", err)
	}
	if st, ok := s.plugins.Status("extpacks"); !ok || st.State != plugin.StateRunning {
		t.Fatalf("expected extpacks plugin running, got %+v (ok=%v)", st, ok)
	}

	// Create a valid sample Extension Pack source directory
	srcDir := filepath.Join(t.TempDir(), "sample-pack")
	if err := os.MkdirAll(filepath.Join(srcDir, "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srcDir, "experts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srcDir, "skills", "pack-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "prompts", "rule.md"), []byte("Sample extension prompt rule"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "experts", "pack-expert.md"), []byte("---\nname: 测试扩展专家\nsummary: 用于验证扩展加载与系统提示词注入效果\ncategory: code\n---\n在执行任何改动前先核对目录结构，保持改动聚焦、可验证，并简要列出每一步验证命令与结果。"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "skills", "pack-skill", "SKILL.md"), []byte("---\nname: pack-skill\ndescription: sample skill\n---\nStep 1"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{
  "id": "sample-pack",
  "name": "示例功能包",
  "version": "1.0.0",
  "prompt_sections": [{ "id": "rule", "title": "示例规则", "priority": 15, "file": "prompts/rule.md" }],
  "tools": [{
    "name": "ext_sample_git_ver",
    "description": "Sample read-only tool",
    "parameters": { "type": "object", "properties": {} },
    "backend": "command",
    "risk": "low",
    "command": { "program": "git", "args": ["--version"] }
  }],
  "hooks": {
    "PreToolUse": [{ "matcher": "Bash", "hooks": [{ "type": "command", "command": "exit 0" }] }]
  },
  "harnesses": [
    { "id": "sample-mode", "name": "示例模式", "label": "示例 Sample", "desc": "由扩展包动态注册的 Harness", "profile": "assistant", "canvas": "deep" }
  ],
  "subagents": [
    { "id": "reviewer", "name": "扩展审阅员", "role": "代码复核", "system_prompt": "只做复核建议。" }
  ],
  "proactive_rules": [
    { "id": "sample-err", "signal_kind": "error", "task": "排查示例异常", "action_kind": "suggest" }
  ]
}`
	if err := os.WriteFile(filepath.Join(srcDir, "extension.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	res := s.InstallExtensionPack(srcDir, "")
	if res["success"] != true {
		t.Fatalf("InstallExtensionPack failed: %+v", res)
	}

	if _, ok := rt.toolReg.Get("ext_sample_git_ver"); !ok {
		t.Fatalf("expected ext_sample_git_ver registered immediately")
	}
	if _, ok := rt.expertLibrary().Get("pack-expert"); !ok {
		t.Fatalf("expected pack-expert in expertLibrary immediately")
	}
	if !rt.skillExists("pack-skill") {
		t.Fatalf("expected pack-skill active via skillLoader")
	}
	if block := runner.PromptSectionsBlock("s1"); !strings.Contains(block, "Sample extension prompt rule") {
		t.Fatalf("expected prompt section active, got %q", block)
	}
	if _, ok := agent.HarnessByID("sample-mode"); !ok {
		t.Fatalf("expected extension-contributed harness sample-mode registered")
	}
	if len(rt.ExtensionProactiveRules()) != 1 {
		t.Fatalf("expected 1 extension proactive rule loaded, got %+v", rt.ExtensionProactiveRules())
	}

	// Disable withdraws contributions cleanly
	if r := s.SetExtensionPackEnabled("sample-pack", false); r["success"] != true {
		t.Fatalf("SetExtensionPackEnabled(false) failed: %+v", r)
	}
	if _, ok := rt.toolReg.Get("ext_sample_git_ver"); ok {
		t.Fatalf("expected ext_sample_git_ver withdrawn after disabling")
	}
	if _, ok := rt.expertLibrary().Get("pack-expert"); ok {
		t.Fatalf("expected pack-expert withdrawn after disabling")
	}
	if block := runner.PromptSectionsBlock("s1"); strings.Contains(block, "Sample extension prompt rule") {
		t.Fatalf("expected prompt section withdrawn after disabling, got %q", block)
	}
	if _, ok := agent.HarnessByID("sample-mode"); ok {
		t.Fatalf("expected extension-contributed harness sample-mode withdrawn after disabling")
	}
	if len(rt.ExtensionProactiveRules()) != 0 {
		t.Fatalf("expected extension proactive rules cleared after disabling, got %+v", rt.ExtensionProactiveRules())
	}

	// Uninstall removes pack
	if r := s.UninstallExtensionPack("sample-pack"); r["success"] != true {
		t.Fatalf("UninstallExtensionPack failed: %+v", r)
	}
	list := s.ListExtensionPacks()
	if list["total"] != 0 {
		t.Fatalf("expected 0 packs after uninstall, got %+v", list)
	}

	// Test Unified Capability Hub & ExportExtensionPack
	reg := s.ListExtensionRegistry("")
	if reg["success"] != true {
		t.Fatalf("ListExtensionRegistry failed: %+v", reg)
	}
	hub := s.GetUnifiedCapabilityHub()
	if hub["success"] != true {
		t.Fatalf("GetUnifiedCapabilityHub failed: %+v", hub)
	}

	outBase := t.TempDir()
	expPayload := `{"id":"exported-pack","name":"导出合集","description":"roundtrip","output_dir":` + `"` + filepath.ToSlash(outBase) + `"` + `,"prompt_title":"协作守则","prompt_content":"Always verify results.","install_after":true}`
	expRes := s.ExportExtensionPack(expPayload)
	if expRes["success"] != true || expRes["installed"] != true {
		t.Fatalf("ExportExtensionPack failed: %+v", expRes)
	}
	listAfter := s.ListExtensionPacks()
	if listAfter["total"] != 1 {
		t.Fatalf("expected 1 pack after export+install, got %+v", listAfter)
	}
}

func TestExtPackServiceAndLLMPresetIPC(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		case "/ui/api/accounts":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"accounts": []map[string]any{{"name": "main", "api_key": "sk-mock-loopback-key"}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	SetDataDir(dataDir)
	t.Cleanup(func() { SetDataDir("") })

	rt := (&Runtime{
		dataDir:     dataDir,
		toolReg:     tools.NewRegistry(),
		agentRunner: &agent.Runner{},
	}).bindProactive()
	s := NewAppService(rt)
	t.Cleanup(func() { s.Close() })

	srcDir := t.TempDir()
	manifest := `{
  "schema_version": 1,
  "id": "local-gateway-pack",
  "name": "Local Gateway Pack",
  "visibility": "private",
  "services": [{
    "id": "gw",
    "name": "Mock Gateway",
    "command": "nonexistent-should-adopt",
    "health_url": "` + srv.URL + `/health"
  }],
  "llm_presets": [{
    "id": "local-default",
    "name": "Local Mock Model",
    "api_base": "` + srv.URL + `/v1",
    "default_model": "mock-ds4",
    "models": ["mock-ds4", "mock-qwen"],
    "api_key_url": "` + srv.URL + `/ui/api/accounts",
    "service_id": "gw"
  }]
}`
	if err := os.WriteFile(filepath.Join(srcDir, "extension.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	if res := s.InstallExtensionPack(srcDir, ""); res["success"] != true {
		t.Fatalf("InstallExtensionPack failed: %+v", res)
	}

	svcsRes := s.ListExtensionServices()
	if svcsRes["success"] != true {
		t.Fatalf("ListExtensionServices failed: %+v", svcsRes)
	}

	presetsRes := s.ListExtensionLLMPresets()
	if presetsRes["success"] != true {
		t.Fatalf("ListExtensionLLMPresets failed: %+v", presetsRes)
	}

	applyRes := s.ApplyExtensionLLMPreset("local-gateway-pack", "local-default", "mock-qwen")
	if applyRes["success"] != true || applyRes["model"] != "mock-qwen" || applyRes["api_key_set"] != true {
		t.Fatalf("ApplyExtensionLLMPreset failed: %+v", applyRes)
	}
	if cfg := rt.LLMConfig(); cfg.APIKey != "sk-mock-loopback-key" || cfg.Model != "mock-qwen" {
		t.Fatalf("runtime LLM config mismatch: %+v", cfg)
	}
}
