//go:build web

package bridge

import (
	"net/url"
	"strings"

	"agentgo/internal/hostui"
	"agentgo/internal/proactive"
)

// SetDesktopBaseURL is a no-op in the browser server build.
func SetDesktopBaseURL(string) {}

// hostKind names the shell this binary is: the browser build.
const hostKind = "web"

// desktopApp has no meaning without a Wails window; the field stays nil.
type desktopApp = *struct{}

func desktopEventsReady() bool { return false }

func desktopEmit(string, any) {}

// ForwardFileDrops is a no-op here: the browser build has no native window (the
// page works the path out itself, see ResolveDroppedFile). It takes any so the
// shared desktop entry point still compiles under -tags web without Wails types.
func ForwardFileDrops(any) {}

// openExternalURL opens a link in a browser on the machine running AgentGo.
func (s *AppService) openExternalURL(link string) error {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return err
	}
	return hostui.FindBrowser().Open(u.String())
}

// openUtilityWindow asks the page to open a new browser tab: a browser build has
// no separate native windows. The web shell script reads "open_url".
func (s *AppService) openUtilityWindow(name, title, windowURL string, width, height, minWidth, minHeight int) map[string]any {
	return map[string]any{"success": true, "window": name, "open_url": windowURL}
}

// GetWindowState returns desktop:false in the web server build so browser tabs hide desktop window buttons.
func (s *AppService) GetWindowState() map[string]any {
	return map[string]any{"desktop": false, "maximized": false}
}

// WindowMinimize is a no-op in the browser build.
func (s *AppService) WindowMinimize() map[string]any {
	return map[string]any{"success": false}
}

// WindowToggleMaximize is a no-op in the browser build.
func (s *AppService) WindowToggleMaximize() map[string]any {
	return map[string]any{"success": false, "maximized": false}
}

// WindowClose is a no-op in the browser build.
func (s *AppService) WindowClose() map[string]any {
	return map[string]any{"success": false}
}

// ToggleSpotlightWindow is unavailable in browser builds.
func (s *AppService) ToggleSpotlightWindow() map[string]any {
	return map[string]any{"success": false}
}

// HideAuxWindow is unavailable in browser builds.
func (s *AppService) HideAuxWindow(string) map[string]any {
	return map[string]any{"success": false}
}

// FocusMainWindow is a no-op in browser builds.
func (s *AppService) FocusMainWindow(string) map[string]any {
	return map[string]any{"success": false}
}

// ShowAmbientToast is unavailable in browser builds.
func (s *AppService) ShowAmbientToast(string) map[string]any {
	return map[string]any{"success": false}
}

func (rt *Runtime) maybeShowAmbientToast(string, proactive.WorldState, bool) {}
