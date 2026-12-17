package bridge

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"agentgo/internal/agent"
	"agentgo/internal/apps"
	"agentgo/internal/tools"
	"agentgo/internal/workflow"
)

func newExtPackAssetsService(t *testing.T) (*AppService, *workflow.Store, *apps.Store) {
	t.Helper()
	dataDir := t.TempDir()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	wfStore, err := workflow.NewStore(db)
	if err != nil {
		t.Fatal(err)
	}
	appStore, err := apps.NewStore(db)
	if err != nil {
		t.Fatal(err)
	}
	rt := (&Runtime{
		dataDir:     dataDir,
		toolReg:     tools.NewRegistry(),
		agentRunner: &agent.Runner{},
		skillLoader: newSkillLoader(t.TempDir(), dataDir),
		wfStore:     wfStore,
		appStore:    appStore,
		appsRoot:    filepath.Join(dataDir, "apps"),
	}).bindHosts()
	s := NewAppService(rt)
	t.Cleanup(func() { s.Close() })
	if err := s.plugins.Reload("extpacks"); err != nil {
		t.Fatalf("reload extpacks: %v", err)
	}
	return s, wfStore, appStore
}

func writeAssetsPack(t *testing.T, workflowName string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "assets-pack")
	if err := os.MkdirAll(filepath.Join(dir, "workflows"), 0o755); err != nil {
		t.Fatal(err)
	}
	def, err := json.Marshal(workflow.Definition{ID: "wf-pack", Name: workflowName})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "workflows", "wf-pack.json"), def, 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{"id":"assets-pack","name":"资产包","version":"1.0.0",
  "apps":[{"name":"pack-app","kind":"agent","system_prompt":"只做复核"}]}`
	if err := os.WriteFile(filepath.Join(dir, "extension.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// An installed pack's workflow and app land in the shared stores tagged with the pack that owns them.
func TestExtPackWorkflowAndAppAreMirroredIntoSharedStores(t *testing.T) {
	s, wfStore, appStore := newExtPackAssetsService(t)
	if res := s.InstallExtensionPack(writeAssetsPack(t, "pack flow"), ""); res["success"] != true {
		t.Fatalf("install: %+v", res)
	}
	def, err := wfStore.Get("wf-pack")
	if err != nil {
		t.Fatalf("workflow not mirrored: %v", err)
	}
	if def.Meta["source"] != "extpack" || def.Meta["pack_id"] != "assets-pack" {
		t.Fatalf("workflow provenance = %+v", def.Meta)
	}
	app, err := appStore.GetByName(context.Background(), "pack-app")
	if err != nil {
		t.Fatalf("app not mirrored: %v", err)
	}
	if app.Metadata["source"] != "extpack" || app.Metadata["pack_id"] != "assets-pack" {
		t.Fatalf("app provenance = %+v", app.Metadata)
	}
}

// Reloading re-applies the pack's own copy of its workflows over whatever is in the store.
func TestExtPackReloadOverwritesWorkflowEditedByUser(t *testing.T) {
	s, wfStore, _ := newExtPackAssetsService(t)
	if res := s.InstallExtensionPack(writeAssetsPack(t, "pack flow"), ""); res["success"] != true {
		t.Fatalf("install: %+v", res)
	}
	def, err := wfStore.Get("wf-pack")
	if err != nil {
		t.Fatal(err)
	}
	def.Name = "edited by user"
	if err := wfStore.Save(def); err != nil {
		t.Fatal(err)
	}
	s.ReloadExtensionPacks()
	got, err := wfStore.Get("wf-pack")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "pack flow" {
		t.Fatalf("workflow name after reload = %q; the pack's copy is expected to win", got.Name)
	}
}

// Disabling or uninstalling a pack withdraws its in-memory contributions but leaves the mirrored
// workflow and app in the shared stores.
func TestExtPackUninstallLeavesMirroredWorkflowAndApp(t *testing.T) {
	s, wfStore, appStore := newExtPackAssetsService(t)
	if res := s.InstallExtensionPack(writeAssetsPack(t, "pack flow"), ""); res["success"] != true {
		t.Fatalf("install: %+v", res)
	}
	if r := s.SetExtensionPackEnabled("assets-pack", false); r["success"] != true {
		t.Fatalf("disable: %+v", r)
	}
	if r := s.UninstallExtensionPack("assets-pack"); r["success"] != true {
		t.Fatalf("uninstall: %+v", r)
	}
	if _, err := wfStore.Get("wf-pack"); err != nil {
		t.Fatalf("workflow was removed with the pack: %v", err)
	}
	if _, err := appStore.GetByName(context.Background(), "pack-app"); err != nil {
		t.Fatalf("app was removed with the pack: %v", err)
	}
}
