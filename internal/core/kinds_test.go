package core

import (
	"context"
	"strings"
	"testing"

	"agentgo/internal/agent"
	"agentgo/internal/governance"
)

// fakeResumer is one contributed kind, with the answer it gives about checkpoints.
type fakeResumer struct {
	kind        string
	needsCP     bool
	resumed     int
	lastSession string
}

func (f *fakeResumer) Kind() string          { return f.kind }
func (f *fakeResumer) NeedsCheckpoint() bool { return f.needsCP }
func (f *fakeResumer) Resume(_ context.Context, pr PendingRun, _ *governance.ResumePayload) (*agent.RunResult, error) {
	f.resumed++
	f.lastSession = pr.SessionID
	return &agent.RunResult{Content: "resumed:" + pr.SessionID}, nil
}

// cleanKinds removes a kind after a test so one test cannot make another pass.
func cleanKinds(t *testing.T, kinds ...string) {
	t.Helper()
	t.Cleanup(func() {
		for _, k := range kinds {
			UnregisterResumer(k)
		}
	})
}

func TestAResumerIsFoundByItsKind(t *testing.T) {
	const kind = "test_kind_found"
	cleanKinds(t, kind)
	r := &fakeResumer{kind: kind}
	if err := RegisterResumer(r); err != nil {
		t.Fatal(err)
	}
	got, ok := ResumerFor(kind)
	if !ok || got.Kind() != kind {
		t.Fatalf("ResumerFor(%q) = %v, %v", kind, got, ok)
	}

	res, err := got.Resume(context.Background(), PendingRun{SessionID: "s1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "resumed:s1" || r.resumed != 1 {
		t.Fatalf("resume = %q, calls = %d", res.Content, r.resumed)
	}
}

// Two implementations of one kind means one never runs, and which one wins would depend
// on registration order. That is a bug to report, not a preference to honour.
func TestRegisteringOneKindTwiceIsRejected(t *testing.T) {
	const kind = "test_kind_dup"
	cleanKinds(t, kind)
	if err := RegisterResumer(&fakeResumer{kind: kind}); err != nil {
		t.Fatal(err)
	}
	second := &fakeResumer{kind: kind}
	err := RegisterResumer(second)
	if err == nil || !strings.Contains(err.Error(), "already registered") {
		t.Fatalf("second registration: %v", err)
	}
	if second.resumed != 0 {
		t.Fatal("the rejected resumer must never run")
	}
}

// The empty kind is desktop chat. A plugin registering it would take over every ordinary
// resume, which is never what it means to do.
func TestTheEmptyKindCannotBeContributed(t *testing.T) {
	if err := RegisterResumer(&fakeResumer{kind: ""}); err == nil {
		t.Fatal("an empty kind must be rejected")
	}
	if _, ok := ResumerFor(""); ok {
		t.Fatal("nothing may be registered for the empty kind")
	}
}

// An unknown kind must be treated as needing a checkpoint. Otherwise a pause nobody
// handles would look resumable, and recovery would start a fresh run: the tool runs again
// without the conversation that asked for it.
func TestAnUnknownKindIsAssumedToNeedACheckpoint(t *testing.T) {
	if !NeedsCheckpointFor("never-registered-kind") {
		t.Fatal("an unknown kind must be the conservative answer")
	}
	if !NeedsCheckpointFor("") {
		t.Fatal("desktop chat needs its checkpoint")
	}
}

func TestNeedsCheckpointFollowsTheRegistration(t *testing.T) {
	const fresh, kept = "test_kind_fresh", "test_kind_kept"
	cleanKinds(t, fresh, kept)
	if err := RegisterResumer(&fakeResumer{kind: fresh, needsCP: false}); err != nil {
		t.Fatal(err)
	}
	if err := RegisterResumer(&fakeResumer{kind: kept, needsCP: true}); err != nil {
		t.Fatal(err)
	}
	if NeedsCheckpointFor(fresh) {
		t.Error("a kind that starts a fresh run must not require a checkpoint")
	}
	if !NeedsCheckpointFor(kept) {
		t.Error("a kind that resumes a paused call does require one")
	}
}

// A stopped plugin's kind must stop being resumable; otherwise a pending run would point
// at a handler that is gone, and the failure would surface only when a person clicks.
func TestUnregisterRemovesTheKind(t *testing.T) {
	const kind = "test_kind_unreg"
	cleanKinds(t, kind)
	if err := RegisterResumer(&fakeResumer{kind: kind, needsCP: false}); err != nil {
		t.Fatal(err)
	}
	if !UnregisterResumer(kind) {
		t.Fatal("unregister should report that it removed something")
	}
	if _, ok := ResumerFor(kind); ok {
		t.Fatal("kind still resolvable after unregister")
	}
	if !NeedsCheckpointFor(kind) {
		t.Fatal("after removal an unknown kind must fall back to the conservative answer")
	}
	if UnregisterResumer(kind) {
		t.Fatal("second unregister must report nothing removed")
	}
	if UnregisterResumer("") {
		t.Fatal("the empty kind must never be removable")
	}
}

// A nil resumer is a programming error at registration, not a crash later.
func TestNilResumerIsRejected(t *testing.T) {
	if err := RegisterResumer(nil); err == nil {
		t.Fatal("nil resumer accepted")
	}
}

func TestRegisteredKindsListsContributionsOnly(t *testing.T) {
	const kind = "test_kind_list"
	cleanKinds(t, kind)
	if err := RegisterResumer(&fakeResumer{kind: kind}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, k := range RegisteredKinds() {
		if k == kind {
			found = true
		}
		if k == "" {
			t.Error("the empty kind is not a contribution and must not be listed")
		}
	}
	if !found {
		t.Fatalf("registered kind missing from %v", RegisteredKinds())
	}
}
