package browsercontrol

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// ErrProfileHeld means a browser that cannot be controlled still holds the
// profile directory, typically an ordinary window a person has open on it.
var ErrProfileHeld = errors.New("the browser profile is held by a window that cannot be closed from here")

// Indirections so the release logic can be exercised without a real browser.
var (
	profileInUse    = osProfileInUse
	killProcessTree = osKillProcessTree
	releaseGrace    = 8 * time.Second
	killGrace       = 3 * time.Second
)

// ProfileInUse reports whether a running browser holds the profile directory.
func ProfileInUse(profile string) bool { return profileInUse(profile) }

// ReleaseProfile makes sure no browser holds the profile directory. A browser
// that exposes a debug address (the headless one a previous run left behind) is
// asked to quit and, if it does not, its process tree is ended; one that does
// not (a window opened for signing in) is left alone and reported as
// ErrProfileHeld, because closing someone's open window is not ours to do.
func ReleaseProfile(ctx context.Context, profile string) error {
	if !profileInUse(profile) {
		forgetActivePort(profile)
		return nil
	}
	pid := 0
	controlled := false
	if ws, ok := readActivePort(profile); ok {
		dctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		conn, err := dialCDP(dctx, ws)
		cancel()
		if err == nil {
			controlled = true
			pid = browserProcessID(ctx, conn)
			cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			_ = conn.call(cctx, "", "Browser.close", nil, nil)
			cancel()
			conn.close()
		}
	}
	if !controlled {
		return ErrProfileHeld
	}
	if waitProfileFree(ctx, profile, releaseGrace) {
		forgetActivePort(profile)
		return nil
	}
	if pid > 0 {
		killProcessTree(pid)
		if waitProfileFree(ctx, profile, killGrace) {
			forgetActivePort(profile)
			return nil
		}
	}
	return ErrProfileHeld
}

// browserProcessID asks a debuggable browser for the id of its main process.
func browserProcessID(ctx context.Context, conn *cdpConn) int {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var info struct {
		ProcessInfo []struct {
			Type string `json:"type"`
			ID   int    `json:"id"`
		} `json:"processInfo"`
	}
	if err := conn.call(cctx, "", "SystemInfo.getProcessInfo", nil, &info); err != nil {
		return 0
	}
	for _, p := range info.ProcessInfo {
		if p.Type == "browser" {
			return p.ID
		}
	}
	return 0
}

func waitProfileFree(ctx context.Context, profile string, limit time.Duration) bool {
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		if !profileInUse(profile) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-deadline.C:
			return !profileInUse(profile)
		case <-tick.C:
		}
	}
}

func forgetActivePort(profile string) {
	_ = os.Remove(filepath.Join(profile, "DevToolsActivePort"))
}
