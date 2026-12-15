// Package mate is the Mate product: the AgentGo engine behind a task-style
// desktop UI for office work.
//
// Everything that differs from the stock AgentGo app lives under products/mate:
// product.json (name, data folder, modes, permissions, scenes and cases), the web
// UI in frontend/, and the entry points in cmd/. The engine itself is shared, so
// fixes to it reach both products.
package mate

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/adrg/xdg"
)

//go:embed product.json
var productJSON []byte

// frontend/dist is a build product (npm run build in products/mate/frontend);
// dist/.gitkeep only keeps the directory present so this pattern compiles.
//
//go:embed frontend/dist/*
var distFS embed.FS

// Config is product.json. The UI reads the same file, so every field the UI
// depends on is checked by Validate rather than trusted.
type Config struct {
	CodeName       string          `json:"codeName"`
	ProductName    string          `json:"productName"`
	Tagline        string          `json:"tagline"`
	DataFolderName string          `json:"dataFolderName"`
	Window         Window          `json:"window"`
	Brand          Brand           `json:"brand"`
	Home           Home            `json:"home"`
	Modes          []Mode          `json:"modes"`
	Permissions    []Permission    `json:"permissions"`
	Defaults       Defaults        `json:"defaults"`
	Features       map[string]bool `json:"features"`
	Skills         Catalog         `json:"skills"`
	Experts        Catalog         `json:"experts"`
	Scenes         []Scene         `json:"scenes"`
}

// Catalog says how the engine's skills (or experts) are listed in this product:
// which ones it does not offer, and, for skills, what the rest are called. The
// engine's skill names are ids and its descriptions are written for the model,
// not for the person choosing; the UI shows the label and keeps the id for the
// sentence it hands to the model. A skill without a label keeps the engine's own
// name and description (a skill the user wrote), and an expert already has both.
type Catalog struct {
	// Hide lists the ids this product leaves out: the platform's own helpers, tools an office user never asks for.
	Hide   []string `json:"hide"`
	Labels []Label  `json:"labels,omitempty"`
}

// Label is a skill's name and one line a person can read.
type Label struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Summary string `json:"summary"`
}

