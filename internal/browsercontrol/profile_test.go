package browsercontrol

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// heldProfile stubs the operating-system side of a profile: whether a browser
// holds it, and what is done to end it.
type heldProfile struct {
	held   atomic.Bool
	killed atomic.Int32
}

func stubProfile(t *testing.T, endsOnKill bool) *heldProfile {
	t.Helper()
	h := &heldProfile{}
	h.held.Store(true)
	oldUse, oldKill, oldRelease, oldKillGrace := profileInUse, killProcessTree, releaseGrace, killGrace
	profileInUse = func(string) bool { return h.held.Load() }
	killProcessTree = func(pid int) {
		h.killed.Store(int32(pid))
		if endsOnKill {
			h.held.Store(false)
		}
	}
	releaseGrace, killGrace = 300*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() {
		profileInUse, killProcessTree, releaseGrace, killGrace = oldUse, oldKill, oldRelease, oldKillGrace
	})
	return h
}

// advertise writes the DevToolsActivePort file a running browser leaves.
func advertise(t *testing.T, profile string, f *fakeBrowser) {
	t.Helper()
	port := f.srv.Listener.Addr().(*net.TCPAddr).Port
	body := fmt.Sprintf("%d\n/devtools/browser/test\n", port)
	if err := os.WriteFile(filepath.Join(profile, "DevToolsActivePort"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func debuggableBrowser(t *testing.T, onClose func(), obeys bool, h *heldProfile) *fakeBrowser {
	var mu sync.Mutex
	return newFakeBrowser(t, func(m cdpMsg, reply func(any, string), _ func(string, string, any)) {
		mu.Lock()
		defer mu.Unlock()
		switch m.Method {
		case "SystemInfo.getProcessInfo":
			reply(map[string]any{"processInfo": []map[string]any{{"type": "gpu", "id": 1}, {"type": "browser", "id": 4242}}}, "")
		case "Browser.close":
			onClose()
			if obeys {
				h.held.Store(false)
			}
			reply(map[string]any{}, "")
		default:
			reply(map[string]any{}, "")
		}
	})
}

func TestReleaseOfAFreeProfileOnlyClearsTheStaleDebugAddress(t *testing.T) {
	h := stubProfile(t, true)
	h.held.Store(false)
	profile := t.TempDir()
	stale := filepath.Join(profile, "DevToolsActivePort")
	if err := os.WriteFile(stale, []byte("1\n/devtools/browser/x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReleaseProfile(context.Background(), profile); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) || h.killed.Load() != 0 {
		t.Fatalf("stale address kept=%v killed=%d", err == nil, h.killed.Load())
	}
}

func TestLeftoverHeadlessBrowserIsAskedToQuit(t *testing.T) {
	h := stubProfile(t, true)
	closed := atomic.Bool{}
	f := debuggableBrowser(t, func() { closed.Store(true) }, true, h)
	profile := t.TempDir()
	advertise(t, profile, f)
	if err := ReleaseProfile(context.Background(), profile); err != nil {
		t.Fatal(err)
	}
	if !closed.Load() || h.killed.Load() != 0 {
		t.Fatalf("closed=%v killed=%d: a browser that quits on request must not be killed", closed.Load(), h.killed.Load())
	}
}

func TestLeftoverBrowserThatIgnoresTheRequestIsKilledByItsProcessID(t *testing.T) {
	h := stubProfile(t, true)
	f := debuggableBrowser(t, func() {}, false, h)
	profile := t.TempDir()
	advertise(t, profile, f)
	if err := ReleaseProfile(context.Background(), profile); err != nil {
		t.Fatal(err)
	}
	if h.killed.Load() != 4242 {
		t.Fatalf("killed %d, want the browser process 4242", h.killed.Load())
	}
}

func TestAnUnkillableBrowserIsReportedNotIgnored(t *testing.T) {
	h := stubProfile(t, false)
	f := debuggableBrowser(t, func() {}, false, h)
	profile := t.TempDir()
	advertise(t, profile, f)
	if err := ReleaseProfile(context.Background(), profile); !errors.Is(err, ErrProfileHeld) {
		t.Fatalf("got %v", err)
	}
}

func TestAnOpenSignInWindowIsLeftAlone(t *testing.T) {
	h := stubProfile(t, true)
	profile := t.TempDir() // held, but no debug address: an ordinary window
	if err := ReleaseProfile(context.Background(), profile); !errors.Is(err, ErrProfileHeld) {
		t.Fatalf("got %v", err)
	}
	if h.killed.Load() != 0 || !h.held.Load() {
		t.Fatal("a window the user opened must not be closed")
	}
	// A debug address left by a browser that is gone does not make it controllable.
	if err := os.WriteFile(filepath.Join(profile, "DevToolsActivePort"), []byte("1\n/devtools/browser/x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReleaseProfile(context.Background(), profile); !errors.Is(err, ErrProfileHeld) || h.killed.Load() != 0 {
		t.Fatalf("got %v, killed %d", err, h.killed.Load())
	}
}
