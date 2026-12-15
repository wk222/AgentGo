package main

import (
	_ "embed"
	"sync/atomic"

	"agentgo/internal/bridge"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed tray_icon.png
var trayIconPNG []byte

// setupSystemTray installs a system tray icon and intercepts WindowClosing so closing
// the window hides to tray when tray residency is enabled, keeping cron/triggers/IM alive.
func setupSystemTray(app *application.App, win *application.WebviewWindow, rt *bridge.Runtime) {
	if app == nil || win == nil || rt == nil {
		return
	}

	var quitting atomic.Bool

	tray := app.SystemTray.New()
	if len(trayIconPNG) > 0 {
		tray.SetIcon(trayIconPNG)
	}
	tray.SetTooltip("AgentGo")
	tray.OnClick(func() {
		win.Show()
		win.Focus()
	})

	menu := app.NewMenu()
	menu.Add("显示 AgentGo").OnClick(func(_ *application.Context) {
		win.Show()
		win.Focus()
	})
	menu.Add("打开主动收件箱").OnClick(func(_ *application.Context) {
		win.Show()
		win.Focus()
		app.Event.Emit("ui:navigate", "inbox")
	})
	menu.AddSeparator()
	menu.Add("退出 AgentGo").OnClick(func(_ *application.Context) {
		quitting.Store(true)
		app.Quit()
	})
	tray.SetMenu(menu)

	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !quitting.Load() && rt.TrayResidentEnabled() {
			e.Cancel()
			win.Hide()
		}
	})
}
