package proactive

import (
	"fmt"
	"testing"
	"time"
)

func TestWorldEngine_TransitionsDiffsAndPersistence(t *testing.T) {
	dir := t.TempDir()
	w := NewWorldEngine(dir)
	base := time.Unix(1_700_000_000, 0)

	d1 := w.ApplyForeground(ForegroundSample{AppName: "Code.exe", WindowTitle: "main.go - agentgo", IdleSecs: 5}, base)
	if !d1.AppChanged || d1.RapidSwitching {
		t.Fatalf("unexpected first foreground diff: %+v", d1)
	}

	// Cross dwell milestone at +190s on the same window.
	dDwell := w.ApplyForeground(ForegroundSample{AppName: "Code.exe", WindowTitle: "main.go - agentgo", IdleSecs: 2}, base.Add(190*time.Second))
	if !dDwell.DwellMilestone || !dDwell.Significant {
		t.Fatalf("expected DwellMilestone at 190s, got %+v", dDwell)
	}

	// Simulate rapid switching (6 app switches within 5m).
	var lastDiff StateDiff
	for i := 0; i < 6; i++ {
		app := fmt.Sprintf("App%d.exe", i)
		lastDiff = w.ApplyForeground(ForegroundSample{AppName: app, WindowTitle: "win-" + app, IdleSecs: 1}, base.Add(time.Duration(200+i*10)*time.Second))
	}
	if !lastDiff.RapidSwitching || !lastDiff.Significant {
		t.Fatalf("expected RapidSwitching after 6 switches, got %+v", lastDiff)
	}

	// Simulate long idle then active return.
	w.ApplyForeground(ForegroundSample{AppName: "chrome.exe", WindowTitle: "PR Review", IdleSecs: 350}, base.Add(400*time.Second))
	retDiff := w.ApplyForeground(ForegroundSample{AppName: "chrome.exe", WindowTitle: "PR Review", IdleSecs: 2}, base.Add(410*time.Second))
	if !retDiff.ReturnedFromIdle || !retDiff.Significant {
		t.Fatalf("expected ReturnedFromIdle, got %+v", retDiff)
	}

	// Screen digest error extraction + reload check.
	errDiff := w.ApplyScreenDigest("go test ./...\npanic: nil pointer dereference\nFAIL", "h1", base.Add(420*time.Second))
	if errDiff.ErrorAppeared == "" || !errDiff.Significant {
		t.Fatalf("expected ErrorAppeared, got %+v", errDiff)
	}

	// Workspace burst check.
	wsDiff := w.ApplyWorkspace("feat/proactive", []string{"a.go", "b.go", "c.go", "d.go", "e.go", "f.go"}, base.Add(430*time.Second))
	if !wsDiff.WorkspaceBurst || !wsDiff.Significant {
		t.Fatalf("expected WorkspaceBurst, got %+v", wsDiff)
	}

	// Reload from disk.
	w2 := NewWorldEngine(dir)
	st := w2.State()
	if st.WorkspaceBranch != "feat/proactive" || len(st.RecentErrors) == 0 || st.BrowserTitle != "PR Review" {
		t.Fatalf("persisted world state mismatch: %+v", st)
	}
}

func TestWorldEngine_BrowserAndExternalSignals(t *testing.T) {
	w := NewWorldEngine(t.TempDir())
	base := time.Unix(1_700_002_000, 0)

	bDiff := w.ApplyBrowserPage("PR Review", "https://github.com/org/repo/pull/42", base)
	if len(bDiff.Reasons) == 0 {
		t.Fatalf("expected reason when browser URL changes")
	}
	// Duplicate URL should not emit redundant event.
	if dup := w.ApplyBrowserPage("PR Review", "https://github.com/org/repo/pull/42", base.Add(time.Second)); len(dup.Reasons) != 0 {
		t.Fatalf("expected no reason for duplicate URL, got %+v", dup)
	}

	imDiff := w.ApplyExternalSignal("im_message", "feishu", "im:feishu:c1", "帮忙看下构建状态", false, base.Add(2*time.Second))
	if imDiff.ErrorAppeared != "" || imDiff.Significant {
		t.Fatalf("non-error IM message should not trigger error diff: %+v", imDiff)
	}

	termDiff := w.ApplyExternalSignal("terminal_exit", "terminal", "go test", "exit status 1", true, base.Add(3*time.Second))
	if !termDiff.Significant || termDiff.ErrorAppeared == "" {
		t.Fatalf("expected terminal error to produce significant ErrorAppeared diff, got %+v", termDiff)
	}
	st := w.State()
	if st.BrowserURL != "https://github.com/org/repo/pull/42" || len(st.RecentErrors) == 0 {
		t.Fatalf("unexpected state after external signals: %+v", st)
	}
}
