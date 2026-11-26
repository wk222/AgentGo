package governance

import (
	"strings"
	"testing"
)

// A lookup shaped like the real one: what the wechat-report app declares about its actions.
func installReportApp(t *testing.T) {
	t.Helper()
	actions := map[string]AppActionFacts{
		"wechat-report/dispatch": {Mutating: true, Risk: RiskHigh, Description: "send a report to groups", DryRunParam: "dry_run"},
		"wechat-report/tidy":     {Mutating: true, Risk: RiskMedium, Description: "tidy the queue"},
		"wechat-report/status":   {Mutating: false, Risk: RiskLow},
	}
	t.Cleanup(SetAppFacts(AppFacts{
		Action: func(app, action string) (AppActionFacts, bool) {
			f, ok := actions[app+"/"+action]
			return f, ok
		},
		Start: func(app string) (AppStartFacts, bool) {
			if app != "wechat-report" {
				return AppStartFacts{}, false
			}
			return AppStartFacts{CommandLine: "python server.py --quiet", Dir: `C:\apps\wechat-report`, EnvNames: []string{"MODE"}}, true
		},
		Previewed: func(app string) []string {
			switch app {
			case "wechat-report":
				return []string{"dispatch"}
			}
			return nil
		},
	}))
}

func appCall(tool, mode, args string) ToolControlDecision {
	return BuildDefaultToolPolicyPipeline().Evaluate(ToolPolicyContext{
		ToolName: tool, Arguments: args, SessionID: "s", Control: ControlPolicyFromMode(mode),
	})
}

const dispatchArgs = `{"app_name":"wechat-report","capability":"dispatch","payload_json":"{\"id\":\"r1\",\"text\":\"hello\"}"}`

// The point of the stage: a send to a real group is held for a person, and it is held by the default
// pipeline, not only by the stage in isolation.
func TestSendingThroughAProcessAppNeedsApproval(t *testing.T) {
	installReportApp(t)
	for _, tool := range []string{"invoke_app_capability", "invoke_inner_app"} {
		dec := appCall(tool, "balanced", dispatchArgs)
		if !dec.Allowed || !dec.RequiresApproval {
			t.Fatalf("%s: %+v, want it held for approval", tool, dec)
		}
		if dec.Risk != RiskHigh {
			t.Errorf("%s: risk = %s, want the app's declared high", tool, dec.Risk)
		}
		for _, want := range []string{"wechat-report", "dispatch", "send a report to groups", "hello"} {
			if !strings.Contains(dec.Reason, want) {
				t.Errorf("%s: reason %q lacks %q", tool, dec.Reason, want)
			}
		}
	}
}

// Asking before every lookup would teach people to approve without reading.
func TestReadingNeverAsksInAnyMode(t *testing.T) {
	installReportApp(t)
	for _, mode := range []string{"strict", "balanced", "open"} {
		for _, args := range []string{
			`{"app_name":"wechat-report","capability":"status"}`,
			// info and discover are built in and not declared: nothing to ask about.
			`{"app_name":"wechat-report","capability":"discover"}`,
			`{"app_name":"wechat-report","capability":"info"}`,
			// An app that is not a process app at all.
			`{"app_name":"some-workflow","capability":"run"}`,
		} {
			dec := appCall("invoke_app_capability", mode, args)
			if dec.RequiresApproval {
				t.Errorf("%s %s: asked (%q), a read must not", mode, args, dec.Reason)
			}
		}
	}
}

func TestOpenModeOnlyAsksForWhatTheAppCallsHighRisk(t *testing.T) {
	installReportApp(t)
	if dec := appCall("invoke_app_capability", "open", `{"app_name":"wechat-report","capability":"tidy"}`); dec.RequiresApproval {
		t.Errorf("open mode asked about a medium action: %q", dec.Reason)
	}
	if dec := appCall("invoke_app_capability", "open", dispatchArgs); !dec.RequiresApproval {
		t.Error("open mode must still ask about an action the app calls high risk: it cannot be recalled")
	}
	// Strict and balanced ask about any change.
	for _, mode := range []string{"strict", "balanced"} {
		if dec := appCall("invoke_app_capability", mode, `{"app_name":"wechat-report","capability":"tidy"}`); !dec.RequiresApproval {
			t.Errorf("%s did not ask about a medium change", mode)
		}
	}
}

