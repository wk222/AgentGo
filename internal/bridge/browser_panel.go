package bridge

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"net"
	"strings"
	"sync"
	"time"

	"agentgo/internal/browsercontrol"
	"agentgo/internal/hostgrant"
)

// The browser the agent is driving, for the panel that lets the person watch it. Set by the plugin while it runs.
var liveBrowser struct {
	sync.Mutex
	c *browsercontrol.Controller
}

func setLiveBrowser(c *browsercontrol.Controller) {
	liveBrowser.Lock()
	liveBrowser.c = c
	liveBrowser.Unlock()
}

// clearLiveBrowser forgets c, unless a newer controller already took its place (a reload starts the new one first).
func clearLiveBrowser(c *browsercontrol.Controller) {
	liveBrowser.Lock()
	if liveBrowser.c == c {
		liveBrowser.c = nil
	}
	liveBrowser.Unlock()
}

// SendBrowserInput passes what the person did on the picture in the "浏览器" tab to the page: kind is click,
// dblclick, wheel, text or key; x and y are where on the picture (fractions 0..1); deltaY is the wheel amount in
// pixels; text is what was typed or the key name. The person signs in to their systems this way.
func (s *AppService) SendBrowserInput(kind string, x, y, deltaY float64, text string) map[string]any {
	liveBrowser.Lock()
	c := liveBrowser.c
	liveBrowser.Unlock()
	if c == nil {
		return map[string]any{"success": false, "error": "没有可用的浏览器"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if err := c.Interact(ctx, browsercontrol.Input{Kind: kind, X: x, Y: y, DeltaY: deltaY, Text: text}); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true}
}

// SetBrowserViewport tells the browser how large the "浏览器" tab's picture is (CSS pixels), so the page is laid
// out at that size and shown 1:1 instead of a wider page shrunk into the column. Ignored when the browser has a
// window of its own.
func (s *AppService) SetBrowserViewport(width, height int) map[string]any {
	liveBrowser.Lock()
	c := liveBrowser.c
	liveBrowser.Unlock()
	if c == nil {
		return map[string]any{"success": true}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := c.SetViewport(ctx, width, height); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true}
}

// OpenBrowserPage opens an address the person typed in the "浏览器" tab, so they can open a page themselves and then
// ask the agent about it (the agent works on the page that is open). Typing the address is their own consent: a
// private-network host is remembered like one they approved on the agent's request. Anything else the policy
// refuses (file:, embedded credentials, an unresolvable name) stays refused and the reason is returned.
func (s *AppService) OpenBrowserPage(address string) map[string]any {
	liveBrowser.Lock()
	c := liveBrowser.c
	liveBrowser.Unlock()
	if c == nil {
		return map[string]any{"success": false, "error": "没有可用的浏览器"}
	}
	candidates := addressCandidates(address)
	if len(candidates) == 0 {
		return map[string]any{"success": false, "error": "请输入网址"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var lastErr error
	for _, raw := range candidates {
		if host, needs := hostgrant.Default.NeedsGrant(ctx, raw); needs {
			hostgrant.Default.Grant(host)
		}
		out, err := c.Open(ctx, raw)
		if err == nil {
			return map[string]any{"success": true, "url": out.URL, "title": out.Title}
		}
		lastErr = err
	}
	return map[string]any{"success": false, "error": lastErr.Error()}
}

// addressCandidates turns what the person typed into the addresses to try, in order. With a scheme it is used as it
// is. Without one, an IP address, a host with a port or a single-word name is most likely on the company network and
// tries http first; a name with dots tries https first. The first one that loads wins.
func addressCandidates(typed string) []string {
	t := strings.TrimSpace(typed)
	if t == "" || strings.ContainsAny(t, " \t\r\n") {
		return nil
	}
	if strings.Contains(t, "://") {
		return []string{t}
	}
	hostPart := t
	if i := strings.IndexAny(hostPart, "/?#"); i >= 0 {
		hostPart = hostPart[:i]
	}
	_, _, hasPort := strings.Cut(hostPart, ":")
	name := strings.TrimSuffix(strings.ToLower(hostPart), ".")
	plain := hasPort || !strings.Contains(name, ".") || net.ParseIP(name) != nil
	if plain {
		return []string{"http://" + t, "https://" + t}
	}
	return []string{"https://" + t, "http://" + t}
}

// GetBrowserFrame returns a picture of the page the agent has open, for the task page's "浏览器" tab. The tab asks
// every second or so; `lastKey` is the key of the picture it already shows, and when the page has not changed the
// reply leaves the picture out. It only looks at the page: it never opens a browser.
func (s *AppService) GetBrowserFrame(lastKey string) map[string]any {
	liveBrowser.Lock()
	c := liveBrowser.c
	liveBrowser.Unlock()
	if c == nil {
		return map[string]any{"success": true, "available": false, "running": false}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	f, err := c.Frame(ctx)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	out := map[string]any{"success": true, "available": true, "running": f.Running, "url": f.URL, "title": f.Title}
	if u := strings.TrimSpace(f.URL); u != "" {
		st := s.rt.ProactiveSettings()
		if st.Enabled && !st.IsPaused(storeNow()) {
			s.rt.world().ApplyBrowserPage(f.Title, u, storeNow())
		}
	}
	if len(f.JPEG) == 0 {
		return out
	}
	sum := sha1.Sum(f.JPEG)
	key := hex.EncodeToString(sum[:8])
	out["key"] = key
	if key == lastKey {
		out["unchanged"] = true
		return out
	}
	out["image"] = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(f.JPEG)
	return out
}
