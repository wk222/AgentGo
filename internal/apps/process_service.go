package apps

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"agentgo/internal/pathgrant"
)

// ProcessAppService is what the agent's tools stand on: the five things it does with a process app of its
// own making - scaffold one, register one that already exists, start it, verify it, stop it.
//
// It lives here rather than in the tools because each of those steps touches several parts of this package
// (the store, the supervisor, the scaffold, the verifier) and the interesting rules are in how they fit:
// a declaration is re-read from disk before it is started or verified, so an edit takes effect without a
// separate "reload" step the agent has to remember; a restart never silently adopts a program it did not
// start, because that would leave the old code running while the agent believes the new code is.
type ProcessAppService struct {
	Store      *Store
	Supervisor *Supervisor
	// Workspace returns the folder the agent works in, read on every call because the desktop app can switch
	// workspaces while it runs. New apps are created under .agentgo/apps there.
	Workspace func() string
	// DataDir is this runtime's data folder; apps registered from elsewhere keep their logs under it.
	DataDir string
	// OnRegistered is told about every app that is registered or refreshed.
	OnRegistered func(InnerApp)
	// HTTPClient is used by verification; nil means a client with a short timeout.
	HTTPClient *http.Client
	// SyncTimeout bounds the regeneration of a declaration before a start; 0 means 20 seconds.
	SyncTimeout time.Duration
}

// workspace is the current workspace folder, or "" when there is none.
func (s *ProcessAppService) workspace() string {
	if s.Workspace == nil {
		return ""
	}
	return strings.TrimSpace(s.Workspace())
}

// ProcessScaffoldInput is what the agent asks for.
type ProcessScaffoldInput struct {
	Name        string
	Description string
	Actions     []ScaffoldAction
	Dir         string
	Port        int
	Overwrite   bool
}

// ProcessScaffoldOutput is what scaffolding made and what to do next.
type ProcessScaffoldOutput struct {
	OK         bool     `json:"ok"`
	Name       string   `json:"name"`
	Dir        string   `json:"dir"`
	BaseURL    string   `json:"base_url"`
	Files      []string `json:"files"`
	Registered bool     `json:"registered"`
	NextSteps  []string `json:"next_steps"`
}

// Scaffold creates the app's folder and registers it.
func (s *ProcessAppService) Scaffold(ctx context.Context, in ProcessScaffoldInput) (ProcessScaffoldOutput, error) {
	name := strings.TrimSpace(in.Name)
	if s.Store == nil {
		return ProcessScaffoldOutput{}, fmt.Errorf("the app store is not available")
	}
	if name != "" {
		if err := s.nameIsFree(ctx, name, in.Overwrite); err != nil {
			return ProcessScaffoldOutput{}, err
		}
	}
	dir, err := s.resolveDir(in.Dir, name)
	if err != nil {
		return ProcessScaffoldOutput{}, err
	}
	res, err := ScaffoldProcessApp(ProcessScaffoldRequest{
		Name: name, Description: in.Description, Dir: dir, Port: in.Port, UsedPorts: s.usedPorts(ctx),
		Actions: in.Actions, Overwrite: in.Overwrite,
	})
	if err != nil {
		return ProcessScaffoldOutput{}, err
	}
	app, err := s.registerFile(ctx, res.Declaration)
	if err != nil {
		return ProcessScaffoldOutput{}, fmt.Errorf("the files were written to %s but the app could not be registered: %w", res.Dir, err)
	}
	var handlers, mutating []string
	for _, a := range in.Actions {
		handlers = append(handlers, "handle_"+a.Name)
		if a.Mutating {
			mutating = append(mutating, a.Name)
		}
	}
	steps := []string{
		fmt.Sprintf("Implement %s in %s. The protocol is already done in aap_kit.py, which you do not need to read: the top of server.py lists everything a handler can use (req, ctx.dry_run, ctx.id, ctx.data_dir, ctx.log, Rejected). Do not edit the port; the runtime sets it.", strings.Join(handlers, ", "), filepath.Join(res.Dir, "server.py")),
	}
	if len(mutating) > 0 {
		steps = append(steps, "Keep the ctx.dry_run branch in the handlers of "+strings.Join(mutating, ", ")+": a preview must return what would happen and change nothing.")
	}
	steps = append(steps,
		"start_process_app {name: \""+app.Name+"\"} - runs the program and waits until it answers; it returns the program's log if it does not.",
		"verify_process_app {name: \""+app.Name+"\"} - fix every failure it names, restart with start_process_app {restart: true}, and verify again until it is ok.",
		"Then call it: invoke_app_capability {app_name, capability: \"discover\"} first, then an action with payload_json. A mutating action needs a new id for every request.",
		"After adding, removing or renaming an action, just start_process_app with restart true: it regenerates agentgo-app.json from the handlers itself (`python server.py --sync-declaration` does the same by hand), so there is nothing else to run.")
	return ProcessScaffoldOutput{
		OK: true, Name: app.Name, Dir: res.Dir, BaseURL: res.BaseURL, Files: res.Files, Registered: true, NextSteps: steps,
	}, nil
}