func TestAPreviewIsLabelledAsOneButStillAsks(t *testing.T) {
	installReportApp(t)
	dec := appCall("invoke_app_capability", "balanced",
		`{"app_name":"wechat-report","capability":"dispatch","payload_json":"{\"id\":\"r1\",\"dry_run\":true}"}`)
	// Not exempt: whether a preview really changes nothing is the app's promise, and an app the agent has
	// just written has not earned trust yet. The prompt says so, so the person can decide quickly.
	if !dec.RequiresApproval || !strings.Contains(dec.Reason, "预演") {
		t.Errorf("preview decision = %+v", dec)
	}
	real := appCall("invoke_app_capability", "balanced", dispatchArgs)
	if strings.Contains(real.Reason, "预演") {
		t.Errorf("a real send was described as a preview: %q", real.Reason)
	}
}

func TestStartingAProgramAsksInEveryModeAndShowsTheCommand(t *testing.T) {
	installReportApp(t)
	for _, mode := range []string{"strict", "balanced", "open"} {
		dec := appCall("start_process_app", mode, `{"name":"wechat-report"}`)
		if !dec.Allowed || !dec.RequiresApproval || dec.Risk != RiskHigh {
			t.Errorf("%s: %+v, want a high-risk approval", mode, dec)
		}
	}
	dec := appCall("start_process_app", "balanced", `{"name":"wechat-report"}`)
	for _, want := range []string{"python server.py --quiet", `C:\apps\wechat-report`, "MODE"} {
		if !strings.Contains(dec.Reason, want) {
			t.Errorf("reason %q lacks %q: a person cannot approve what they cannot see", dec.Reason, want)
		}
	}
	if SurfaceOf("start_process_app") != SurfaceHostShell {
		t.Errorf("surface = %s, want it governed like a shell", SurfaceOf("start_process_app"))
	}
}

// Even when nothing is known about the app, starting is still held: the tool name alone says it runs code.
func TestStartingAnUnknownAppStillAsks(t *testing.T) {
	installReportApp(t)
	if dec := appCall("start_process_app", "open", `{"name":"nope"}`); !dec.RequiresApproval {
		t.Error("starting must ask even for an app the policy knows nothing about")
	}
}

// What these tools do depends entirely on their arguments, so approving "the tool" would approve every
// send. Only this exact call can be remembered.
func TestOneApprovalCannotCoverEverySend(t *testing.T) {
	for _, tool := range []string{"invoke_app_capability", "invoke_inner_app", "start_process_app"} {
		if err := RememberApproval("sess-app", tool, dispatchArgs, ScopeTool); err == nil {
			t.Errorf("%s was allowed to be remembered for every call", tool)
		}
	}
	if err := RememberApproval("sess-app", "invoke_app_capability", dispatchArgs, ScopeCall); err != nil {
		t.Fatal(err)
	}
	if !IsRemembered("sess-app", "invoke_app_capability", dispatchArgs) {
		t.Error("the exact call that was approved must be remembered")
	}
	other := strings.Replace(dispatchArgs, `r1`, `r2`, 1)
	if IsRemembered("sess-app", "invoke_app_capability", other) {
		t.Error("a different message was let through on the strength of another's approval")
	}
	ForgetRemembered("sess-app")
}

// With no lookup installed the stage must be inert, not a crash and not a blanket question.
func TestWithoutALookupTheStageSaysNothing(t *testing.T) {
	t.Cleanup(SetAppFacts(AppFacts{}))
	if dec := appCall("invoke_app_capability", "balanced", dispatchArgs); dec.RequiresApproval {
		t.Errorf("asked without knowing anything about the app: %q", dec.Reason)
	}
}

// Verifying previews the app's changing actions, and a preview is only as safe as the app's promise. For an
// app whose changes cannot be taken back that is worth one question; for one with nothing that grave it is not.
func TestVerifyingAnAppWithIrreversibleActionsAsksFirst(t *testing.T) {
	installReportApp(t)
	dec := appCall("verify_process_app", "balanced", `{"name":"wechat-report"}`)
	if !dec.Allowed || !dec.RequiresApproval {
		t.Fatalf("decision = %+v, want it held", dec)
	}
	for _, want := range []string{"wechat-report", "dispatch", "预演"} {
		if !strings.Contains(dec.Reason, want) {
			t.Errorf("reason %q lacks %q", dec.Reason, want)
		}
	}
	// open mode does not relax this: the actions it lists are the ones that cannot be recalled.
	if !appCall("verify_process_app", "open", `{"name":"wechat-report"}`).RequiresApproval {
		t.Error("open mode must still ask before previewing an irreversible action")
	}
	if appCall("verify_process_app", "balanced", `{"name":"an-app-with-small-changes"}`).RequiresApproval {
		t.Error("an app with nothing irreversible must not be asked about")
	}
}
