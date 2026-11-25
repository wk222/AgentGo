package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// recordingHook appends what it ran and returns whatever the test scripted.
type recordingHook struct {
	name  string
	order int
	trace *[]string
	// after returns the result to carry on with; nil means "unchanged".
	after func(in TurnInput) (*RunResult, error)
}

func (h recordingHook) Name() string { return h.name }
func (h recordingHook) Order() int   { return h.order }
func (h recordingHook) AfterTurn(_ context.Context, in TurnInput) (*RunResult, error) {
	if h.trace != nil {
		*h.trace = append(*h.trace, h.name)
	}
	if h.after != nil {
		return h.after(in)
	}
	return in.Res, nil
}

// The chain is a sequence, and the order is the whole point: a repair that completes a
// truncated answer has to run before a policy that judges whether to continue.
func TestTurnHooksRunInOrderNotRegistrationOrder(t *testing.T) {
	r := &Runner{}
	var trace []string
	for _, h := range []recordingHook{
		{name: "late", order: turnHookOrderContinue, trace: &trace},
		{name: "early", order: turnHookOrderRepair, trace: &trace},
	} {
		if err := r.RegisterTurnHook(h); err != nil {
			t.Fatal(err)
		}
	}
	if got := r.TurnHooks(); len(got) != 2 || got[0] != "early" || got[1] != "late" {
		t.Fatalf("chain = %v, want early before late", got)
	}
	if _, err := r.applyTurnHooks(context.Background(), TurnInput{Res: &RunResult{}}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(trace, ",") != "early,late" {
		t.Fatalf("run order = %v", trace)
	}
}

// Two hooks with one name would make the chain order ambiguous.
func TestRegisteringTheSameTurnHookTwiceIsRejected(t *testing.T) {
	r := &Runner{}
	if err := r.RegisterTurnHook(recordingHook{name: "dup", order: 1}); err != nil {
		t.Fatal(err)
	}
	if err := r.RegisterTurnHook(recordingHook{name: "dup", order: 2}); err == nil {
		t.Fatal("a duplicate name was accepted")
	}
	if err := r.RegisterTurnHook(nil); err == nil {
		t.Fatal("a nil hook was accepted")
	}
	if err := r.RegisterTurnHook(recordingHook{name: "  ", order: 1}); err == nil {
		t.Fatal("a blank name was accepted")
	}
}

// A pending decision is where the turn stopped on purpose. Nothing may continue past it, so
// the chain is skipped entirely rather than each hook re-checking.
func TestTurnHooksAreSkippedWhileADecisionIsPending(t *testing.T) {
	r := &Runner{}
	ran := false
	if err := r.RegisterTurnHook(recordingHook{name: "h", order: 1, after: func(TurnInput) (*RunResult, error) {
		ran = true
		return nil, nil
	}}); err != nil {
		t.Fatal(err)
	}
	res := &RunResult{Content: "x", PendingApproval: &PendingApproval{ApprovalID: "a1"}}
	out, err := r.applyTurnHooks(context.Background(), TurnInput{Res: res})
	if err != nil {
		t.Fatal(err)
	}
	if ran {
		t.Error("a hook ran while a decision was pending")
	}
	if out != res || out.PendingApproval.ApprovalID != "a1" {
		t.Errorf("result changed: %+v", out)
	}
}

// A hook that fails must stop the chain: a continuation is either safe to run or it is not,
// and carrying on would merge results the person cannot reason about.
func TestAFailingTurnHookStopsTheChainAndNamesItself(t *testing.T) {
	r := &Runner{}
	second := false
	if err := r.RegisterTurnHook(recordingHook{name: "boom", order: 1, after: func(TurnInput) (*RunResult, error) {
		return nil, errors.New("kaboom")
	}}); err != nil {
		t.Fatal(err)
	}
	if err := r.RegisterTurnHook(recordingHook{name: "after", order: 2, after: func(TurnInput) (*RunResult, error) {
		second = true
		return nil, nil
	}}); err != nil {
		t.Fatal(err)
	}
	_, err := r.applyTurnHooks(context.Background(), TurnInput{Res: &RunResult{}})
	if err == nil || !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "kaboom") {
		t.Fatalf("err = %v, want it to name the hook and the cause", err)
	}
	if second {
		t.Error("the chain continued after a hook failed")
	}
}

