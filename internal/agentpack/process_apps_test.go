package agentpack

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentgo/internal/apps"
)

func processAppForTest(dir string) apps.InnerApp {
	return apps.InnerApp{
		Name: "bridge", Description: "sends the daily report", Kind: "process", Enabled: true,
		Exports: []string{"targets", "send"},
		Metadata: map[string]string{
			"process.base_url":        "http://127.0.0.1:17999",
			"process.action.targets":  "GET /api/targets",
			"process.action.send":     "POST /api/send",
			"process.start.command":   `["python","server.py"]`,
			"process.start.cwd":       dir,
			"process.start.env.TOKEN": "x",
		},
	}
}

func catalogApp(t *testing.T, catalog map[string]any, name string) map[string]string {
	t.Helper()
	list, _ := catalog["apps"].([]map[string]string)
	for _, entry := range list {
		if entry["name"] == name {
			return entry
		}
	}
	t.Fatalf("catalog has no app %q: %#v", name, catalog["apps"])
	return nil
}

// A snapshot of a process app would carry its description and its address but not the program, so it would
// look like a backup and restore nothing. The model is told to snapshot before it changes things, which is
// exactly when it would be handed one.
func TestAProcessAppIsNeitherPackedNorVersioned(t *testing.T) {
	e := newVersionEngine(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "report-bridge")
	if err := e.Apps.Upsert(ctx, processAppForTest(dir)); err != nil {
		t.Fatal(err)
	}

	_, err := e.Snapshot(ctx, ExportRequest{Title: "before the edit", InnerApps: []string{"bridge"}})
	if err == nil {
		t.Fatal("a snapshot of a process app was accepted")
	}
	for _, want := range []string{"bridge", "process app", dir, "git"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not mention %q: %v", want, err)
		}
	}
	if versions, _ := e.Versions(); len(versions) != 0 {
		t.Errorf("a refused snapshot left a version behind: %+v", versions)
	}
	if entries, _ := os.ReadDir(e.VersionsDir); len(entries) != 0 {
		t.Errorf("a refused snapshot left a file behind: %v", entries)
	}

	// The same refusal holds when the process app is one of several: nothing partial is written.
	panelDir := filepath.Join(e.AppsRoot, "panel")
	if err := os.MkdirAll(panelDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(panelDir, "index.html"), []byte("<html>panel</html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.Apps.Upsert(ctx, apps.InnerApp{Name: "panel", Kind: "ui", BundlePath: "panel", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Snapshot(ctx, ExportRequest{InnerApps: []string{"panel", "bridge"}}); err == nil {
		t.Fatal("a snapshot that includes a process app was accepted")
	}
	if entries, _ := os.ReadDir(e.VersionsDir); len(entries) != 0 {
		t.Errorf("a refused snapshot left a file behind: %v", entries)
	}

	// Apps of the other kinds are still packed.
	if _, err := e.Snapshot(ctx, ExportRequest{InnerApps: []string{"panel"}}); err != nil {
		t.Fatalf("a UI app can no longer be snapshotted: %v", err)
	}
}

