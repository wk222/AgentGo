package bridge

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	if def.Meta["source"] != "extpack" || def.Meta["pack_id"] != "assets-pack" || def.Meta["pack_sha"] == "" {
		t.Fatalf("workflow provenance = %+v", def.Meta)
	}
	app, err := appStore.GetByName(context.Background(), "pack-app")
	if err != nil {
		t.Fatalf("app not mirrored: %v", err)
	}
	if app.Metadata["source"] != "extpack" || app.Metadata["pack_id"] != "assets-pack" || app.Metadata["pack_sha"] == "" {
		t.Fatalf("app provenance = %+v", app.Metadata)
	}
}

func installAssetsPack(t *testing.T, s *AppService, workflowName string) {
	t.Helper()
	if res := s.InstallExtensionPack(writeAssetsPack(t, workflowName), ""); res["success"] != true {
		t.Fatalf("install: %+v", res)
	}
}

func rewriteInstalledWorkflow(t *testing.T, s *AppService, name string) {
	t.Helper()
	def, err := json.Marshal(workflow.Definition{ID: "wf-pack", Name: name})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.rt.DataDir(), "extensions", "assets-pack", "workflows", "wf-pack.json")
	if err := os.WriteFile(path, def, 0o644); err != nil {
		t.Fatal(err)
	}
}

// A workflow the user edited keeps their edit when the pack reloads.
func TestExtPackReloadKeepsWorkflowEditedByUser(t *testing.T) {
	s, wfStore, _ := newExtPackAssetsService(t)
	installAssetsPack(t, s, "pack flow")
	def, err := wfStore.Get("wf-pack")
	if err != nil {
		t.Fatal(err)
	}
	def.Name = "edited by user"
	if err := wfStore.Save(def); err != nil {
		t.Fatal(err)
	}
	rewriteInstalledWorkflow(t, s, "pack flow v2")
	s.ReloadExtensionPacks()
	got, _ := wfStore.Get("wf-pack")
	if got.Name != "edited by user" {
		t.Fatalf("workflow name after reload = %q; the user's edit must survive", got.Name)
	}
}

// A workflow nobody touched follows the pack when the pack changes it.
func TestExtPackReloadUpgradesUntouchedWorkflow(t *testing.T) {
	s, wfStore, _ := newExtPackAssetsService(t)
	installAssetsPack(t, s, "pack flow")
	rewriteInstalledWorkflow(t, s, "pack flow v2")
	s.ReloadExtensionPacks()
	got, err := wfStore.Get("wf-pack")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "pack flow v2" || metaString(got.Meta, extpackPackIDKey) != "assets-pack" {
		t.Fatalf("workflow after reload = %q %+v", got.Name, got.Meta)
	}
}

// A workflow or app the user already owns under the same id/name is never taken over.
func TestExtPackDoesNotTakeOverUsersOwnAssets(t *testing.T) {
	s, wfStore, appStore := newExtPackAssetsService(t)
	if err := wfStore.Save(workflow.Definition{ID: "wf-pack", Name: "mine"}); err != nil {
		t.Fatal(err)
	}
	if err := appStore.Upsert(context.Background(), apps.InnerApp{ID: "my-app", Name: "pack-app", Kind: "agent", SystemPrompt: "mine", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	installAssetsPack(t, s, "pack flow")
	if got, _ := wfStore.Get("wf-pack"); got.Name != "mine" || metaString(got.Meta, extpackSourceKey) != "" {
		t.Fatalf("user's workflow was replaced: %q %+v", got.Name, got.Meta)
	}
	got, err := appStore.GetByName(context.Background(), "pack-app")
	if err != nil || got.ID != "my-app" || got.SystemPrompt != "mine" || got.Metadata[extpackSourceKey] != "" {
		t.Fatalf("user's app was replaced: %+v err=%v", got, err)
	}
	s.UninstallExtensionPack("assets-pack")
	if _, err := wfStore.Get("wf-pack"); err != nil {
		t.Fatalf("uninstall removed the user's workflow: %v", err)
	}
	if _, err := appStore.GetByName(context.Background(), "pack-app"); err != nil {
		t.Fatalf("uninstall removed the user's app: %v", err)
	}
}

// Reloading keeps the user's on/off choice for a mirrored app.
func TestExtPackReloadKeepsAppEnabledChoice(t *testing.T) {
	s, _, appStore := newExtPackAssetsService(t)
	installAssetsPack(t, s, "pack flow")
	ctx := context.Background()
	app, err := appStore.GetByName(ctx, "pack-app")
	if err != nil {
		t.Fatal(err)
	}
	app.Enabled = false
	if err := appStore.Upsert(ctx, app); err != nil {
		t.Fatal(err)
	}
	s.ReloadExtensionPacks()
	if got, _ := appStore.GetByName(ctx, "pack-app"); got.Enabled {
		t.Fatal("reload re-enabled an app the user had switched off")
	}
}

// Disabling a pack keeps its copies; uninstalling removes the untouched ones.
func TestExtPackDisableKeepsAndUninstallRemovesUntouchedAssets(t *testing.T) {
	s, wfStore, appStore := newExtPackAssetsService(t)
	installAssetsPack(t, s, "pack flow")
	if r := s.SetExtensionPackEnabled("assets-pack", false); r["success"] != true {
		t.Fatalf("disable: %+v", r)
	}
	if _, err := wfStore.Get("wf-pack"); err != nil {
		t.Fatalf("disable removed the workflow: %v", err)
	}
	if r := s.UninstallExtensionPack("assets-pack"); r["success"] != true {
		t.Fatalf("uninstall: %+v", r)
	}
	if _, err := wfStore.Get("wf-pack"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("workflow after uninstall: err=%v", err)
	}
	if _, err := appStore.GetByName(context.Background(), "pack-app"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("app after uninstall: err=%v", err)
	}
}

// Uninstalling hands an edited copy over to the user instead of deleting it.
func TestExtPackUninstallKeepsEditedAssetsAsUsers(t *testing.T) {
	s, wfStore, appStore := newExtPackAssetsService(t)
	installAssetsPack(t, s, "pack flow")
	ctx := context.Background()
	def, _ := wfStore.Get("wf-pack")
	def.Name = "edited by user"
	if err := wfStore.Save(def); err != nil {
		t.Fatal(err)
	}
	app, _ := appStore.GetByName(ctx, "pack-app")
	app.SystemPrompt = "edited by user"
	if err := appStore.Upsert(ctx, app); err != nil {
		t.Fatal(err)
	}
	if r := s.UninstallExtensionPack("assets-pack"); r["success"] != true {
		t.Fatalf("uninstall: %+v", r)
	}
	gotWf, err := wfStore.Get("wf-pack")
	if err != nil || gotWf.Name != "edited by user" || metaString(gotWf.Meta, extpackSourceKey) != "" {
		t.Fatalf("edited workflow after uninstall: %+v err=%v", gotWf, err)
	}
	gotApp, err := appStore.GetByName(ctx, "pack-app")
	if err != nil || gotApp.SystemPrompt != "edited by user" || gotApp.Metadata[extpackSourceKey] != "" {
		t.Fatalf("edited app after uninstall: %+v err=%v", gotApp, err)
	}
}
