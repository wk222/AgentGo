package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"agentgo/internal/browsercontrol"
	"agentgo/internal/config"
	"agentgo/internal/hostgrant"
	"agentgo/internal/plugin"
)

// BrowserSettings are what the browser tools need to know on an intranet PC: which browser to drive (when it is not
// an installed Chrome or Edge, e.g. Qianxin's) and which private-network hosts it may open. They were environment
// variables (AGENTGO_BROWSER_PATH / AGENTGO_BROWSER_PRIVATE_HOSTS); this is the person's copy, saved in the data
// directory. The host list is filled mostly by approving the first visit to a host (governance.HostPolicyStage); the
// settings page shows it and lets a host be taken off again.
type BrowserSettings struct {
	Path         string `json:"path"`
	PrivateHosts string `json:"private_hosts"` // normalised, comma separated
	// Window is where the person sees the page: "panel" (or empty) shows it in the task page's "浏览器" tab and the
	// browser runs without a window of its own; "window" opens the browser as a window of its own.
	Window string `json:"window,omitempty"`
}

const (
	browserSettingsFile = "browser-settings.json"
	browserInPanel      = "panel"
	browserInWindow     = "window"
)

// browserWindowMode is the saved choice, read by the plugin each time it starts.
var browserWindowMode struct {
	sync.Mutex
	mode string
}

func browserWindow() string {
	browserWindowMode.Lock()
	defer browserWindowMode.Unlock()
	if browserWindowMode.mode == browserInWindow {
		return browserInWindow
	}
	return browserInPanel
}

func setBrowserWindow(mode string) {
	browserWindowMode.Lock()
	browserWindowMode.mode = mode
	browserWindowMode.Unlock()
}

func currentBrowserSettings() BrowserSettings {
	return BrowserSettings{Path: config.BrowserPath.Get(), PrivateHosts: strings.Join(hostgrant.Default.List(), ","), Window: browserWindow()}
}

var hostName = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]*[a-z0-9])?$`)

// normalizeBrowserHosts turns whatever was typed or pasted into the list the policy wants: exact lower-case host names
// or IPs, comma separated. A whole address pasted from the address bar ("http://oa.corp:8080/login") is reduced to its
// host, because the policy matches on host only. Wildcards are refused: the list is a security boundary, so every
// entry must be a system someone chose on purpose.
func normalizeBrowserHosts(text string) (string, error) {
	fields := strings.FieldsFunc(text, func(r rune) bool {
		return strings.ContainsRune(",;，；、\r\n\t ", r)
	})
	var out []string
	seen := map[string]bool{}
	for _, f := range fields {
		host := f
		if strings.Contains(host, "://") {
			u, err := url.Parse(host)
			if err != nil || u.Hostname() == "" {
				return "", fmt.Errorf("「%s」不是有效的网址", f)
			}
			host = u.Hostname()
		} else {
			if i := strings.IndexAny(host, "/?#"); i >= 0 {
				host = host[:i]
			}
			if strings.Count(host, ":") == 1 { // host:port; an IPv6 literal has several colons
				host = host[:strings.Index(host, ":")]
			}
		}
		host = strings.Trim(strings.ToLower(host), "[]")
		host = strings.TrimSuffix(host, ".")
		if strings.ContainsAny(host, "*?") {
			return "", fmt.Errorf("「%s」含有通配符：这里只能写具体的主机名或 IP，不支持 *", f)
		}
		if _, err := netip.ParseAddr(host); err != nil && !hostName.MatchString(host) {
			return "", fmt.Errorf("「%s」不是有效的主机名或 IP", f)
		}
		if !seen[host] {
			seen[host] = true
			out = append(out, host)
		}
	}
	return strings.Join(out, ","), nil
}

// cleanBrowserPath trims the quotes people copy along with a path and checks that it names a file.
func cleanBrowserPath(p string) (string, error) {
	p = strings.Trim(strings.TrimSpace(p), `"'`)
	if p == "" {
		return "", nil
	}
	st, err := os.Stat(p)
	if err != nil {
		return "", errors.New("找不到这个文件，请检查路径（要指到浏览器的 .exe 程序）")
	}
	if st.IsDir() {
		return "", errors.New("这是一个文件夹，请指到浏览器的 .exe 程序")
	}
	return p, nil
}

// browserFileMu serialises writes of browser-settings.json: the settings page and an approved first visit to a host
// (which runs on the agent's goroutine) can both save.
var browserFileMu sync.Mutex

func splitHosts(list string) []string {
	var out []string
	for _, h := range strings.Split(list, ",") {
		if h = strings.TrimSpace(h); h != "" {
			out = append(out, h)
		}
	}
	return out
}

func readBrowserSettings(dataDir string) (BrowserSettings, error) {
	var c BrowserSettings
	raw, err := os.ReadFile(filepath.Join(dataDir, browserSettingsFile))
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(raw, &c)
}