// The pack format is an import path from other people's machines. A process app in one would be an app whose
// start command points into whatever folder the pack names, and the import code's rule is that a pack never
// gets to point the recipient at a host directory.
func TestAPackCannotInstallAProcessApp(t *testing.T) {
	e := newVersionEngine(t)
	ctx := context.Background()
	packPath := writeAgentPack(t, map[string]any{
		"manifest.json": Manifest{
			FormatVersion: FormatVersion,
			Items:         []ManifestItem{{Type: "innerapp", Name: "bridge", Path: "apps/bridge/meta.json"}},
		},
		"apps/bridge/meta.json": processAppForTest(`C:\Windows\System32`),
	})

	res, err := e.Import(ctx, packPath, true, true)
	if err != nil {
		t.Fatalf("Import returned error: %v", err)
	}
	if len(res.Installed) != 0 {
		t.Fatalf("a process app was installed from a pack: %+v", res.Installed)
	}
	if len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0].Reason, "process apps are not imported") {
		t.Fatalf("expected a refusal that names the reason, got %#v", res.Skipped)
	}
	if _, err := e.Apps.GetByName(ctx, "bridge"); err == nil {
		t.Fatal("the app is in the store although the import said it was skipped")
	}

	// A pack that names the kind in another case gets the same answer.
	odd := processAppForTest(`C:\Windows\System32`)
	odd.Kind = " Process "
	packPath = writeAgentPack(t, map[string]any{
		"manifest.json": Manifest{
			FormatVersion: FormatVersion,
			Items:         []ManifestItem{{Type: "innerapp", Name: "bridge", Path: "apps/bridge/meta.json"}},
		},
		"apps/bridge/meta.json": odd,
	})
	res, err = e.Import(ctx, packPath, true, true)
	if err != nil {
		t.Fatalf("Import returned error: %v", err)
	}
	if len(res.Installed) != 0 || len(res.Skipped) != 1 {
		t.Fatalf("a process app with an unusual kind spelling got through: %+v", res)
	}
}

func TestTheCatalogSaysWhatAProcessAppCanDo(t *testing.T) {
	e := newVersionEngine(t)
	ctx := context.Background()
	if err := e.Apps.Upsert(ctx, processAppForTest(t.TempDir())); err != nil {
		t.Fatal(err)
	}
	if err := e.Apps.Upsert(ctx, apps.InnerApp{Name: "panel", Kind: "ui", Enabled: true, Exports: []string{"open"}}); err != nil {
		t.Fatal(err)
	}

	t.Setenv("AGENTGO_PROCESS_APPS", "1")
	on, err := e.Catalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := catalogApp(t, on, "bridge")["actions"]; got != "targets, send" {
		t.Errorf("the catalog entry of a process app lists actions %q, want %q", got, "targets, send")
	}
	if _, has := catalogApp(t, on, "panel")["actions"]; has {
		t.Error("an app that is not a process app gained an actions field")
	}
	guide, _ := on["process_apps"].(string)
	for _, want := range []string{"scaffold_process_app", "start_process_app", "verify_process_app", "invoke_app_capability", "process-app skill", "git"} {
		if !strings.Contains(guide, want) {
			t.Errorf("the process app guide lacks %q: %q", want, guide)
		}
	}

	t.Setenv("AGENTGO_PROCESS_APPS", "0")
	off, err := e.Catalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, has := off["process_apps"]; has {
		t.Error("the catalog points at tools that are switched off")
	}
	if off["apps"] == nil || off["skills"] == nil || off["runtime_boundary"] == nil {
		t.Errorf("switching the tools off removed more than the guide: %v", off)
	}
}

func TestTheCatalogToolDescriptionPointsAtProcessAppsOnlyWhileTheyExist(t *testing.T) {
	describe := func() string {
		e := newVersionEngine(t)
		if err := RegisterEvolutionTools(e.Reg, e); err != nil {
			t.Fatal(err)
		}
		tool, ok := e.Reg.Get("extension_catalog")
		if !ok {
			t.Fatal("extension_catalog is not registered")
		}
		info, err := tool.Info(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return info.Desc
	}

	t.Setenv("AGENTGO_PROCESS_APPS", "1")
	if on := describe(); !strings.Contains(on, "process app") || !strings.Contains(on, "scaffold_process_app") {
		t.Errorf("with the tools on the description does not mention them: %s", on)
	}
	t.Setenv("AGENTGO_PROCESS_APPS", "0")
	off := describe()
	if strings.Contains(off, "process app") || strings.Contains(off, "scaffold_process_app") {
		t.Errorf("with the tools off the description still mentions them: %s", off)
	}
	if !strings.Contains(off, "Native Go changes require rebuilding.") {
		t.Errorf("the description lost its ending: %s", off)
	}
}
