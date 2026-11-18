package governance

import (
	"context"
	"strings"
	"testing"

	"agentgo/internal/hostgrant"
)

// privateHosts stands in for the browser plugin's classifier: every host starting with "oa." or "10." is a private
// address nobody has allowed, unless the person already did.
func withPrivateClassifier(t *testing.T) {
	t.Helper()
	hostgrant.Default.Replace(nil)
	hostgrant.Default.OnChange(nil)
	hostgrant.Default.SetClassifier(func(_ context.Context, raw string) (string, bool) {
		h := hostgrant.HostOf(raw)
		if h == "" || hostgrant.Default.Allowed(h) {
			return "", false
		}
		return h, strings.HasPrefix(h, "oa.") || strings.HasPrefix(h, "10.")
	})
	t.Cleanup(func() {
		hostgrant.Default.SetClassifier(nil)
		hostgrant.Default.Replace(nil)
	})
}

func hostCtx(tool, mode, url string) ToolPolicyContext {
	return ToolPolicyContext{ToolName: tool, Arguments: `{"url":"` + url + `"}`, Control: ControlPolicyFromMode(mode)}
}

func TestHostPolicyAsksOnceBeforeTheFirstVisitToAPrivateHost(t *testing.T) {
	withPrivateClassifier(t)
	stage := HostPolicyStage{}

	d := stage.Evaluate(hostCtx("browser_open", "balanced", "http://oa.corp:8080/login"))
	if d == nil || !d.Allowed || !d.RequiresApproval || len(d.GrantHosts) != 1 || d.GrantHosts[0] != "oa.corp" {
		t.Fatalf("a private host must be held for approval and name the host: %+v", d)
	}
	if !strings.Contains(d.Reason, "oa.corp") {
		t.Errorf("the reason must show the user which host is asked about: %q", d.Reason)
	}
	// Open mode asks too: allowing a host is not a page-by-page decision.
	if d := stage.Evaluate(hostCtx("browser_open", "open", "http://oa.corp/")); d == nil || !d.RequiresApproval {
		t.Errorf("open mode must still ask: %+v", d)
	}

	for name, c := range map[string]ToolPolicyContext{
		"a public host":       hostCtx("browser_open", "balanced", "https://example.com/"),
		"another tool":        hostCtx("web_fetch", "balanced", "http://oa.corp/"),
		"no url":              {ToolName: "browser_open", Arguments: `{}`, Control: ControlPolicyFromMode("balanced")},
		"not an http address": hostCtx("browser_open", "balanced", "ftp://oa.corp/"),
	} {
		if d := stage.Evaluate(c); d != nil {
			t.Errorf("%s needs no decision: %+v", name, d)
		}
	}

	if d := stage.Evaluate(hostCtx("browser_open", "strict", "http://oa.corp/")); d == nil || d.Allowed {
		t.Errorf("strict mode must refuse, not ask: %+v", d)
	}
}

func TestAnApprovedPrivateHostIsNeverAskedAboutAgain(t *testing.T) {
	withPrivateClassifier(t)
	args := `{"url":"http://oa.corp/index"}`

	GrantApprovedHosts("web_fetch", args)
	if hostgrant.Default.Allowed("oa.corp") {
		t.Fatal("only an approved browser_open allows a host")
	}
	GrantApprovedHosts("browser_open", args)
	if !hostgrant.Default.Allowed("oa.corp") {
		t.Fatal("an approved visit must allow the host")
	}
	if d := (HostPolicyStage{}).Evaluate(hostCtx("browser_open", "balanced", "http://oa.corp/other-page")); d != nil {
		t.Errorf("an allowed host must not be asked about again: %+v", d)
	}
	// Other private hosts are still a separate question.
	if d := (HostPolicyStage{}).Evaluate(hostCtx("browser_open", "balanced", "http://oa.other/")); d == nil || !d.RequiresApproval {
		t.Errorf("allowing one host must not allow its neighbours: %+v", d)
	}
}

func TestThePipelineCarriesTheHostToGrant(t *testing.T) {
	withPrivateClassifier(t)
	dec := BuildDefaultToolPolicyPipeline().Evaluate(hostCtx("browser_open", "balanced", "http://oa.corp/"))
	if !dec.Allowed || !dec.RequiresApproval || len(dec.GrantHosts) != 1 || dec.GrantHosts[0] != "oa.corp" {
		t.Fatalf("pipeline decision %+v", dec)
	}
}