// ProcessRegisterOutput is what registering an existing declaration did.
type ProcessRegisterOutput struct {
	OK        bool     `json:"ok"`
	Name      string   `json:"name"`
	Source    string   `json:"source"`
	BaseURL   string   `json:"base_url"`
	Actions   []string `json:"actions"`
	Startable bool     `json:"startable"`
	Note      string   `json:"note"`
}

// Register adds an app whose agentgo-app.json already exists - a program someone wrote earlier, in any
// folder - to the registry. It runs nothing: the declaration may name a program to start, but that only
// happens when start_process_app is called and approved.
func (s *ProcessAppService) Register(ctx context.Context, dirOrFile string) (ProcessRegisterOutput, error) {
	if s.Store == nil {
		return ProcessRegisterOutput{}, fmt.Errorf("the app store is not available")
	}
	path := strings.TrimSpace(dirOrFile)
	if path == "" {
		return ProcessRegisterOutput{}, fmt.Errorf("give the folder holding %s, or the file itself", AppManifestFileName)
	}
	if !filepath.IsAbs(path) {
		base := s.workspace()
		if base == "" {
			base = s.DataDir
		}
		path = filepath.Join(base, path)
	}
	if why := pathgrant.Default.Forbidden(path); why != "" {
		return ProcessRegisterOutput{}, fmt.Errorf("%s cannot be read here (%s)", path, why)
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		path = filepath.Join(path, AppManifestFileName)
	}
	decl, err := LoadAppDeclaration(path)
	if err != nil {
		return ProcessRegisterOutput{}, fmt.Errorf("cannot read the declaration: %w", err)
	}
	if err := decl.Validate(); err != nil {
		return ProcessRegisterOutput{}, fmt.Errorf("%s is not valid: %w", path, err)
	}
	if err := s.nameIsFree(ctx, decl.Name, true); err != nil {
		return ProcessRegisterOutput{}, err
	}
	app, err := s.registerFile(ctx, path)
	if err != nil {
		return ProcessRegisterOutput{}, err
	}
	out := ProcessRegisterOutput{OK: true, Name: app.Name, Source: path, BaseURL: app.Metadata[processBaseURLKey], Actions: app.Exports}
	_, out.Startable = ProcessStartOf(app)
	if out.Startable {
		out.Note = "registered. Nothing was started; start_process_app runs the declared program after approval, then verify_process_app checks it."
	} else {
		out.Note = "registered. It declares no start command, so it is only usable while something else keeps the program running; verify_process_app can check it once it is."
	}
	return out, nil
}

// ProcessStartOutput is what a start did.
type ProcessStartOutput struct {
	OK      bool     `json:"ok"`
	Name    string   `json:"name"`
	State   string   `json:"state"` // started | already_running | adopted
	URL     string   `json:"url"`
	PID     int      `json:"pid,omitempty"`
	LogFile string   `json:"log_file,omitempty"`
	LogTail string   `json:"log_tail,omitempty"`
	Actions []string `json:"actions"`
	// Note says what was done on the way that the agent did not ask for: today, that the app was moved to another
	// port because somebody else's program held its own.
	Note string `json:"note,omitempty"`
	Next string `json:"next"`
}

