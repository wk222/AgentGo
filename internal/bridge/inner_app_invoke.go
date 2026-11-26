package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agentgo/internal/apps"
	"agentgo/internal/config"
)

// AppsRoot returns the directory for on-disk app bundles.
func (r *Runtime) AppsRoot() string {
	return r.appsRoot
}

// AppStore returns the inner apps store.
func (r *Runtime) AppStore() *apps.Store {
	return r.appStore
}

// InvokeInnerApp is the unified entry for tools, UI IPC, and gateway.
func (r *Runtime) InvokeInnerApp(ctx context.Context, name, input, capability, action, payloadJSON string) apps.InvokeResult {
	if r.appStore == nil {
		return apps.InvokeResult{Error: "app store unavailable"}
	}
	app, err := r.appStore.GetByName(ctx, name)
	if err != nil {
		return apps.InvokeResult{Error: "app not found: " + name}
	}
	runner := &innerAppRunnerAdapter{rt: r}
	res := apps.Invoke(ctx, app, runner, apps.InvokeRequest{
		Input: input, Capability: capability, Action: action, PayloadJSON: payloadJSON,
	})
	if res.Error != "" && r.capBus != nil {
		r.capBus.PublishAppRuntimeError(name, res.Error)
	}
	return res
}

type innerAppRunnerAdapter struct{ rt *Runtime }

func (a *innerAppRunnerAdapter) RunWorkflow(ctx context.Context, workflowID, input string) (string, error) {
	return a.rt.RunWorkflow(ctx, workflowID, input)
}

func (a *innerAppRunnerAdapter) RunAgentPrompt(ctx context.Context, sessionID, systemPrompt, userInput string) (string, error) {
	return a.rt.RunAgentPrompt(ctx, sessionID, systemPrompt, userInput)
}

func invokeResultMap(res apps.InvokeResult) map[string]any {
	out := map[string]any{"success": res.Error == "", "output": res.Output, "kind": res.Kind}
	if res.Error != "" {
		out["error"] = res.Error
		out["success"] = false
	}
	if res.Meta != nil {
		out["meta"] = res.Meta
	}
	return out
}

func (r *Runtime) ReadInnerAppBundleFile(ctx context.Context, appName, relPath string) (content []byte, mime string, err error) {
	if r.appStore == nil {
		return nil, "", fmt.Errorf("app store unavailable")
	}
	app, err := r.appStore.GetByName(ctx, appName)
	if err != nil {
		return nil, "", err
	}
	dir, ok := apps.ResolveBundleDir(r.appsRoot, r.workspace, app)
	if !ok {
		return nil, "", fmt.Errorf("bundle not found for app %q", appName)
	}
	return apps.ReadBundleFile(dir, relPath)
}

func (r *Runtime) InnerAppPageHTML(ctx context.Context, appName string) (string, error) {
	return apps.PageHTML(ctx, r.appStore, r.appsRoot, r.workspace, appName)
}

func (r *Runtime) SyncAppsFromDisk(ctx context.Context) map[string]any {
	if r.appStore == nil {
		return map[string]any{"success": false, "error": "no store"}
	}
	n, err := apps.ScanRoots(ctx, r.appStore, r.appsRoot, r.workspaceAppsDir())
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	// Programs that describe themselves in their own directory (agentgo-app.json) are a second source,
	// and they are scanned separately because they do not live under the apps root: the declaration sits
	// beside the program, wherever the person put it.
	declared, problems := r.syncDeclaredApps(ctx)
	out := map[string]any{"success": true, "imported": n, "declared": declared}
	if len(problems) > 0 {
		out["problems"] = problems
	}
	return out
}

// syncDeclaredApps imports every agentgo-app.json found in the configured scan directories. It returns
// how many were registered and the declarations that could not be used.
//
// A declaration that fails is reported and skipped: one bad file must not stop the others, which is the
// same rule the plugin host follows for a failed plugin.
func (r *Runtime) syncDeclaredApps(ctx context.Context) (int, map[string]string) {
	dirs := r.declaredAppDirs()
	if len(dirs) == 0 {
		return 0, nil
	}
	found := apps.DiscoverApps(dirs)
	problems := found.Problems
	if problems == nil {
		problems = map[string]string{}
	}
	if r.appStore == nil {
		return 0, problems
	}
	imported := 0
	for _, decl := range found.Apps {
		app := decl.ToInnerApp()
		// The store keys on the name, so a declaration named like a workflow or a UI app would silently
		// replace it at the next start. A file on disk does not get to do that.
		if prev, err := r.appStore.GetByName(ctx, app.Name); err == nil && !strings.EqualFold(prev.Kind, "process") {
			problems[decl.Source] = fmt.Sprintf("name %q belongs to a %s app, which a declaration does not replace; rename one of them", app.Name, prev.Kind)
			continue
		}
		if err := r.appStore.Upsert(ctx, app); err != nil {
			problems[decl.Source] = err.Error()
			continue
		}
		if r.capBus != nil {
			r.capBus.Register("app", app.Name, "inner", map[string]string{
				"kind": app.Kind, "source": decl.Source,
			})
		}
		imported++
	}
	return imported, problems
}

// declaredAppDirs is where to look for agentgo-app.json.
//
// The list is broad on purpose: a program on this machine can be anywhere, and a scan that misses it is
// indistinguishable from a program that does not exist. AGENTGO_APP_DIRS adds directories, which is what
// makes a declaration in a project folder usable without moving it.
func (r *Runtime) declaredAppDirs() []string {
	var dirs []string
	if v := strings.TrimSpace(config.AppDirs.Get()); v != "" {
		for _, part := range strings.Split(v, string(os.PathListSeparator)) {
			if p := strings.TrimSpace(part); p != "" {
				dirs = append(dirs, p)
			}
		}
	}
	if r.dataDir != "" {
		dirs = append(dirs, filepath.Join(r.dataDir, "apps"))
	}
	if r.workspace != "" {
		// .agentgo/apps is where scaffold_process_app puts what the agent builds; it is scanned so that a
		// project carries its apps with it, and so that one built in an earlier session is still there when
		// the store was recreated.
		dirs = append(dirs, filepath.Join(r.workspace, ".agentgo", "apps"), filepath.Join(r.workspace, "apps"), r.workspace)
	}
	return dirs
}

func (r *Runtime) workspaceAppsDir() string {
	if r.workspace == "" {
		return ""
	}
	return r.workspace + "/apps"
}

func marshalApps(list []apps.InnerApp) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, a := range list {
		b, _ := json.Marshal(a)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		m["has_ui"] = a.Kind == "ui" || a.BundlePath != ""
		m["manifest"] = apps.ManifestFor(a)
		out = append(out, m)
	}
	return out
}
