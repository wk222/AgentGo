package browsercontrol

// The size of the page the browser lays out. The task page shows the browser as a picture in a column; when the
// browser renders at the size of that column the picture is shown 1:1 and readable, instead of a wider page shrunk
// to fit. Only a browser without a window of its own is resized: a visible window keeps the size the person gave it.

import (
	"context"
	"time"
)

const (
	minViewW, maxViewW = 480, 2400
	minViewH, maxViewH = 360, 1600
)

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// SetViewport makes every page lay out at width x height (CSS pixels), now and for pages opened later.
func (c *Controller) SetViewport(ctx context.Context, width, height int) error {
	if !c.cfg.Headless {
		return nil
	}
	w, h := clampInt(width, minViewW, maxViewW), clampInt(height, minViewH, maxViewH)
	c.mu.Lock()
	same := c.viewW == w && c.viewH == h
	c.viewW, c.viewH = w, h
	conn := c.conn
	var sessions []string
	for s, t := range c.tabs {
		t.mu.Lock()
		gone := t.gone
		t.mu.Unlock()
		if !gone {
			sessions = append(sessions, s)
		}
	}
	c.mu.Unlock()
	if same || conn == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var last error
	for _, s := range sessions {
		if err := c.applyViewport(ctx, conn, s); err != nil {
			last = err
		}
	}
	return last
}

// applyViewport sets the remembered size on one page; it does nothing until a size has been chosen.
func (c *Controller) applyViewport(ctx context.Context, conn *cdpConn, session string) error {
	c.mu.Lock()
	w, h := c.viewW, c.viewH
	c.mu.Unlock()
	if w == 0 || h == 0 {
		return nil
	}
	return conn.call(ctx, session, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width": w, "height": h, "deviceScaleFactor": 1, "mobile": false,
	}, nil)
}