// Start runs the program of an app and waits until it answers. restart stops the copy this runtime holds
// first. A program that answers but was not started by this runtime is never adopted on a restart: its
// code is not the code on disk, and carrying on as if it were is how an agent ends up debugging a program
// that is not the one it edited.
func (s *ProcessAppService) Start(ctx context.Context, name string, restart bool) (ProcessStartOutput, error) {
	app, err := s.refreshed(ctx, name)
	if err != nil {
		return ProcessStartOutput{}, err
	}
	start, ok := ProcessStartOf(app)
	if !ok {
		return ProcessStartOutput{}, fmt.Errorf("%q declares no start command, so this runtime cannot start it; add \"start\": {\"command\": [\"python\", \"server.py\"]} to its %s, or start the program yourself", app.Name, AppManifestFileName)
	}
	if restart {
		s.Supervisor.Stop(app.Name)
	}
	// About to start a program: make the declaration say what its code says. A program that is already
	// running keeps the declaration it was started with, so it is only done when a start is coming.
	note := ""
	if restart || !s.Supervisor.Status(app.Name).Running {
		synced, err := s.syncDeclaration(ctx, app, start)
		if err != nil {
			return ProcessStartOutput{}, err
		}
		if synced != "" {
			note = synced
			if app, err = s.refreshed(ctx, name); err != nil {
				return ProcessStartOutput{}, err
			}
			if start, ok = ProcessStartOf(app); !ok {
				return ProcessStartOutput{}, fmt.Errorf("%q no longer declares a start command after its declaration was regenerated from server.py", app.Name)
			}
		}
	}
	cfg, base, err := processConfigOf(app)
	if err != nil {
		return ProcessStartOutput{}, err
	}
	req := StartRequest{Name: app.Name, BaseURL: base, Health: cfg.Health, Start: start, LogPath: s.logPath(app, start)}
	out, err := s.Supervisor.Start(ctx, req)
	if err != nil {
		return ProcessStartOutput{}, err
	}
	if out.State == "occupied" {
		// Somebody else's program holds the port. Adopting it would send every call to the wrong program,
		// and waiting would not free the port: move this app to one that is free, once.
		moved, what, err := s.moveOffTakenPort(ctx, app, base, out.Occupant)
		if err != nil {
			return ProcessStartOutput{}, err
		}
		base, req.BaseURL = moved, moved
		note = strings.TrimSpace(note + " " + what)
		if out, err = s.Supervisor.Start(ctx, req); err != nil {
			return ProcessStartOutput{}, fmt.Errorf("%s then: %w", note, err)
		}
		if out.State == "occupied" {
			return ProcessStartOutput{}, fmt.Errorf("%s But %s holds the new port too; try again", note, out.Occupant)
		}
	}
	if out.State == "adopted" {
		if restart {
			return ProcessStartOutput{}, fmt.Errorf("something is already answering at %s that this runtime did not start, so it cannot be replaced from here and the code you edited is not what is running. Stop that program (or change the port in %s) and start again", base, AppManifestFileName)
		}
		return ProcessStartOutput{
			OK: true, Name: app.Name, State: "adopted", URL: base, Actions: app.Exports, Note: note,
			Next: "something that this runtime did not start already answers at " + base + "; it is being used as is. If you changed the program's code, that is not what is running: stop it and start again.",
		}, nil
	}
	next := "verify_process_app {name: \"" + app.Name + "\"}"
	if out.State == "already_running" {
		next = "it was already running (pass restart: true to pick up code you changed); " + next
	}
	return ProcessStartOutput{
		OK: true, Name: app.Name, State: out.State, URL: out.URL, PID: out.PID, LogFile: out.LogPath,
		LogTail: out.LogTail, Actions: app.Exports, Note: note, Next: next,
	}, nil
}

