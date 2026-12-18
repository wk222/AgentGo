package geminiweb

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"agentgo/internal/browsercontrol"
)

// releaseSpy records the profiles the browser asked to have freed.
type releaseSpy struct {
	profiles []string
	err      error
}

func (r *releaseSpy) release(_ context.Context, profile string) error {
	r.profiles = append(r.profiles, profile)
	return r.err
}

func newSpiedBrowser(t *testing.T, err error) (*browser, *releaseSpy) {
	spy := &releaseSpy{err: err}
	// A browser path that does not exist keeps every test from launching a real one.
	return &browser{dir: t.TempDir(), path: filepath.Join(t.TempDir(), "no-such-browser"), release: spy.release}, spy
}

func TestLoginFirstFreesTheProfileFromALeftoverBrowser(t *testing.T) {
	b, spy := newSpiedBrowser(t, nil)
	err := b.launchLogin(context.Background())
	if len(spy.profiles) != 1 || spy.profiles[0] != filepath.Join(b.dir, "browser-profile") {
		t.Fatalf("released %v", spy.profiles)
	}
	// The release came first and succeeded, so the launch step itself was reached.
	if err == nil || !strings.Contains(err.Error(), "未找到") {
		t.Fatalf("expected the launch step to be reached, got %v", err)
	}
}

func TestClickingLoginWhileTheWindowIsOpenSaysSoInsteadOfStartingAnother(t *testing.T) {
	b, spy := newSpiedBrowser(t, browsercontrol.ErrProfileHeld)
	err := b.launchLogin(context.Background())
	if !errors.Is(err, errLoginWindowOpen) || !strings.Contains(err.Error(), "已经打开") {
		t.Fatalf("got %v", err)
	}
	if len(spy.profiles) != 1 {
		t.Fatalf("released %d times", len(spy.profiles))
	}
}

func TestLoginReportsAProfileThatCannotBeFreed(t *testing.T) {
	b, _ := newSpiedBrowser(t, errors.New("access denied"))
	err := b.launchLogin(context.Background())
	if err == nil || errors.Is(err, errLoginWindowOpen) || !strings.Contains(err.Error(), "access denied") {
		t.Fatalf("a failure to free the profile must be shown as such: %v", err)
	}
}

func TestClosingTheBrowserAlsoFreesALeftoverOne(t *testing.T) {
	// Logging out and disabling the extension both end in close.
	b, spy := newSpiedBrowser(t, browsercontrol.ErrProfileHeld)
	b.close() // an open sign-in window is left alone and is not an error here
	if len(spy.profiles) != 1 || spy.profiles[0] != filepath.Join(b.dir, "browser-profile") {
		t.Fatalf("released %v", spy.profiles)
	}
}