type Window struct {
	Title     string `json:"title"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	MinWidth  int    `json:"minWidth"`
	MinHeight int    `json:"minHeight"`
}

// Brand is how the product looks. Palette picks one of the colour sets in the
// UI's tokens.css ("harbor", "sage" or "neutral"); Accent is only the colour a
// custom theme would start from.
type Brand struct {
	Accent  string `json:"accent"`
	Mark    string `json:"mark"`
	Palette string `json:"palette"`
}

type Home struct {
	Greeting    string `json:"greeting"`
	Placeholder string `json:"placeholder"`
	Disclaimer  string `json:"disclaimer"`
}

// Mode is one entry of the composer's mode menu. It maps onto an engine session
// profile and execution canvas (see internal/agent).
//
// ReadOnly marks a mode in which the engine does not offer any tool that changes
// a file or runs a command (the "focused" canvas). The UI uses it to say so and to
// offer "go ahead" once the plan is good; mate_test.go checks the flag against the
// engine's own tool list, so it cannot drift from what the engine really does.
type Mode struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Hint     string `json:"hint"`
	Profile  string `json:"profile"`
	Canvas   string `json:"canvas"`
	ReadOnly bool   `json:"readOnly,omitempty"`
}

// Permission is one entry of the composer's permission menu; ID is an engine
// control mode (strict, balanced or open).
type Permission struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Hint  string `json:"hint"`
}

type Defaults struct {
	Mode       string `json:"mode"`
	Permission string `json:"permission"`
	Scene      string `json:"scene"`
}

type Scene struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Cases    []Case `json:"cases"`
}

// Case is a starter task shown on the home page. Needs says what the user has
// to bring along: "file", "folder" or nothing.
type Case struct {
	ID     string `json:"id"`
	Icon   string `json:"icon"`
	Title  string `json:"title"`
	Desc   string `json:"desc"`
	Needs  string `json:"needs"`
	Prompt string `json:"prompt"`
}

var (
	codeNameRE   = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	controlModes = map[string]bool{"strict": true, "balanced": true, "open": true}
	palettes     = map[string]bool{"paper": true, "harbor": true, "sage": true, "neutral": true}
)

// Load parses and validates the embedded product.json.
func Load() (Config, error) {
	var c Config
	dec := json.NewDecoder(bytes.NewReader(productJSON))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("product.json: %w", err)
	}
	if err := c.Validate(); err != nil {
		return Config{}, fmt.Errorf("product.json: %w", err)
	}
	return c, nil
}

// Validate reports the first thing in the configuration the app could not run with.
func (c Config) Validate() error {
	if !codeNameRE.MatchString(c.CodeName) {
		return fmt.Errorf("codeName %q must be lower-case letters, digits and dashes", c.CodeName)
	}
	if strings.TrimSpace(c.ProductName) == "" || strings.TrimSpace(c.Window.Title) == "" {
		return fmt.Errorf("productName and window.title are required")
	}
	// The stock AgentGo directory is named agentgo; sharing it would mix both
	// products' sessions and settings.
	name := c.DataFolderName
	if name == "" || strings.EqualFold(name, "agentgo") || strings.ContainsAny(name, `/\:`) || name == "." || name == ".." {
		return fmt.Errorf("dataFolderName %q must be a plain folder name other than agentgo", name)
	}
	if c.Window.Width <= 0 || c.Window.Height <= 0 {
		return fmt.Errorf("window size must be positive")
	}
	if !palettes[c.Brand.Palette] {
		return fmt.Errorf("brand.palette %q must be harbor, sage or neutral", c.Brand.Palette)
	}
	if len(c.Modes) == 0 || len(c.Permissions) == 0 || len(c.Scenes) == 0 {
		return fmt.Errorf("modes, permissions and scenes must not be empty")
	}
	modes := map[string]bool{}
	for _, m := range c.Modes {
		if m.ID == "" || m.Label == "" || m.Profile == "" || m.Canvas == "" || modes[m.ID] {
			return fmt.Errorf("mode %q is incomplete or duplicated", m.ID)
		}
		modes[m.ID] = true
	}
	perms := map[string]bool{}
	for _, p := range c.Permissions {
		if !controlModes[p.ID] || p.Label == "" || perms[p.ID] {
			return fmt.Errorf("permission %q must be strict, balanced or open, labelled, and listed once", p.ID)
		}
		perms[p.ID] = true
	}
	scenes := map[string]bool{}
	for _, s := range c.Scenes {
		if s.ID == "" || s.Label == "" || len(s.Cases) == 0 || scenes[s.ID] {
			return fmt.Errorf("scene %q needs an id, a label, at least one case, and a unique id", s.ID)
		}
		scenes[s.ID] = true
		cases := map[string]bool{}
		for _, k := range s.Cases {
			if k.ID == "" || k.Title == "" || k.Prompt == "" || k.Icon == "" || cases[k.ID] {
				return fmt.Errorf("case %q in scene %q needs id, icon, title and prompt, and a unique id", k.ID, s.ID)
			}
			if k.Needs != "" && k.Needs != "file" && k.Needs != "folder" {
				return fmt.Errorf("case %q: needs must be empty, file or folder", k.ID)
			}
			cases[k.ID] = true
		}
	}
	if err := c.Skills.validate("skills", true); err != nil {
		return err
	}
	if err := c.Experts.validate("experts", false); err != nil {
		return err
	}
	if !modes[c.Defaults.Mode] || !perms[c.Defaults.Permission] || !scenes[c.Defaults.Scene] {
		return fmt.Errorf("defaults must name an existing mode, permission and scene")
	}
	// A new task starts in the default mode; if that one cannot change files, every
	// case on the home screen that ends in a Word or Excel file would quietly fail.
	for _, m := range c.Modes {
		if m.ID == c.Defaults.Mode && m.ReadOnly {
			return fmt.Errorf("default mode %q is read-only; new tasks would not be able to change any file", m.ID)
		}
	}
	return nil
}

// validate checks one catalog: every id is named, once, and a label is complete
// and belongs to a skill that is shown. Experts (labelled=false) have no labels.
func (k Catalog) validate(what string, labelled bool) error {
	hidden := map[string]bool{}
	for _, id := range k.Hide {
		if strings.TrimSpace(id) == "" || hidden[id] {
			return fmt.Errorf("%s.hide: %q is empty or listed twice", what, id)
		}
		hidden[id] = true
	}
	if !labelled && len(k.Labels) > 0 {
		return fmt.Errorf("%s have a name and a summary of their own; labels are for skills", what)
	}
	named := map[string]bool{}
	for _, l := range k.Labels {
		if l.ID == "" || strings.TrimSpace(l.Name) == "" || strings.TrimSpace(l.Summary) == "" || named[l.ID] {
			return fmt.Errorf("%s.labels: %q needs an id, a name and a summary, and a unique id", what, l.ID)
		}
		if hidden[l.ID] {
			return fmt.Errorf("%s.labels: %q is hidden, so labelling it does nothing", what, l.ID)
		}
		named[l.ID] = true
	}
	return nil
}

// DataDirEnv names the environment variable that moves the data directory
// (MATE_DATA_DIR for code name "mate"); tests and side-by-side installs use it.
func (c Config) DataDirEnv() string {
	return strings.ToUpper(strings.ReplaceAll(c.CodeName, "-", "_")) + "_DATA_DIR"
}

// DataDir is where this product keeps its database, settings and logs: its own
// folder next to the other per-user data, never the stock AgentGo location.
func (c Config) DataDir() string {
	if dir := strings.TrimSpace(os.Getenv(c.DataDirEnv())); dir != "" {
		return dir
	}
	return filepath.Join(xdg.DataHome, c.DataFolderName)
}

// Assets is the built UI (the contents of frontend/dist).
func Assets() fs.FS {
	sub, err := fs.Sub(distFS, "frontend/dist")
	if err != nil {
		panic(err) // the path is a constant that the embed directive guarantees
	}
	return sub
}