// ProcessVerifyOutput is a verification report plus, when it failed, the end of the program's log.
type ProcessVerifyOutput struct {
	VerifyReport
	LogTail string `json:"log_tail,omitempty"`
}

// Verify checks a running app against its declaration and the protocol.
func (s *ProcessAppService) Verify(ctx context.Context, name string) (ProcessVerifyOutput, error) {
	app, err := s.refreshed(ctx, name)
	if err != nil {
		return ProcessVerifyOutput{}, err
	}
	opts := VerifyOptions{Client: s.HTTPClient}
	logFile := ""
	if start, ok := ProcessStartOf(app); ok {
		opts.DataDir = filepath.Join(start.Dir, "data")
		logFile = s.logPath(app, start)
	}
	out := ProcessVerifyOutput{VerifyReport: VerifyProcessApp(ctx, app, opts)}
	if !out.OK && logFile != "" {
		out.LogTail = tailOf(logFile)
	}
	return out, nil
}

// ProcessStopOutput says whether there was something to stop.
type ProcessStopOutput struct {
	OK      bool   `json:"ok"`
	Name    string `json:"name"`
	Stopped bool   `json:"stopped"`
	Note    string `json:"note"`
}

// Stop ends the program of an app and everything it started.
func (s *ProcessAppService) Stop(name string) ProcessStopOutput {
	name = strings.TrimSpace(name)
	if s.Supervisor.Stop(name) {
		return ProcessStopOutput{OK: true, Name: name, Stopped: true, Note: "stopped"}
	}
	return ProcessStopOutput{OK: true, Name: name, Note: "this runtime holds no running copy of it (nothing was started by start_process_app, or it already ended)"}
}

// ---- helpers --------------------------------------------------------------------------------------

// refreshed returns the app with its declaration re-read from disk. The declaration is the source of
// truth for what an app can do, and the agent edits it (or regenerates it); a stored copy from the last
// registration would make every edit invisible until something remembered to rescan.
func (s *ProcessAppService) refreshed(ctx context.Context, name string) (InnerApp, error) {
	name = strings.TrimSpace(name)
	if s.Store == nil {
		return InnerApp{}, fmt.Errorf("the app store is not available")
	}
	app, err := s.Store.GetByName(ctx, name)
	if err != nil {
		return InnerApp{}, fmt.Errorf("no app named %q%s", name, s.knownApps(ctx))
	}
	if !strings.EqualFold(app.Kind, "process") {
		return InnerApp{}, fmt.Errorf("%q is a %s app; this works on process apps (local programs with an HTTP interface)", name, app.Kind)
	}
	source := strings.TrimSpace(app.Metadata["app.source"])
	if source == "" {
		return app, nil
	}
	if _, err := os.Stat(source); err != nil {
		// The file moved or was deleted. The stored record still works; saying nothing would hide that.
		return app, nil
	}
	decl, err := LoadAppDeclaration(source)
	if err != nil {
		return InnerApp{}, fmt.Errorf("the declaration of %q cannot be read: %w", name, err)
	}
	if err := decl.Validate(); err != nil {
		return InnerApp{}, fmt.Errorf("the declaration of %q is not valid, so nothing was changed: %w", name, err)
	}
	fresh := decl.ToInnerApp()
	fresh.ID, fresh.CreatedAt = app.ID, app.CreatedAt
	// Someone may have switched the app off in the UI; a refresh must not switch it back on.
	fresh.Enabled = app.Enabled && !decl.Disabled()
	if err := s.Store.Upsert(ctx, fresh); err != nil {
		return InnerApp{}, err
	}
	s.announce(fresh)
	return fresh, nil
}

