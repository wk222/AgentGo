package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/capability"
	"agentgo/internal/config"
	"agentgo/internal/matrixcore"
)

// Matrix follow-ups run through the kernel, which decides whether an event may
// start a run at all. The coordinator keeps deciding what to do; the kernel
// decides whether it gets to, and records what happened either way.
//
// This is where the loop is bounded. A coordinator that delegates to a workflow
// publishes workflow.done, which would otherwise start another coordinator, whose
// summary would start another one. The kernel: refuses a repeat of the same
// event, refuses a follow-up of a follow-up past the configured depth, and
// refuses a second run on a session that is already running or paused.

// matrixKernelFor returns the process kernel, building it on first use.
// A nil return means the kernel is disabled for this runtime.
func (rt *Runtime) matrixKernelFor() *matrixcore.Kernel {
	rt.matrixKernelOnce.Do(func() {
		dir := rt.dataDir
		if !config.MatrixLedger.On() {
			dir = "" // the gate still bounds; nothing is written
		}
		rt.matrixKernel = matrixcore.NewKernel(dir, agent.MatrixKernelConfig())
	})
	return rt.matrixKernel
}

// admitMatrixEvent asks the kernel whether ev may run under origin o.
// The returned ticket is released by the caller when the run is over; a paused
// run keeps it until resumeMatrixEvent.
func (rt *Runtime) admitMatrixEvent(ev capability.Event, o matrixcore.Origin) (*matrixcore.Ticket, error) {
	k := rt.matrixKernelFor()
	if k == nil {
		return nil, nil
	}
	t, err := k.Admit(agent.MatrixCoordinatorSession, o)
	if err != nil {
		k.RecordRefusal(o, ev.Type, ev.Source, ev.SessionID, err)
		log.Printf("[app_matrix] refused %s %s: %v", ev.Type, ev.Source, err)
	}
	return t, err
}

// resumeMatrixEvent frees the session a paused coordinator was holding.
func (rt *Runtime) resumeMatrixEvent() {
	if k := rt.matrixKernel; k != nil {
		k.Resume(agent.MatrixCoordinatorSession)
	}
}

// recordMatrixRun writes one line for a run the kernel admitted.
func (rt *Runtime) recordMatrixRun(ev capability.Event, o matrixcore.Origin, tier, outcome, reason string, took time.Duration, chars int) {
	k := rt.matrixKernel
	if k == nil {
		return
	}
	_ = k.Ledger().Append(matrixcore.Record{
		EventID:    o.EventID,
		RootID:     o.RootID,
		Depth:      o.Depth,
		EventType:  ev.Type,
		Source:     ev.Source,
		SessionID:  ev.SessionID,
		Tier:       tier,
		Outcome:    outcome,
		Reason:     reason,
		DurationMS: took.Milliseconds(),
		Chars:      chars,
	})
}

// MatrixLedgerRecords returns the last limit records, newest last.
func (rt *Runtime) MatrixLedgerRecords(limit int) ([]matrixcore.Record, error) {
	k := rt.matrixKernelFor()
	if k == nil {
		return nil, nil
	}
	return k.Ledger().Read(limit)
}

// MatrixLedgerPath is the file the ledger appends to ("" when disabled).
func (rt *Runtime) MatrixLedgerPath() string {
	k := rt.matrixKernelFor()
	if k == nil {
		return ""
	}
	return k.Ledger().Path()
}

