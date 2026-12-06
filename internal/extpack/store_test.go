package extpack

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreInstallToggleUninstallAndBundle(t *testing.T) {
	srcRoot := t.TempDir()
	packSrc := filepath.Join(srcRoot, "demo-pack")
	if err := os.MkdirAll(filepath.Join(packSrc, "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(packSrc, "skills", "demo-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(packSrc, "experts"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(packSrc, "prompts", "policy.md"), []byte("Always verify before writing."), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packSrc, "skills", "demo-skill", "SKILL.md"), []byte("---\nname: demo-skill\ndescription: demo\n---\nBody"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packSrc, "experts", "demo-expert.md"), []byte("---\nname: 示例专家\nsummary: 测试用专家\n---\n规则"), 0o644); err != nil {
		t.Fatal(err)
	}

	manifestJSON := `{
  "schema_version": 1,
  "id": "demo-pack",
  "name": "示例扩展包",
  "version": "1.0.0",
  "description": "集成工具、钩子、提示词、专家与技能",
  "prompt_sections": [
    { "id": "sec", "title": "扩展安全策略", "priority": 20, "file": "prompts/policy.md" }
  ],
  "tools": [
    {
      "name": "ext_demo_echo",
      "description": "Echo via configured command",
      "parameters": { "type": "object", "properties": { "msg": { "type": "string" } } },
      "backend": "command",
      "risk": "low",
      "command": { "program": "git", "args": ["--version"] }
    }
  ],
  "hooks": {
    "PreToolUse": [
      { "matcher": "Bash", "hooks": [{ "type": "command", "command": "python \"${EXT_DIR}/prompts/policy.md\"" }] }
    ]
  }
}`
	if err := os.WriteFile(filepath.Join(packSrc, ManifestFileName), []byte(manifestJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	dataDir := t.TempDir()
	store := NewStore(dataDir)

	item, err := store.Install(context.Background(), srcRoot, "demo-pack")
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if item.ID != "demo-pack" || !item.Enabled {
		t.Fatalf("unexpected installed item: %+v", item)
	}
	if item.Counts.Tools != 1 || item.Counts.Hooks != 1 || item.Counts.PromptSections != 1 || item.Counts.Skills != 1 || item.Counts.Experts != 1 {
		t.Fatalf("unexpected counts: %+v (problems=%v)", item.Counts, item.Problems)
	}

	bundle := store.ActiveContributions()
	if bundle.PackCount != 1 || len(bundle.Tools) != 1 || bundle.Hooks.Count() != 1 || len(bundle.PromptSections) != 1 || len(bundle.SkillDirs) != 1 || len(bundle.ExpertDirs) != 1 {
		t.Fatalf("unexpected active bundle: %+v", bundle)
	}
	preHooks := bundle.Hooks.For("PreToolUse")
	if len(preHooks) != 1 || strings.Contains(preHooks[0].Command, "${EXT_DIR}") {
		t.Fatalf("expected ${EXT_DIR} expanded in hook command, got %+v", preHooks)
	}

	// Disable withdraws contributions without deleting files
	if err := store.SetEnabled("demo-pack", false); err != nil {
		t.Fatal(err)
	}
	disabledBundle := store.ActiveContributions()
	if disabledBundle.PackCount != 0 || len(disabledBundle.Tools) != 0 || disabledBundle.Hooks.Count() != 0 {
		t.Fatalf("expected empty bundle when disabled, got %+v", disabledBundle)
	}

	// Re-enable restores contributions
	if err := store.SetEnabled("demo-pack", true); err != nil {
		t.Fatal(err)
	}
	if b2 := store.ActiveContributions(); b2.PackCount != 1 {
		t.Fatalf("expected pack restored, got %+v", b2)
	}

	// Uninstall removes pack cleanly
	if err := store.Uninstall("demo-pack"); err != nil {
		t.Fatal(err)
	}
	list, err := store.List()
	if err != nil || len(list) != 0 {
		t.Fatalf("expected empty list after uninstall, got list=%+v err=%v", list, err)
	}
}

func TestSafeJoinRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	if _, err := safeJoin(root, "../outside"); err == nil {
		t.Fatalf("expected path traversal rejection")
	}
}

func TestInstallSiblingPublicExtensionsRepo(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..", "agentgo-extensions")
	if _, err := os.Stat(filepath.Join(repoRoot, "registry.json")); err != nil {
		t.Skip("sibling agentgo-extensions repository not present in checkout")
	}

	store := NewStore(t.TempDir())
	subdirs := []string{
		"extensions/security-guard",
		"extensions/git-release-kit",
		"extensions/weekly-report-pack",
		"extensions/api-smoke-tester",
		"extensions/proactive-ops-squad",
		"extensions/media-studio-kit",
		"templates/starter-tool",
		"templates/starter-hook",
		"templates/starter-pack",
	}
	for _, sub := range subdirs {
		item, err := store.Install(context.Background(), repoRoot, sub)
		if err != nil {
			t.Fatalf("Install(%s) failed: %v", sub, err)
		}
		if len(item.Problems) > 0 {
			t.Fatalf("Pack %s reported problems: %+v", sub, item.Problems)
		}
	}

	bundle := store.ActiveContributions()
	if bundle.PackCount != len(subdirs) {
		t.Fatalf("expected %d active packs, got %d", len(subdirs), bundle.PackCount)
	}
	if len(bundle.ToolProblems) > 0 {
		t.Fatalf("unexpected tool problems: %+v", bundle.ToolProblems)
	}
	if len(bundle.HookProblems) > 0 {
		t.Fatalf("unexpected hook problems: %+v", bundle.HookProblems)
	}
	if len(bundle.Tools) != 4 {
		t.Fatalf("expected 4 tools (ext_git_recent_commits, ext_http_health_probe, ext_ffprobe_inspect, ext_starter_echo), got %d", len(bundle.Tools))
	}
	if len(bundle.Harnesses) < 2 {
		t.Fatalf("expected >= 2 extension harnesses, got %d", len(bundle.Harnesses))
	}
	if len(bundle.Subagents) < 2 {
		t.Fatalf("expected >= 2 extension subagents, got %d", len(bundle.Subagents))
	}
	if len(bundle.ProactiveRules) < 1 {
		t.Fatalf("expected >= 1 extension proactive rule, got %d", len(bundle.ProactiveRules))
	}
	if bundle.Hooks.Count() < 2 {
		t.Fatalf("expected >= 2 hooks, got %d", bundle.Hooks.Count())
	}
	if len(bundle.PromptSections) < 6 {
		t.Fatalf("expected >= 6 prompt sections, got %d", len(bundle.PromptSections))
	}
}

func TestLoadRegistryAndExportRoundTrip(t *testing.T) {
	// Test ExportPack round-trip into Store.InstallFromDir
	outRoot := t.TempDir()
	wfJSON := []byte(`{"id":"wf-demo","name":"Demo Flow","description":"test","nodes":[{"id":"s","type":"start"},{"id":"e","type":"end"}],"edges":[{"from":"s","to":"e"}]}`)
	destDir, manifest, err := ExportPack(ExportRequest{
		ID:                   "exported-demo",
		Name:                 "导出的示例包",
		Description:          "打包工作流与微应用",
		OutputDir:            outRoot,
		PromptSectionTitle:   "导出规范",
		PromptSectionContent: "Always cite verified files.",
		Workflows:            map[string][]byte{"demo": wfJSON},
		Apps: []ExportAppSource{
			{Decl: AppDecl{Name: "demo-app", Description: "Demo micro app", Kind: "agent", SystemPrompt: "hi"}},
		},
	})
	if err != nil {
		t.Fatalf("ExportPack failed: %v", err)
	}
	if manifest.ID != "exported-demo" || len(manifest.Apps) != 1 {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}

	dataDir := t.TempDir()
	store := NewStore(dataDir)
	installed, err := store.InstallFromDir(destDir, "local-export")
	if err != nil {
		t.Fatalf("InstallFromDir failed: %v", err)
	}
	if installed.Counts.Workflows != 1 || installed.Counts.Apps != 1 || installed.Counts.PromptSections != 1 {
		t.Fatalf("unexpected counts after export install: %+v", installed.Counts)
	}

	bundle := store.ActiveContributions()
	if len(bundle.Workflows) != 1 || len(bundle.Apps) != 1 {
		t.Fatalf("expected resolved workflow & app in active bundle: %+v", bundle)
	}

	// Test LoadRegistry against synthetic registry
	regDir := t.TempDir()
	regJSON := `{"updated_at":"2026-12-06","extensions":[{"id":"exported-demo","name":"导出的示例包","path":"exported-demo","capabilities":["workflows","apps"]}]}`
	if err := os.WriteFile(filepath.Join(regDir, RegistryFileName), []byte(regJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := store.LoadRegistry(context.Background(), regDir)
	if err != nil {
		t.Fatalf("LoadRegistry failed: %v", err)
	}
	if len(cat.Entries) != 1 || !cat.Entries[0].Installed || !cat.Entries[0].Enabled {
		t.Fatalf("expected installed/enabled state merged into registry entry: %+v", cat.Entries)
	}
}

func TestExportPackBlocksLeakyContent(t *testing.T) {
	outRoot := t.TempDir()
	_, _, err := ExportPack(ExportRequest{
		ID:                   "leaky-pack",
		Name:                 "Unsafe Pack",
		OutputDir:            outRoot,
		PromptSectionTitle:   "Leaked Secret",
		PromptSectionContent: "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0B",
	})
	if err == nil {
		t.Fatalf("expected ExportPack to block private key leak via evolution.Guard")
	}
	if _, statErr := os.Stat(filepath.Join(outRoot, "leaky-pack")); !os.IsNotExist(statErr) {
		t.Fatalf("expected leaked export directory to be cleaned up, got statErr=%v", statErr)
	}
}