// A hook returning nil means "I changed nothing"; the chain must keep the previous result
// rather than replacing it with nil.
func TestANilResultFromAHookKeepsThePreviousOne(t *testing.T) {
	r := &Runner{}
	want := &RunResult{Content: "kept"}
	if err := r.RegisterTurnHook(recordingHook{name: "noop", order: 1, after: func(TurnInput) (*RunResult, error) {
		return nil, nil
	}}); err != nil {
		t.Fatal(err)
	}
	out, err := r.applyTurnHooks(context.Background(), TurnInput{Res: want})
	if err != nil {
		t.Fatal(err)
	}
	if out != want {
		t.Fatalf("out = %+v, want the input result unchanged", out)
	}
}

// The continuation a hook gets must reach the turn it was given, so a hook never has to
// invent the session or the model settings.
func TestAHookReceivesItsContinuationWiring(t *testing.T) {
	r := &Runner{}
	var gotCfg LLMSettings
	var gotSession, gotPrompt string
	if err := r.RegisterTurnHook(recordingHook{name: "c", order: 1, after: func(in TurnInput) (*RunResult, error) {
		gotCfg, gotSession = in.Cfg, in.SessionID
		if in.Continue == nil {
			t.Error("Continue was nil")
			return in.Res, nil
		}
		_, err := in.Continue(context.Background(), "do it")
		return in.Res, err
	}}); err != nil {
		t.Fatal(err)
	}
	cfg := LLMSettings{Model: "m1"}
	_, err := r.applyTurnHooks(context.Background(), TurnInput{
		Cfg: cfg, SessionID: "s1", Res: &RunResult{},
		Continue: func(_ context.Context, prompt string) (*RunResult, error) {
			gotPrompt = prompt
			return &RunResult{Content: "continued"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotCfg.Model != "m1" || gotSession != "s1" || gotPrompt != "do it" {
		t.Fatalf("cfg=%q session=%q prompt=%q", gotCfg.Model, gotSession, gotPrompt)
	}
}

// A runner built as a struct literal (every test rig does this) must still get the hooks that ship
// with the runtime. Losing them is silent: the turn just ends.
func TestAStructLiteralRunnerStillGetsTheBuiltinHooks(t *testing.T) {
	r := &Runner{}
	if _, err := r.applyTurnHooks(context.Background(), TurnInput{Res: &RunResult{Content: "plain"}}); err != nil {
		t.Fatal(err)
	}
	var turn, view bool
	for _, n := range r.TurnHooks() {
		turn = turn || n == "armor_break"
	}
	for _, n := range r.ModelViewHooks() {
		view = view || n == "armor_break"
	}
	// Both or neither: a turn hook without its model-view hook would continue past a refusal
	// nothing replaces.
	if turn != view {
		t.Fatalf("armor-break half-installed: turn=%v modelView=%v", turn, view)
	}
	if !turn {
		t.Fatalf("armor_break missing from %v; a rig-built runner would silently lose it", r.TurnHooks())
	}
}

// The hooks are installed once but the profile can change afterwards. If installation were decided
// by the starting profile, switching to reverse mid-session would leave armor-break silently
// absent — the worst outcome, because the person turned it on and nothing said it did not apply.
func TestArmorBreakStillAppliesAfterSwitchingToTheReverseProfile(t *testing.T) {
	r := &Runner{}
	// Force installation while the profile is ordinary.
	if _, err := r.applyTurnHooks(context.Background(), TurnInput{Res: &RunResult{Content: "x"}}); err != nil {
		t.Fatal(err)
	}
	r.SetSessionMode(SessionMode{Profile: ModeReverse, Canvas: CanvasBalanced})
	if !ArmorBreakActiveFor(r.SessionMode().Profile) {
		t.Fatal("the reverse profile should enable armor-break")
	}
	// The hook is present, and the per-turn gate is what decides. Presence is what this checks:
	// the decision itself is covered by the armor tests.
	found := false
	for _, n := range r.TurnHooks() {
		found = found || n == "armor_break"
	}
	if !found {
		t.Fatal("the hook disappeared after a profile change")
	}
}

// Two runners must not share a chain: a hook holds the runner it continues, so sharing would
// hand one runner's hook to another.
func TestEachRunnerHasItsOwnChain(t *testing.T) {
	a, b := &Runner{}, &Runner{}
	if err := a.RegisterTurnHook(recordingHook{name: "only-a", order: 1}); err != nil {
		t.Fatal(err)
	}
	for _, n := range b.TurnHooks() {
		if n == "only-a" {
			t.Fatal("a hook registered on one runner appeared on another")
		}
	}
	if !a.UnregisterTurnHook("only-a") {
		t.Fatal("unregister should report that it removed something")
	}
	if a.UnregisterTurnHook("only-a") {
		t.Fatal("second unregister must report nothing removed")
	}
}