// MatrixLedger renders the ledger for `agentgo-cli matrix`.
//
// The text form leads with the counts, because the question a person asks is
// "is this thing looping?" and a page of JSON does not answer it. Each record
// follows; a refusal prints the rule that fired, which is the part that says
// whether the bound is doing its job or standing in the way.
func (rt *Runtime) MatrixLedger(format string, limit int) (string, error) {
	k := rt.matrixKernelFor()
	if k == nil {
		return "", nil
	}
	recs, err := k.Ledger().Read(limit)
	if err != nil {
		return "", err
	}
	if format == "json" {
		b, err := json.MarshalIndent(map[string]any{
			"path":    k.Ledger().Path(),
			"summary": matrixcore.Summarize(recs),
			"records": recs,
		}, "", "  ")
		if err != nil {
			return "", err
		}
		return string(b), nil
	}

	var b strings.Builder
	s := matrixcore.Summarize(recs)
	fmt.Fprintf(&b, "App Matrix 内核账本  %s\n", k.Ledger().Path())
	fmt.Fprintf(&b, "总计 %d：执行 %d，暂停待批 %d，失败 %d，空结果 %d，拒绝 %d\n",
		s.Total, s.Ran, s.Paused, s.Failed, s.Empty, len(recs)-s.Ran-s.Paused-s.Failed-s.Empty)
	if len(s.Refused) > 0 {
		b.WriteString("拒绝原因：\n")
		keys := make([]string, 0, len(s.Refused))
		for reason := range s.Refused {
			keys = append(keys, reason)
		}
		sort.Strings(keys)
		for _, reason := range keys {
			fmt.Fprintf(&b, "  %3d  %s\n", s.Refused[reason], reason)
		}
	}
	fmt.Fprintf(&b, "最深链 %d 代\n", s.MaxDepth)
	if len(recs) == 0 {
		b.WriteString("\n还没有记录。能力总线事件在 AGENTGO_MATRIX_AUTO_FOLLOWUP=1 时才会经过内核。\n")
		return b.String(), nil
	}
	b.WriteString("\n")
	for _, r := range recs {
		stamp := time.Unix(r.At, 0).Format("01-02 15:04:05")
		tier := r.Tier
		if tier == "" {
			tier = "-"
		}
		fmt.Fprintf(&b, "%s  %-8s d%d %-22s %-12s %s", stamp, r.Outcome, r.Depth, r.EventType, tier, r.Source)
		if r.Chars > 0 {
			fmt.Fprintf(&b, "  %dB", r.Chars)
		}
		if r.Reason != "" {
			fmt.Fprintf(&b, "  %s", r.Reason)
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}

// matrixFollowupTierName is the tier label a ledger record carries.
func matrixFollowupTierName(t agent.MatrixTier) string {
	switch t {
	case agent.MatrixTierSupervisor:
		return "supervisor"
	case agent.MatrixTierCompose:
		return "compose"
	case agent.MatrixTierLegacy:
		return "legacy"
	}
	return "none"
}

// matrixLedgerEnabled reports whether the admission ledger writes.
func matrixLedgerEnabled() bool { return config.MatrixLedger.On() }

// matrixProactiveEnabled reports whether the proactive shadow loop collects.
func matrixProactiveEnabled() bool   { return config.Proactive.On() }
func matrixSummaryHint(s string) int { return len(strings.TrimSpace(s)) }

// chainTokenObserver feeds every model call's tokens into one chain's budget,
// so a cascade that spends without ever repeating an event still meets a wall.
type chainTokenObserver struct {
	k    *matrixcore.Kernel
	root string
}

// ModelUsage implements agent.UsageObserver.
func (o chainTokenObserver) ModelUsage(prompt, completion int) {
	o.k.AddChainTokens(o.root, prompt+completion)
}

// withChainTokenObserver attaches the observer when the kernel has a token cap.
// The root is the chain the run belongs to, so budgets are shared across every
// run and sub-agent of that chain.
func (rt *Runtime) withChainTokenObserver(ctx context.Context, root string) context.Context {
	k := rt.matrixKernel
	if k == nil || root == "" || k.Limits().MaxTokensPerChain <= 0 {
		return ctx
	}
	return agent.WithUsageObserver(ctx, chainTokenObserver{k: k, root: root})
}

// gateCoreSupervisor is the kernel's answer for the summarize step of an
// orchestration graph: that step takes the coordinator session, so it asks
// before touching it. A refusal falls back to the Generate summarize (the
// pre-supervisor behaviour) instead of clobbering a running checkpoint. The
// origin is per invocation — a person may legitimately run the same graph
// twice, so it gets no dedup and a fresh chain each time.
func (rt *Runtime) gateCoreSupervisor(ctx context.Context) (func(), bool) {
	k := rt.matrixKernelFor()
	sessionID := agent.SessionIDFromContext(ctx)
	root := matrixcore.Identity(matrixcore.Event{
		Type: "orchestration.summarize", Source: "run_matrix_orchestration",
		SessionID: sessionID,
		Payload:   map[string]string{"tick": fmt.Sprint(time.Now().UnixNano())},
	})
	o := matrixcore.Origin{RootID: root, Depth: 0}
	ticket, err := k.Admit(agent.MatrixCoordinatorSession, o)
	if err != nil {
		k.RecordRefusal(o, "orchestration.summarize", "run_matrix_orchestration", sessionID, err)
		return func() {}, false
	}
	_ = k.Ledger().Append(matrixcore.Record{
		EventID: root, RootID: root, EventType: "orchestration.summarize",
		Source: "run_matrix_orchestration", SessionID: sessionID,
		Tier: "supervisor", Outcome: matrixcore.OutcomeRan,
	})
	return ticket.Release, true
}
