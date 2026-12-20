package agent

import (
	"context"
	"slices"
	"testing"

	"agentgo/internal/tools"
)

// A run can be told to go without tools its profile would allow. The tools must disappear from every way a model
// reaches a tool: the first-turn list, tool_search's catalogue, the code-mode host and the unknown-tool fallback.
func TestDeniedToolsAreHiddenFromEveryWayToReachATool(t *testing.T) {
	t.Setenv("AGENTGO_EAGER_TOOLS", "")
	reg := tools.NewRegistry()
	defer tools.Declare(tools.Spec{Name: "zz_shell", Source: "zz-pack", Static: true, Mutating: true})()
	defer tools.Declare(tools.Spec{Name: "zz_reader", Source: "zz-pack", Static: true})()
	defer tools.Declare(tools.Spec{Name: "zz_late_runner", Source: "zz-pack", Deferred: true, Mutating: true})()
	for _, n := range []string{"zz_shell", "zz_reader", "zz_late_runner"} {
		reg.AddTool(deferredTestTool(t, n))
	}
	for _, p := range []ModeProfile{ModeAssistant, ModeAdmin, ModeReverse, ModeAppMatrix} {
		plain := SessionMode{Profile: p, Canvas: CanvasBalanced}
		if got := namesOf(t, RegistryToolsForMode(reg, plain)); !got["zz_shell"] || !got["zz_reader"] {
			t.Fatalf("%s: the undenied mode lost a tool, the test proves nothing: %v", p, got)
		}
		sm := plain.WithDenied("zz_shell", "ZZ_late_runner")
		if got := namesOf(t, RegistryToolsForMode(reg, sm)); got["zz_shell"] || !got["zz_reader"] {
			t.Errorf("%s: first-turn tools after denying zz_shell: %v", p, got)
		}
		if got := namesOf(t, RegistryToolsWithoutSearch(reg, sm)); got["zz_shell"] || got["zz_late_runner"] || !got["zz_reader"] {
			t.Errorf("%s: tools of an agent without tool_search: %v", p, got)
		}
		if got := namesOf(t, RegistryDynamicToolsForMode(reg, sm)); got["zz_late_runner"] {
			t.Errorf("%s: tool_search can still surface a denied tool: %v", p, got)
		}
		if got := namesOf(t, toolsCallableInMode(reg, sm)); got["zz_shell"] || got["zz_late_runner"] || !got["zz_reader"] {
			t.Errorf("%s: the unknown-tool fallback could still run a denied tool: %v", p, got)
		}
		if sm.AllowsDynamicTool("zz_late_runner") || sm.toolAccessIn(true, reg.Declarations()).reachable("zz_shell") {
			t.Errorf("%s: a denied tool is reachable", p)
		}
		if !sm.Denies("zz_shell") || sm.Denies("zz_reader") {
			t.Errorf("%s: Denies answers wrongly", p)
		}
	}
	// the denied list survives Normalized (every WithSessionMode goes through it) and keeps the mode comparable
	sm := DefaultSessionMode().WithDenied("b_tool", "a_tool", "A_TOOL")
	if sm.Normalized().Deny != "a_tool,b_tool" || sm.Normalized() != sm {
		t.Errorf("Deny after Normalized: %q", sm.Normalized().Deny)
	}
}

// The runner binds the mode per run from the context: a denial placed on the context must reach it, whether the
// mode came from the context itself or from the session's stored one, and must still be there after the mode is
// bound and read back (everything after the bind reads SessionModeFromContext).
func TestADenialOnTheContextReachesTheBoundSessionMode(t *testing.T) {
	r := &Runner{}
	ctx := WithDeniedTools(context.Background(), "execute_bash")
	ctx = WithDeniedTools(ctx, "git_push")
	for name, base := range map[string]context.Context{
		"mode on the context": WithSessionMode(ctx, SessionMode{Profile: ModeAdmin, Canvas: CanvasDeep}),
	} {
		got := SessionModeFromContext(WithSessionMode(base, r.modeForRun(base, "")))
		if !got.Denies("execute_bash") || !got.Denies("git_push") || got.Profile != ModeAdmin {
			t.Errorf("%s: bound mode %+v", name, got)
		}
	}
	if names := deniedToolsFromContext(ctx); !slices.Equal(names, []string{"execute_bash", "git_push"}) {
		t.Errorf("denials on the context: %v", names)
	}
	if got := WithDeniedTools(context.Background()); deniedToolsFromContext(got) != nil {
		t.Error("an empty denial must change nothing")
	}
}

// A registry whose tools were never declared static (a bare one) makes the mode's static list empty, and the
// first-turn list then falls back to every registered tool; the denial must hold there too.
func TestDenialHoldsOnTheBareRegistryFallback(t *testing.T) {
	reg := tools.NewRegistry()
	reg.AddTool(deferredTestTool(t, "zz_bare_shell"))
	reg.AddTool(deferredTestTool(t, "zz_bare_reader"))
	sm := DefaultSessionMode()
	if got := namesOf(t, RegistryToolsForMode(reg, sm)); !got["zz_bare_shell"] || !got["zz_bare_reader"] {
		t.Fatalf("the fallback no longer lists every tool, the check below proves nothing: %v", got)
	}
	if got := namesOf(t, RegistryToolsForMode(reg, sm.WithDenied("zz_bare_shell"))); got["zz_bare_shell"] || !got["zz_bare_reader"] {
		t.Errorf("fallback list with a denial: %v", got)
	}
}

// A conversation started without some tools keeps going without them when it is picked up again by a run that has
// no memory of how it started (an approval answered in the UI, an interrupt resumed): the list lives with the session.
func TestASessionStartedWithoutToolsStaysWithoutThemOnAFreshContext(t *testing.T) {
	r := &Runner{}
	started := WithDeniedTools(context.Background(), "execute_bash")
	if got := SessionModeFromContext(r.withSessionMode(started, "react-1")); !got.Denies("execute_bash") {
		t.Fatalf("the first run lost the denial: %+v", got)
	}
	for name, ctx := range map[string]context.Context{
		"fresh context":       context.Background(),
		"mode on the context": WithSessionMode(context.Background(), SessionMode{Profile: ModeAdmin, Canvas: CanvasDeep}),
	} {
		if got := SessionModeFromContext(r.withSessionMode(ctx, "react-1")); !got.Denies("execute_bash") {
			t.Errorf("%s: the resumed run got the tool back: %+v", name, got)
		}
		if got := SessionModeFromContext(r.withSessionMode(ctx, " react-1 ")); !got.Denies("execute_bash") {
			t.Errorf("%s: a padded session id missed the list: %+v", name, got)
		}
		if got := SessionModeFromContext(r.withSessionMode(ctx, "someone-elses")); got.Denies("execute_bash") {
			t.Errorf("%s: another conversation inherited the denial: %+v", name, got)
		}
		if got := SessionModeFromContext(r.withSessionMode(ctx, "")); got.Denies("execute_bash") {
			t.Errorf("%s: a run without a session id inherited a denial: %+v", name, got)
		}
	}
	if got, _ := r.denials.remember("react-1", []string{"execute_bash", "execute_bash", "git_push"}); !slices.Equal(got, []string{"execute_bash", "git_push"}) {
		t.Errorf("the list repeats itself or lost a name: %v", got)
	}
	var none *Runner
	if got := none.deniedFor(started, "x"); !slices.Equal(got, []string{"execute_bash"}) {
		t.Errorf("a nil runner must still honour the context: %v", got)
	}
}
