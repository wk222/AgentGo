package bridge

import (
	"context"
	"errors"
	"log"
	"path/filepath"
	"strings"
	"time"

	"agentgo/internal/browsercontrol"
	"agentgo/internal/config"
	"agentgo/internal/governance"
	"agentgo/internal/hostgrant"
	"agentgo/internal/plugin"
	"agentgo/internal/tools"
)

// browserEnv is what the plugin needs from the app.
type browserEnv struct {
	DataDir string // app data dir; the browser profile and screenshots live below it
	// Settings is this plugin's manifest entry, read once when the plugin is built.
	Settings *plugin.Settings
}

func (s *AppService) browserEnv() browserEnv {
	if s.rt == nil {
		return browserEnv{Settings: plugin.NewSettings(nil)}
	}
	return browserEnv{DataDir: s.rt.DataDir(), Settings: plugin.NewSettings(s.pluginSettings("browsercontrol"))}
}

// browserSettingOr returns a manifest setting unless an environment variable already answered. The
// environment wins for the same reason it does in rekit: a variable set for one run is a narrower
// statement than a file edited weeks ago.
func browserSettingOr(envValue, settingsValue string) string {
	if v := strings.TrimSpace(envValue); v != "" {
		return v
	}
	return strings.TrimSpace(settingsValue)
}

// browsercontrolPlugin contributes browser_open, browser_snapshot, browser_click,
// browser_fill, browser_press, browser_scroll, browser_back, browser_screenshot
// and browser_close: the agent drives a real Chrome or Edge window over the
// DevTools protocol, written in Go with no driver, no Node and no download, so
// it works on an intranet PC. The window is the user's too: they sign in once
// in AgentGo's own browser profile and the agent works inside that session.
//
// Opening, clicking, typing and pressing keys act on the other side, so they are
// MEDIUM risk, need approval like file writes and are held back in the
// read-only canvas. Looking, scrolling, going back, screenshots and closing
// change nothing there and are LOW risk. Every request the browser makes is
// checked against the same private-network rule as web_fetch.
//
//	AGENTGO_BROWSER_CONTROL=0           disable the plugin
//	AGENTGO_BROWSER_PATH=<exe>          Chrome/Edge to use instead of the installed one
//	AGENTGO_BROWSER_PRIVATE_HOSTS=a,b   intranet hosts always allowed (exact names or IPs); any other private host is
//	                                    asked about on first use and remembered (package hostgrant)
//	AGENTGO_BROWSER_HEADLESS=1          no visible window
func browsercontrolPlugin(env browserEnv) (plugin.Plugin, bool) {
	if env.DataDir == "" || !config.BrowserControl.On() {
		return plugin.Plugin{}, false
	}
	if w := env.Settings.Warn(); w != "" {
		log.Printf("[browsercontrol] settings: %s", w)
	}
	settingsPath := env.Settings.String("browser_path", "")
	if _, found := browsercontrol.FindBrowser(browserSettingOr(config.BrowserPath.Get(), settingsPath)); !found {
		log.Printf("[browsercontrol] no Chrome or Edge found; browser tools are not offered")
		return plugin.Plugin{}, false
	}
	return plugin.Plugin{
		Name:   "browsercontrol",
		Inject: []string{svcTools},
		Apply: func(c *plugin.Context) error {
			reg, err := plugin.Use[*tools.Registry](c, svcTools)
			if err != nil {
				return err
			}
			// Looked up again on every start, not once at registration: saving a new browser path in settings reloads
			// this plugin (browser_settings.go) and the reload must see it.
			exe, found := browsercontrol.FindBrowser(browserSettingOr(config.BrowserPath.Get(), settingsPath))
			if !found {
				return errors.New("no Chrome or Edge was found at the configured path")
			}
			// Hosts come from two places: the operator's AGENTGO_BROWSER_PRIVATE_HOSTS, fixed for the process, and the
			// ones the person allowed (hostgrant), which change while the app runs.
			policy := &browsercontrol.Policy{
				PrivateHosts: browsercontrol.ParsePrivateHosts(config.BrowserPrivateHosts.Get()),
				Granted:      hostgrant.Default.Allowed,
			}
			ctrl := browsercontrol.New(browsercontrol.Config{
				BrowserPath: exe,
				ProfileDir:  filepath.Join(env.DataDir, "browser", "profile"),
				ShotDir:     filepath.Join(env.DataDir, "browser", "screenshots"),
				// Shown in the task page's tab by default, so the browser needs no window of its own.
				Headless: config.BrowserHeadless.On() || browserWindow() == browserInPanel,
				Policy:   policy,
			})
			// Governance asks the person before the first visit to a private host (HostPolicyStage); it needs this
			// to know which addresses that applies to.
			hostgrant.Default.SetClassifier(policy.NeedsGrant)
			c.Effect("host classifier", func() { hostgrant.Default.SetClassifier(nil) })
			// The task page's "浏览器" tab looks at this browser (GetBrowserFrame).
			setLiveBrowser(ctrl)
			c.Effect("live browser", func() { clearLiveBrowser(ctrl) })
			c.Effect("close browser", func() {
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()
				_ = ctrl.Close(ctx)
			})
			ts, err := browsercontrol.Tools(ctrl)
			if err != nil {
				return err
			}
			for _, t := range ts {
				info, err := t.Info(context.Background())
				if err != nil {
					return err
				}
				name := info.Name
				spec := tools.Spec{Name: name, Source: browsercontrol.Source, Deferred: true, Risk: governance.RiskLow}
				if browsercontrol.Acting(name) {
					spec.Mutating, spec.Risk = true, governance.RiskMedium
				}
				c.Effect("declare:"+name, tools.Declare(spec))
				// The person watching gets a one line summary of what the agent did out there ("打开了「球队战绩」").
				reg.AddTool(withBrowserSummary(name, t))
				c.Contribute("tool", name, func() { reg.RemoveTool(name) })
			}
			log.Printf("[browsercontrol] %d tools, browser %s", len(ts), exe)
			return nil
		},
	}, true
}
