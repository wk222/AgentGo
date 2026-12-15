//go:build !web

package bridge

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"

	"agentgo/internal/proactive"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

var (
	desktopURLMu   sync.RWMutex
	desktopBaseURL = "/"
)

// SetDesktopBaseURL records the root URL ("/" or Vite dev server URL) for secondary companion windows.
func SetDesktopBaseURL(raw string) {
	u := strings.TrimSpace(raw)
	if u == "" {
		u = "/"
	}
	desktopURLMu.Lock()
	desktopBaseURL = u
	desktopURLMu.Unlock()
}

func desktopViewURL(query string) string {
	desktopURLMu.RLock()
	base := desktopBaseURL
	desktopURLMu.RUnlock()
	if base == "" {
		base = "/"
	}
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	} else if !strings.HasSuffix(base, "/") && !strings.HasPrefix(base, "/") {
		base += "/"
	}
	return base + sep + strings.TrimPrefix(query, "?")
}

// hostKind names the shell this binary is: the Wails desktop window.
const hostKind = "desktop"

// desktopApp is the Wails application that hosts the WebView2 window.
type desktopApp = *application.App

// ServiceStartup is called by the Wails runtime when the service is registered.
func (s *AppService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.app = application.Get()
	s.startTaskEvents()
	return nil
}

// ForwardFileDrops turns files dropped on the window into the "files:dropped" UI
// event. The window must be created with EnableFileDrop, and the page marks the
// areas that accept drops with a data-file-drop-target attribute.
func ForwardFileDrops(win *application.WebviewWindow) {
	if win == nil {
		return
	}
	win.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		emitEvent(EventFilesDropped, droppedFilesPayload(e.Context().DroppedFiles()))
	})
}

func desktopEventsReady() bool {
	app := application.Get()
	return app != nil && app.Event != nil
}

func desktopEmit(name string, data any) {
	if app := application.Get(); app != nil && app.Event != nil {
		app.Event.Emit(name, data)
	}
}

// openExternalURL opens a link in the system browser.
func (s *AppService) openExternalURL(url string) error {
	if s.app == nil {
		return nil
	}
	return s.app.Browser.OpenURL(url)
}

var errNoDesktopHost = errors.New("app not initialized")

func (s *AppService) openUtilityWindow(name, title, windowURL string, width, height, minWidth, minHeight int) map[string]any {
	if s.app == nil {
		return map[string]any{"success": false, "error": errNoDesktopHost.Error()}
	}
	if win, ok := s.app.Window.GetByName(name); ok {
		win.SetURL(windowURL).Show()
		win.Focus()
		return map[string]any{"success": true, "window": name, "reused": true}
	}

	s.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:      name,
		Title:     title,
		Width:     width,
		Height:    height,
		MinWidth:  minWidth,
		MinHeight: minHeight,
		URL:       windowURL,
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 50,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
	})

	return map[string]any{"success": true, "window": name}
}

func (s *AppService) currentWindow() application.Window {
	if s == nil {
		return nil
	}
	app := s.app
	if app == nil {
		app = application.Get()
	}
	if app == nil || app.Window == nil {
		return nil
	}
	if w := app.Window.Current(); w != nil {
		return w
	}
	if all := app.Window.GetAll(); len(all) > 0 {
		return all[0]
	}
	return nil
}

// GetWindowState reports whether the app runs inside a native desktop window and its maximized state.
func (s *AppService) GetWindowState() map[string]any {
	w := s.currentWindow()
	return map[string]any{
		"desktop":   w != nil,
		"maximized": w != nil && w.IsMaximised(),
	}
}

// WindowMinimize minimizes the active desktop window.
func (s *AppService) WindowMinimize() map[string]any {
	w := s.currentWindow()
	if w == nil {
		return map[string]any{"success": false}
	}
	w.Minimise()
	return map[string]any{"success": true}
}

// WindowToggleMaximize toggles the maximized state of the active desktop window.
func (s *AppService) WindowToggleMaximize() map[string]any {
	w := s.currentWindow()
	if w == nil {
		return map[string]any{"success": false, "maximized": false}
	}
	w.ToggleMaximise()
	return map[string]any{"success": true, "maximized": w.IsMaximised()}
}

// WindowClose closes the active desktop window, firing WindowClosing hooks (e.g., tray residency).
func (s *AppService) WindowClose() map[string]any {
	w := s.currentWindow()
	if w == nil {
		return map[string]any{"success": false}
	}
	w.Close()
	return map[string]any{"success": true}
}

func (s *AppService) primaryMainWindow() application.Window {
	if s == nil {
		return nil
	}
	app := s.app
	if app == nil {
		app = application.Get()
	}
	if app == nil || app.Window == nil {
		return nil
	}
	for _, w := range app.Window.GetAll() {
		name := w.Name()
		if name != "mate-spotlight" && name != "mate-toast" {
			return w
		}
	}
	return s.currentWindow()
}

