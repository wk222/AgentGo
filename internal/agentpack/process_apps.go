package agentpack

import (
	"strings"

	"agentgo/internal/apps"
	"agentgo/internal/config"
)

// A process app is a program that runs on its own, from a folder on the machine that made it. What this
// package knows about it is therefore small: it says so in the catalog, and it refuses to pack one.

// processAppCatalogHint is what the extension_catalog tool adds to its own description so a model that
// asks "how do I extend this" learns that a service with an HTTP interface has a home. It says nothing
// while the tools for it are off.
func processAppCatalogHint() string {
	if !config.ProcessApps.On() {
		return ""
	}
	return " A service that keeps running behind an HTTP interface is a process app: scaffold_process_app, start_process_app, verify_process_app."
}

// processAppCatalogGuide is the same pointer, but placed in the catalog result next to the apps it
// describes. It is empty while the tools are off.
func processAppCatalogGuide() string {
	if !config.ProcessApps.On() {
		return ""
	}
	return "A process app is a local program with an HTTP interface that keeps running; it is listed in apps with kind process and the actions it offers. " +
		"scaffold_process_app creates one, start_process_app runs it, verify_process_app checks it, invoke_app_capability calls it, and the process-app skill has the steps. " +
		"Packs and versions do not carry process apps: keep the program's folder in git."
}

// processAppNotPacked explains why a process app cannot go into a pack or a version, or returns "" for
// any other kind of app.
//
// A pack would carry the app's description and the address it listens on but not the program, so a
// version of it would restore nothing, and a recipient would get an app whose start command points into a
// folder that only exists on the machine that made the pack. Saying so is better than a snapshot that looks
// like a backup and is not one.
func processAppNotPacked(app apps.InnerApp) string {
	if !strings.EqualFold(strings.TrimSpace(app.Kind), "process") {
		return ""
	}
	where := "its own folder"
	if start, ok := apps.ProcessStartOf(app); ok && start.Dir != "" {
		where = start.Dir
	}
	return "is a process app: it runs a program from " + where + " on this machine, and a pack would carry only its description, not the program. " +
		"Keep a version of that folder with git or a copy instead."
}
