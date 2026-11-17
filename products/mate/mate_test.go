package mate

import (
	"path/filepath"
	"strings"
	"testing"

	"agentgo/internal/agent"
)

func TestShippedProductJSONLoads(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.CodeName != "mate" || c.ProductName == "" {
		t.Fatalf("unexpected identity: %+v", c)
	}
}

// The mode menu is a thin skin over the engine's presets: every entry has to
// name a profile and canvas the engine really has, or choosing it would do nothing.
func TestModesNameRealEnginePresets(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range c.Modes {
		if m.Profile != string(agent.ModeAssistant) {
			t.Errorf("mode %s: profile %q, want the general assistant profile", m.ID, m.Profile)
		}
		if _, ok := agent.CanvasPolicies[agent.ExecutionCanvas(m.Canvas)]; !ok {
			t.Errorf("mode %s: canvas %q is not an engine canvas", m.ID, m.Canvas)
		}
	}
}

// What the menu promises has to be what the engine does. A mode is read-only
// exactly when the engine does not offer the tools that write files; a menu
// entry that said "quick, for small edits" on top of the read-only canvas once
// slipped through because only the canvas's name was checked.
func TestReadOnlyFlagMatchesWhatTheEngineOffers(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	readOnly := 0
	for _, m := range c.Modes {
		allow := agent.ParseSessionMode(m.Profile, m.Canvas).StaticToolAllowlist()
		canWrite := allow["create_workspace_file"] && allow["replace_workspace_text"] && allow["execute_bash"]
		if m.ReadOnly == canWrite {
			t.Errorf("mode %s: readOnly=%v, but the engine offers the file-writing tools=%v on canvas %q", m.ID, m.ReadOnly, canWrite, m.Canvas)
		}
		if m.ReadOnly {
			readOnly++
			if !strings.Contains(m.Hint, "只读") {
				t.Errorf("mode %s is read-only, so its hint must say 只读: %q", m.ID, m.Hint)
			}
		} else if strings.Contains(m.Hint, "只读") {
			t.Errorf("mode %s can change files, but its hint says 只读: %q", m.ID, m.Hint)
		}
	}
	if readOnly == 0 {
		t.Error("no read-only mode: there is no way to ask for a plan without letting the agent act")
	}
}

func TestValidateRejectsConfigsTheAppCannotRunWith(t *testing.T) {
	cases := map[string]func(c *Config){
		"bad code name":         func(c *Config) { c.CodeName = "Mate!" },
		"stock data folder":     func(c *Config) { c.DataFolderName = "AgentGo" },
		"data folder is a path": func(c *Config) { c.DataFolderName = `a\b` },
		"no window size":        func(c *Config) { c.Window.Width = 0 },
		"unknown palette":       func(c *Config) { c.Brand.Palette = "neon" },
		"missing palette":       func(c *Config) { c.Brand.Palette = "" },
		"no modes":              func(c *Config) { c.Modes = nil },
		"duplicate mode":        func(c *Config) { c.Modes = append(c.Modes, c.Modes[0]) },
		"unknown control mode":  func(c *Config) { c.Permissions[0].ID = "yolo" },
		"default mode missing":  func(c *Config) { c.Defaults.Mode = "nope" },
		"read-only default mode": func(c *Config) {
			for i := range c.Modes {
				if c.Modes[i].ID == c.Defaults.Mode {
					c.Modes[i].ReadOnly = true
				}
			}
		},
		"default scene missing":  func(c *Config) { c.Defaults.Scene = "nope" },
		"scene without cases":    func(c *Config) { c.Scenes[0].Cases = nil },
		"case without prompt":    func(c *Config) { c.Scenes[0].Cases[0].Prompt = "" },
		"case with odd needs":    func(c *Config) { c.Scenes[0].Cases[0].Needs = "printer" },
		"duplicate case in room": func(c *Config) { c.Scenes[0].Cases[1].ID = c.Scenes[0].Cases[0].ID },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c, err := Load() // fresh copy: Load re-parses the embedded JSON
			if err != nil {
				t.Fatal(err)
			}
			mutate(&c)
			if err := c.Validate(); err == nil {
				t.Fatal("Validate accepted a broken configuration")
			}
		})
	}
}

func TestDataDirIsItsOwnFolderAndEnvCanMoveIt(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(c.DataDirEnv(), "")
	def := c.DataDir()
	if filepath.Base(def) != c.DataFolderName {
		t.Fatalf("default data dir %q should end in the product's own folder %q", def, c.DataFolderName)
	}
	if strings.EqualFold(filepath.Base(def), "agentgo") {
		t.Fatalf("data dir %q must not be the stock AgentGo folder", def)
	}

	moved := t.TempDir()
	t.Setenv(c.DataDirEnv(), moved)
	if got := c.DataDir(); got != moved {
		t.Fatalf("DataDir() = %q with %s set, want %q", got, c.DataDirEnv(), moved)
	}
	if c.DataDirEnv() != "MATE_DATA_DIR" {
		t.Fatalf("env name %q", c.DataDirEnv())
	}
}
