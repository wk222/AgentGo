package extpack

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServiceManagerAdoptsHealthyExternalService(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	mgr := NewServiceManager(t.TempDir())
	defer mgr.StopAll()

	mgr.Sync([]ResolvedService{{
		PackID: "local-gw",
		Decl: ServiceDecl{
			ID:        "gw",
			Name:      "Mock Gateway",
			Command:   "nonexistent-binary-must-not-be-spawned",
			HealthURL: srv.URL + "/health",
		},
	}})

	statuses := mgr.Statuses()
	if len(statuses) != 1 {
		t.Fatalf("expected 1 status, got %d", len(statuses))
	}
	if statuses[0].State != "external" || statuses[0].Managed {
		t.Fatalf("expected external unmanaged service, got %+v", statuses[0])
	}
}

func TestResolvePresetAPIKeySourcesAndLoopbackGuard(t *testing.T) {
	ctx := context.Background()

	// 1. Env var
	t.Setenv("TEST_EXTPACK_KEY", "sk-from-env-123")
	k, err := ResolvePresetAPIKey(ctx, ResolvedLLMPreset{
		Decl: LLMPresetDecl{APIKeyEnv: "TEST_EXTPACK_KEY"},
	})
	if err != nil || k != "sk-from-env-123" {
		t.Fatalf("env key = (%q, %v), want sk-from-env-123", k, err)
	}

	// 2. Local file
	keyFile := filepath.Join(t.TempDir(), "key.txt")
	if err := os.WriteFile(keyFile, []byte("sk-from-file-456\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	k, err = ResolvePresetAPIKey(ctx, ResolvedLLMPreset{
		Decl: LLMPresetDecl{APIKeyFile: keyFile},
	})
	if err != nil || k != "sk-from-file-456" {
		t.Fatalf("file key = (%q, %v), want sk-from-file-456", k, err)
	}

	// 3. Loopback JSON endpoint with accounts array
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"accounts": []map[string]any{{"name": "main", "api_key": "sk-loopback-789"}},
		})
	}))
	defer srv.Close()

	k, err = ResolvePresetAPIKey(ctx, ResolvedLLMPreset{
		Decl: LLMPresetDecl{APIKeyURL: srv.URL},
	})
	if err != nil || k != "sk-loopback-789" {
		t.Fatalf("loopback key = (%q, %v), want sk-loopback-789", k, err)
	}

	// 4. Reject non-loopback URL
	if _, err := ResolvePresetAPIKey(ctx, ResolvedLLMPreset{
		Decl: LLMPresetDecl{APIKeyURL: "https://example.com/api/keys"},
	}); err == nil || !strings.Contains(err.Error(), "回环") {
		t.Fatalf("expected loopback rejection error, got %v", err)
	}
}

func TestStoreLoadsPrivateVisibilityServicesAndLLMPresets(t *testing.T) {
	dataDir := t.TempDir()
	packDir := filepath.Join(dataDir, ExtensionsDirName, "my-local-pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{
		"schema_version": 1,
		"id": "my-local-pack",
		"name": "Local Pack",
		"visibility": "private",
		"services": [{
			"id": "svc1",
			"command": "${EXT_DIR}/bin/server",
			"cwd": "${EXT_DIR}",
			"health_url": "http://127.0.0.1:19999/health"
		}],
		"llm_presets": [{
			"id": "preset1",
			"name": "Local Model",
			"api_base": "http://127.0.0.1:19999/v1",
			"default_model": "test-model",
			"api_key_file": "${EXT_DIR}/key.txt",
			"service_id": "svc1"
		}]
	}`
	if err := os.WriteFile(filepath.Join(packDir, ManifestFileName), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	st := NewStore(dataDir)
	packs, err := st.List()
	if err != nil || len(packs) != 1 {
		t.Fatalf("List() = (%+v, %v)", packs, err)
	}
	if packs[0].Visibility != "private" {
		t.Fatalf("visibility = %q, want private", packs[0].Visibility)
	}
	if packs[0].Counts.Services != 1 || packs[0].Counts.LLMPresets != 1 {
		t.Fatalf("counts = %+v, want 1 service and 1 llm_preset", packs[0].Counts)
	}

	bundle := st.ActiveContributions()
	if len(bundle.Services) != 1 || !strings.Contains(bundle.Services[0].Decl.Command, "my-local-pack") {
		t.Fatalf("services = %+v", bundle.Services)
	}
	if len(bundle.LLMPresets) != 1 || !strings.Contains(bundle.LLMPresets[0].Decl.APIKeyFile, "my-local-pack") {
		t.Fatalf("llm_presets = %+v", bundle.LLMPresets)
	}
}
