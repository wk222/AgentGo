// Command mate is the Mate desktop app: the AgentGo engine behind a task-style
// UI for office work. See products/mate for what makes it a product of its own
// (product.json, its web UI, its data folder).
package main

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"agentgo/internal/bridge"
	"agentgo/internal/hostui"
	"agentgo/products/mate"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func hasArg(arg string) bool {
	for _, a := range os.Args[1:] {
		if strings.TrimPrefix(a, "-") == strings.TrimPrefix(arg, "-") {
			return true
		}
	}
	return false
}

// fatal ends the process after a failure to start and says why: the desktop
// build has no console, so a plain log.Fatal would look like it never opened.
func fatal(what string, err error, withLog bool) {
	text := what + "：\n\n" + err.Error()
	if withLog {
		text += "\n\n详细日志：" + filepath.Join(bridge.DefaultDataDir(), "agentgo.log")
	}
	log.Print("[Mate] " + text)
	hostui.ShowFatalDialog("Mate 无法启动", text)
	os.Exit(1)
}

func main() {
	cfg, err := mate.Load()
	if err != nil {
		fatal("产品配置有误", err, false)
	}
	// Everything the engine keeps (database, settings, logs, attachments) goes in
	// this product's own folder, not the stock AgentGo one.
	bridge.SetDataDir(cfg.DataDir())

	rt, err := bridge.NewRuntime()
	if err != nil {
		fatal(cfg.ProductName+" 启动失败", err, true)
	}
	defer rt.Close()

	// --dev (or MATE_DEV) points the window at the Vite dev server of
	// products/mate/frontend instead of the embedded build.
	targetURL := "/"
	dev := hasArg("--dev") || os.Getenv("MATE_DEV") != ""
	if dev {
		port := os.Getenv("WAILS_VITE_PORT")
		if port == "" {
			port = "9246"
		}
		targetURL = "http://127.0.0.1:" + port
		log.Println("[Mate] 开发模式，窗口指向", targetURL)
	}
	bridge.SetDesktopBaseURL(targetURL)

	appService := bridge.NewAppService(rt)
	bundled := application.BundledAssetFileServer(mate.Assets())
	assetHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/wails/custom.js":
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			_, _ = w.Write([]byte("// wails custom\n"))
		case strings.HasPrefix(r.URL.Path, "/attachments/"):
			hostui.ServeAttachment(w, r, filepath.Join(rt.DataDir(), "attachments"))
		default:
			bundled.ServeHTTP(w, r)
		}
	})

	app := application.New(application.Options{
		Name:        cfg.ProductName,
		Description: cfg.Tagline,
		Services:    []application.Service{application.NewService(appService)},
		Assets:      application.AssetOptions{Handler: assetHandler},
		Mac:         application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})

	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:                  cfg.Window.Title,
		Width:                  cfg.Window.Width,
		Height:                 cfg.Window.Height,
		MinWidth:               cfg.Window.MinWidth,
		MinHeight:              cfg.Window.MinHeight,
		URL:                    targetURL,
		Frameless:              true,
		BackgroundColour:       application.NewRGB(244, 241, 234),
		OpenInspectorOnStartup: dev,
		DevToolsEnabled:        true,
		// WebView2 then hands us the real paths of files dropped on the composer.
		EnableFileDrop: true,
		Windows: application.WindowsWindow{
			DisableFramelessWindowDecorations: false,
		},
		Mac: application.MacWindow{
			TitleBar:                application.MacTitleBarHiddenInset,
			InvisibleTitleBarHeight: 36,
		},
	})
	bridge.ForwardFileDrops(win)
	setupSystemTray(app, win, rt, appService, cfg.ProductName)

	if err := app.Run(); err != nil {
		fatal("桌面窗口无法打开（常见原因：缺少 WebView2 运行时；可改用浏览器版 mate-web）", err, true)
	}
}