// loadBrowserSettings reads what was saved and wires the allowed-host list to the file: hosts the person approves
// while working are saved as they are approved.
func loadBrowserSettings(dataDir string) error {
	hostgrant.Default.OnChange(func(hosts []string) {
		browserFileMu.Lock()
		defer browserFileMu.Unlock()
		c, _ := readBrowserSettings(dataDir)
		c.PrivateHosts = strings.Join(hosts, ",")
		if err := saveBrowserSettings(dataDir, c); err != nil {
			log.Printf("[browser] could not save the allowed hosts: %v", err)
		}
	})
	c, err := readBrowserSettings(dataDir)
	if err != nil {
		return err
	}
	// A launcher's own environment setting wins over the path saved in the app.
	if c.Path != "" {
		config.BrowserPath.SetDefault(c.Path)
	}
	hostgrant.Default.Replace(splitHosts(c.PrivateHosts))
	setBrowserWindow(c.Window)
	return nil
}

func saveBrowserSettings(dataDir string, c BrowserSettings) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dataDir, ".browser-settings-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	_, err = tmp.Write(raw)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, filepath.Join(dataDir, browserSettingsFile))
}

// reapplyBrowserTools makes the running app follow new settings: the plugin is reloaded when it is registered, and
// registered now when it was left out at start because no browser was found. The window the agent opened is closed by
// the reload; the sign-in sessions are kept in the profile.
func (s *AppService) reapplyBrowserTools() {
	if s == nil || s.plugins == nil {
		return
	}
	if _, registered := s.plugins.Status("browsercontrol"); registered {
		_ = s.plugins.Reload("browsercontrol")
		return
	}
	if p, ok := browsercontrolPlugin(s.browserEnv()); ok {
		if err := s.plugins.Register(p); err == nil {
			_ = s.plugins.Start()
		}
	}
}

// GetBrowserSettings returns what is saved and what the app finds on its own, so the page can show "using Chrome at …"
// next to an empty path box.
func (s *AppService) GetBrowserSettings() map[string]any {
	cur := currentBrowserSettings()
	detected, detectedOK := browsercontrol.FindBrowser("")
	effective, effectiveOK := browsercontrol.FindBrowser(cur.Path)
	ready, state, detail := false, "", ""
	if s != nil && s.plugins != nil {
		if st, ok := s.plugins.Status("browsercontrol"); ok {
			ready, state, detail = st.State == plugin.StateRunning, string(st.State), st.Error
		}
	}
	return map[string]any{
		"success":       true,
		"path":          cur.Path,
		"private_hosts": cur.PrivateHosts,
		// Hosts the operator fixed through the environment: always allowed, shown but not editable here.
		"fixed_hosts": config.BrowserPrivateHosts.Get(),
		"window":      browserWindow(),
		"detected":    map[string]any{"path": detected, "found": detectedOK},
		"effective":   map[string]any{"path": effective, "found": effectiveOK},
		"enabled":     config.BrowserControl.On(),
		"ready":       ready,
		"state":       state,
		"detail":      detail,
	}
}

// SetBrowserSettings validates, saves and applies both values. An empty path means "look in the usual places".
func (s *AppService) SetBrowserSettings(path, privateHosts string) map[string]any {
	p, err := cleanBrowserPath(path)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error(), "field": "path"}
	}
	hosts, err := normalizeBrowserHosts(privateHosts)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error(), "field": "private_hosts"}
	}
	if s == nil || s.rt == nil {
		return map[string]any{"success": false, "error": "runtime unavailable"}
	}
	browserFileMu.Lock()
	saved, _ := readBrowserSettings(s.rt.dataDir) // keeps the other saved choices (where the page is shown)
	saved.Path, saved.PrivateHosts = p, hosts
	err = saveBrowserSettings(s.rt.dataDir, saved)
	browserFileMu.Unlock()
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	// The host list takes effect at once (the policy asks the list on every request). Only a different browser needs
	// the tools restarted.
	hostgrant.Default.Replace(splitHosts(hosts))
	if p != config.BrowserPath.Get() {
		config.BrowserPath.Set(p)
		s.reapplyBrowserTools()
	}
	return s.GetBrowserSettings()
}

// SetBrowserWindow chooses where the page is shown: "panel" (in the task page, no window of its own) or "window"
// (the browser opens as its own window). The browser is started again so the choice applies at once; the sign-in
// sessions are kept in the profile.
func (s *AppService) SetBrowserWindow(mode string) map[string]any {
	if mode != browserInPanel && mode != browserInWindow {
		return map[string]any{"success": false, "error": "mode must be panel or window"}
	}
	if s == nil || s.rt == nil {
		return map[string]any{"success": false, "error": "runtime unavailable"}
	}
	if mode == browserWindow() {
		return s.GetBrowserSettings()
	}
	browserFileMu.Lock()
	saved, _ := readBrowserSettings(s.rt.dataDir)
	saved.Window = mode
	err := saveBrowserSettings(s.rt.dataDir, saved)
	browserFileMu.Unlock()
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	setBrowserWindow(mode)
	s.reapplyBrowserTools()
	return s.GetBrowserSettings()
}
