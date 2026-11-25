package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// A scope unwinds in reverse order, exactly once. This is the property that lets a plugin add
// several things and stop them in the order they depend on each other.
func TestAScopeUnwindsInReverseOrderOnce(t *testing.T) {
	r := &Runner{}
	scope := r.NewRegistrationScope("test")
	var order []string
	scope.Add("first", func() { order = append(order, "first") })
	scope.Add("second", func() { order = append(order, "second") })
	scope.Add("third", func() { order = append(order, "third") })

	if err := scope.Dispose(); err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, ",") != "third,second,first" {
		t.Fatalf("order = %v, want reverse", order)
	}
	if err := scope.Dispose(); err != nil {
		t.Fatalf("second dispose: %v", err)
	}
	if len(order) != 3 {
		t.Fatalf("dispose ran twice: %v", order)
	}
}

// Registering after disposal runs the cleanup immediately: a late registration must not leak.
func TestALateRegistrationToADisposedScopeRunsAtOnce(t *testing.T) {
	r := &Runner{}
	scope := r.NewRegistrationScope("test")
	if err := scope.Dispose(); err != nil {
		t.Fatal(err)
	}
	ran := false
	scope.Add("late", func() { ran = true })
	if !ran {
		t.Fatal("a cleanup added after disposal did not run")
	}
}

// A panicking cleanup must not stop the others: one broken plugin does not get to keep the rest
// installed.
func TestAPanickingCleanupDoesNotStopTheOthers(t *testing.T) {
	r := &Runner{}
	scope := r.NewRegistrationScope("test")
	ran := false
	scope.Add("boom", func() { panic("bad") })
	scope.Add("fine", func() { ran = true })

	err := scope.Dispose()
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want the panicking label reported", err)
	}
	if !ran {
		t.Fatal("the later cleanup did not run after a panic")
	}
}

// The whole reason scopes exist here: when the second registration fails, the first must be gone.
// The old installer wrote that unwind by hand; this checks the scope really does it.
func TestAFailedArmorInstallLeavesNothingBehind(t *testing.T) {
	r := &Runner{}
	// A hook with the same name as armor-break's model-view hook, so the second registration is
	// rejected after the first succeeded.
	if err := r.RegisterModelViewHook(&armorViewHook{}); err != nil {
		t.Fatal(err)
	}
	scope := r.NewRegistrationScope("test")
	err := contributeArmorBreak(r, scope)
	if err == nil {
		t.Fatal("the second registration should have been rejected")
	}
	// The turn hook that succeeded first must not be left in the chain.
	for _, n := range r.TurnHooks() {
		if n == "armor_break" {
			t.Fatalf("a failed install left the turn hook behind: %v", r.TurnHooks())
		}
	}
	if got := scope.Len(); got != 0 {
		t.Fatalf("scope still holds %d cleanups after a failed install", got)
	}
}

// Scoped registration returns a disposer that actually removes the thing, and works when called
// twice.
func TestScopedRegistrationReturnsAWorkingDisposer(t *testing.T) {
	r := &Runner{}
	scope := r.NewRegistrationScope("test")
	dispose, err := r.RegisterTurnHookScoped(recordingHook{name: "h", order: 1}, scope)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.TurnHooks()) != 1 {
		t.Fatalf("hook not registered: %v", r.TurnHooks())
	}
	dispose()
	if len(r.TurnHooks()) != 0 {
		t.Fatalf("disposer left the hook: %v", r.TurnHooks())
	}
	dispose() // twice must be a no-op

	// Disposing the scope before the returned disposer is also fine.
	dispose2, err := r.RegisterModelViewHookScoped(&armorViewHook{}, scope)
	if err != nil {
		t.Fatal(err)
	}
	if err := scope.Dispose(); err != nil {
		t.Fatal(err)
	}
	if len(r.ModelViewHooks()) != 0 {
		t.Fatalf("scope dispose left the hook: %v", r.ModelViewHooks())
	}
	dispose2()
}

// A scope with no name still works; the name is only a label.
func TestAnUnnamedScopeStillUnwinds(t *testing.T) {
	r := &Runner{}
	scope := r.NewRegistrationScope("   ")
	ran := false
	scope.Add("x", func() { ran = true })
	if err := scope.Dispose(); err != nil {
		t.Fatal(err)
	}
	if !ran {
		t.Fatal("unnamed scope did not unwind")
	}
}

// The built-in install must also go through a scope, so the dump can say where the hooks came
// from.
func TestTheBuiltinInstallIsTrackedAsAScope(t *testing.T) {
	r := &Runner{}
	if _, err := r.applyTurnHooks(context.Background(), TurnInput{Res: &RunResult{Content: "x"}}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range Scopes() {
		if s.Name == "builtin:armor-break" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the built-in install is not visible as a scope: %v", Scopes())
	}
}

var _ = errors.New
