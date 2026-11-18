package bridge

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"sync"
	"time"

	"agentgo/internal/browsercontrol"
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