// registerFile registers the declaration at path, keeping the id and creation time of an app that is
// already registered under that name.
func (s *ProcessAppService) registerFile(ctx context.Context, path string) (InnerApp, error) {
	decl, err := LoadAppDeclaration(path)
	if err != nil {
		return InnerApp{}, err
	}
	if err := decl.Validate(); err != nil {
		return InnerApp{}, err
	}
	app := decl.ToInnerApp()
	if prev, err := s.Store.GetByName(ctx, app.Name); err == nil {
		app.ID, app.CreatedAt = prev.ID, prev.CreatedAt
	}
	if err := s.Store.Upsert(ctx, app); err != nil {
		return InnerApp{}, err
	}
	got, err := s.Store.GetByName(ctx, app.Name)
	if err != nil {
		return InnerApp{}, err
	}
	s.announce(got)
	return got, nil
}

func (s *ProcessAppService) announce(app InnerApp) {
	if s.OnRegistered != nil {
		s.OnRegistered(app)
	}
}

// nameIsFree refuses a name that belongs to an app of another kind. The store keys on the name, so
// registering a process app over a workflow or a UI would silently replace it.
func (s *ProcessAppService) nameIsFree(ctx context.Context, name string, mayReplaceProcess bool) error {
	existing, err := s.Store.GetByName(ctx, name)
	if err != nil {
		return nil
	}
	if !strings.EqualFold(existing.Kind, "process") {
		return fmt.Errorf("an app named %q already exists and is a %s app; choose another name so it is not replaced", name, existing.Kind)
	}
	if !mayReplaceProcess {
		return fmt.Errorf("a process app named %q is already registered (%s); choose another name, or set overwrite to replace it", name, existing.Metadata["app.source"])
	}
	return nil
}

// resolveDir decides where an app's folder goes and refuses places nothing may be written.
func (s *ProcessAppService) resolveDir(dir, name string) (string, error) {
	dir = strings.TrimSpace(dir)
	ws := s.workspace()
	var abs string
	switch {
	case dir == "" && ws != "":
		abs = filepath.Join(ws, ".agentgo", "apps", name)
	case dir == "":
		abs = filepath.Join(s.DataDir, "process-apps", name)
	case filepath.IsAbs(dir):
		abs = dir
	case ws != "":
		abs = filepath.Join(ws, dir)
	default:
		abs = filepath.Join(s.DataDir, dir)
	}
	abs, err := filepath.Abs(abs)
	if err != nil {
		return "", err
	}
	if why := pathgrant.Default.Forbidden(abs); why != "" {
		return "", fmt.Errorf("%s cannot be used (%s)", abs, why)
	}
	return abs, nil
}

// usedPorts are the ports other process apps already declare.
func (s *ProcessAppService) usedPorts(ctx context.Context) map[int]bool {
	used := map[int]bool{}
	rows, err := s.Store.List(ctx, 500)
	if err != nil {
		return used
	}
	for _, a := range rows {
		if !strings.EqualFold(a.Kind, "process") {
			continue
		}
		if u, err := url.Parse(a.Metadata[processBaseURLKey]); err == nil {
			if p, err := strconv.Atoi(u.Port()); err == nil {
				used[p] = true
			}
		}
	}
	return used
}

// knownApps lists the process apps that do exist, for an error about one that does not.
func (s *ProcessAppService) knownApps(ctx context.Context) string {
	rows, err := s.Store.List(ctx, 200)
	if err != nil {
		return ""
	}
	var names []string
	for _, a := range rows {
		if strings.EqualFold(a.Kind, "process") {
			names = append(names, a.Name)
		}
	}
	if len(names) == 0 {
		return " (there are no process apps yet; scaffold_process_app creates one)"
	}
	sort.Strings(names)
	return " (process apps: " + strings.Join(names, ", ") + ")"
}

// logPath is where an app's output goes. An app inside the workspace keeps its log beside it, where the
// agent can read it with its ordinary file tools; one registered from elsewhere logs under the data
// folder rather than writing into someone else's project.
func (s *ProcessAppService) logPath(app InnerApp, start ProcessStart) string {
	if ws := s.workspace(); ws != "" && pathgrant.Under(start.Dir, ws) {
		return filepath.Join(start.Dir, "logs", "server.log")
	}
	return filepath.Join(s.DataDir, "app-logs", app.Name+".log")
}
