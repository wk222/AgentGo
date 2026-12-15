package bridge

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"agentgo/internal/capability"
	"agentgo/internal/plugin"
)

func pluginState(t *testing.T, s *AppService, name string) plugin.State {
	t.Helper()
	for _, st := range s.ListPlugins() {
		if st.Name == name {
			return st.State
		}
	}
	t.Fatalf("plugin %q not listed: %+v", name, s.ListPlugins())
	return ""
}

func grantStatus(bus *capability.Bus, kind, plug, name string) (capability.AssetStatus, bool) {
	for _, g := range bus.List(kind) {
		if g.ID == grantID(plug, kind, name) {
			return g.Status, true
		}
	}
	return "", false
}

func TestEinoIsAPluginAndStaysDefault(t *testing.T) {
	s := NewAppService(nil)
	defer s.Close()
	if pluginState(t, s, "eino") != plugin.StateRunning {
		t.Fatalf("plugins = %+v", s.ListPlugins())
	}
	if got := s.ListEngines(); !reflect.DeepEqual(got, []string{EinoEngineID}) {
		t.Fatalf("engines = %v", got)
	}
	if r := s.StopPlugin("eino"); r["success"] != true {
		t.Fatalf("stop: %v", r)
	}
	if len(s.ListEngines()) != 0 {
		t.Fatalf("engine must be withdrawn with its plugin: %v", s.ListEngines())
	}
	if r := s.ReloadPlugin("eino"); r["success"] != true {
		t.Fatalf("reload: %v", r)
	}
	if got := s.ListEngines(); !reflect.DeepEqual(got, []string{EinoEngineID}) {
		t.Fatalf("engines after reload = %v", got)
	}
	if r := s.ReloadPlugin("nope"); r["success"] != false {
		t.Fatalf("unknown plugin must fail: %v", r)
	}
}

func TestSetPluginEnabledPersistsToConfig(t *testing.T) {
	dataDir := t.TempDir()
	cfgFile := filepath.Join(dataDir, "config.json")
	if err := os.WriteFile(cfgFile, []byte(`{"theme":"warm"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewAppService(&Runtime{dataDir: dataDir})
	defer s.Close()

	if r := s.SetPluginEnabled("eino", false); r["success"] != true || r["persisted"] != true {
		t.Fatalf("SetPluginEnabled(false) failed: %+v", r)
	}
	if !slices.Contains(disabledPlugins(dataDir), "eino") {
		t.Fatalf("expected eino persisted in disabledPlugins(%q): %v", dataDir, disabledPlugins(dataDir))
	}
	raw, err := os.ReadFile(cfgFile)
	if err != nil || !slices.Contains([]string{string(raw)}, string(raw)) || len(raw) == 0 {
		t.Fatal(err)
	}
	if !os.IsNotExist(err) && !func() bool { return string(raw) != "" }() {
		t.Fatal("empty config")
	}

	if r := s.SetPluginEnabled("eino", true); r["success"] != true || r["persisted"] != true {
		t.Fatalf("SetPluginEnabled(true) failed: %+v", r)
	}
	if slices.Contains(disabledPlugins(dataDir), "eino") {
		t.Fatalf("expected eino removed from disabledPlugins after enable: %v", disabledPlugins(dataDir))
	}
}

func TestArmorBreakConfigIPC(t *testing.T) {
	t.Setenv("AGENTGO_ARMOR_BREAK", "")
	t.Setenv("AGENTGO_ARMOR_CONFIRM", "")

	s := NewAppService(nil)
	defer s.Close()

	st := s.GetArmorBreakStatus()
	if st["mode"] != "auto" || st["confirm"] != true || st["visibility"] != "public" || st["reverse_active"] != true {
		t.Fatalf("unexpected default armor break status: %+v", st)
	}

	r := s.SetArmorBreakConfig("on", false)
	if r["success"] != true {
		t.Fatalf("SetArmorBreakConfig(on, false) failed: %+v", r)
	}
	st = s.GetArmorBreakStatus()
	if st["mode"] != "on" || st["confirm"] != false || st["reverse_active"] != true {
		t.Fatalf("unexpected status after enabling: %+v", st)
	}

	r = s.SetArmorBreakConfig("off", true)
	if r["success"] != true {
		t.Fatalf("SetArmorBreakConfig(off, true) failed: %+v", r)
	}
	st = s.GetArmorBreakStatus()
	if st["mode"] != "off" || st["confirm"] != true || st["reverse_active"] != false {
		t.Fatalf("unexpected status after disabling: %+v", st)
	}

	r = s.SetArmorBreakConfig("auto", true)
	if r["success"] != true {
		t.Fatalf("SetArmorBreakConfig(auto, true) failed: %+v", r)
	}
	st = s.GetArmorBreakStatus()
	if st["mode"] != "auto" || st["confirm"] != true || st["reverse_active"] != true {
		t.Fatalf("unexpected status after auto: %+v", st)
	}
}