// ToggleSpotlightWindow shows, focuses, or hides the frameless AlwaysOnTop Spotlight capsule.
func (s *AppService) ToggleSpotlightWindow() map[string]any {
	app := s.app
	if app == nil {
		app = application.Get()
	}
	if app == nil || app.Window == nil {
		return map[string]any{"success": false, "error": errNoDesktopHost.Error()}
	}
	if win, ok := app.Window.GetByName("mate-spotlight"); ok {
		if win.IsVisible() {
			win.Hide()
			return map[string]any{"success": true, "visible": false}
		}
		win.Center()
		win.Show()
		win.Focus()
		return map[string]any{"success": true, "visible": true}
	}
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "mate-spotlight",
		Title:            "Work Partner 胶囊",
		Width:            640,
		Height:           430,
		Frameless:        true,
		AlwaysOnTop:      true,
		HideOnFocusLost:  true,
		HideOnEscape:     true,
		InitialPosition:  application.WindowCentered,
		URL:              desktopViewURL("view=spotlight"),
		BackgroundColour: application.NewRGB(244, 241, 234),
		Windows: application.WindowsWindow{
			DisableFramelessWindowDecorations: false,
			HiddenOnTaskbar:                   true,
		},
		Mac: application.MacWindow{
			TitleBar:                application.MacTitleBarHiddenInset,
			InvisibleTitleBarHeight: 36,
		},
	})
	win.Show()
	win.Focus()
	return map[string]any{"success": true, "visible": true}
}

// HideAuxWindow hides a named auxiliary companion window ("mate-spotlight" or "mate-toast").
func (s *AppService) HideAuxWindow(name string) map[string]any {
	app := s.app
	if app == nil {
		app = application.Get()
	}
	if app == nil || app.Window == nil {
		return map[string]any{"success": false}
	}
	if w, ok := app.Window.GetByName(strings.TrimSpace(name)); ok {
		w.Hide()
		return map[string]any{"success": true}
	}
	return map[string]any{"success": false}
}

// FocusMainWindow brings the primary Mate window to the foreground and optionally navigates to a page.
func (s *AppService) FocusMainWindow(page string) map[string]any {
	s.HideAuxWindow("mate-spotlight")
	s.HideAuxWindow("mate-toast")
	if w := s.primaryMainWindow(); w != nil {
		w.Show()
		w.Focus()
	}
	if p := strings.TrimSpace(page); p != "" {
		desktopEmit("ui:navigate", p)
	}
	return map[string]any{"success": true}
}

// ShowAmbientToast opens or updates the bottom-right ambient proactive notification card.
func (s *AppService) ShowAmbientToast(deliveryID string) map[string]any {
	app := s.app
	if app == nil {
		app = application.Get()
	}
	if app == nil || app.Window == nil {
		return map[string]any{"success": false}
	}
	target := desktopViewURL("view=toast&id=" + url.QueryEscape(strings.TrimSpace(deliveryID)))
	var win application.Window
	if existing, ok := app.Window.GetByName("mate-toast"); ok {
		existing.SetURL(target)
		win = existing
	} else {
		win = app.Window.NewWithOptions(application.WebviewWindowOptions{
			Name:             "mate-toast",
			Title:            "Work Partner 提醒",
			Width:            368,
			Height:           162,
			Frameless:        true,
			AlwaysOnTop:      true,
			HideOnEscape:     true,
			URL:              target,
			BackgroundColour: application.NewRGB(244, 241, 234),
			Windows: application.WindowsWindow{
				DisableFramelessWindowDecorations: false,
				HiddenOnTaskbar:                   true,
			},
		})
	}
	if app.Screen != nil {
		if scr := app.Screen.GetPrimary(); scr != nil {
			wa := scr.WorkArea
			x := wa.X + wa.Width - 384
			y := wa.Y + wa.Height - 178
			if x < 16 {
				x = 16
			}
			if y < 16 {
				y = 16
			}
			win.SetPosition(x, y)
		}
	}
	win.Show()
	return map[string]any{"success": true}
}

func (rt *Runtime) maybeShowAmbientToast(deliveryID string, world proactive.WorldState, inQuiet bool) {
	if rt == nil || strings.TrimSpace(deliveryID) == "" || inQuiet || world.IsFullscreen || world.OSIdleSecs < 2 {
		return
	}
	app := application.Get()
	if app == nil || app.Window == nil {
		return
	}
	svc := NewAppService(rt)
	svc.app = app
	go svc.ShowAmbientToast(deliveryID)
}
