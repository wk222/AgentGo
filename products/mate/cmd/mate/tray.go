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
// the window hides to tray when tray residency is enabled, keeping proactive tasks alive.
func setupSystemTray(app *application.App, win *application.WebviewWindow, rt *bridge.Runtime, svc *bridge.AppService, productName string) {
	if app == nil || win == nil || rt == nil {
		return
	}
	if productName == "" {
		productName = "Work Partner"
	}

	var quitting atomic.Bool

	tray := app.SystemTray.New()
	if len(trayIconPNG) > 0 {
		tray.SetIcon(trayIconPNG)
	}
	tray.SetTooltip(productName)
	tray.OnClick(func() {
		win.Show()
		win.Focus()
	})

	menu := app.NewMenu()
	menu.Add("显示 " + productName).OnClick(func(_ *application.Context) {
		win.Show()
		win.Focus()
	})
	if svc != nil {
		menu.Add("快速唤起胶囊 (Spotlight)").OnClick(func(_ *application.Context) {
			svc.ToggleSpotlightWindow()
		})
	}
	menu.Add("打开主动提醒").OnClick(func(_ *application.Context) {
		win.Show()
		win.Focus()
		app.Event.Emit("ui:navigate", "proactive")
	})
	menu.Add("暂停主动提醒 1 小时").OnClick(func(_ *application.Context) {
		_, _ = rt.SetProactiveControl("pause", 60, "")
	})
	menu.Add("恢复主动提醒").OnClick(func(_ *application.Context) {
		_, _ = rt.SetProactiveControl("resume", 0, "")
	})
	menu.AddSeparator()
	menu.Add("退出 " + productName).OnClick(func(_ *application.Context) {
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
