package bridge

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"agentgo/internal/config"
	"agentgo/internal/proactive"
)

// The model-based generator, bound to this process's model config.
//
// The model proposes; the judge decides; the ledger records. The model gets no
// tools and its answer is only ever parsed, so the worst a hostile line in an
// observation can do is produce a bad candidate that is recorded and never
// shown. What it does spend is tokens, so this pass has its own switch and its
// own budget: one call an hour at most, and only once enough new corrections
// have arrived since the last call. A quiet day costs nothing.

const (
	// proactiveLLMEvery is the shortest gap between two model passes.
	proactiveLLMEvery = time.Hour
	// proactiveLLMMinNew is how many new corrections must have arrived since
	// the last pass before the model is asked again.
	proactiveLLMMinNew = 3
	// proactiveLLMTimeout bounds one model call.
	proactiveLLMTimeout = 90 * time.Second
	// proactiveLLMExisting is how many earlier proposals the model is told to
	// avoid repeating.
	proactiveLLMExisting = 10
)

// proactiveState is what must survive a restart: the model's budget. Without it
// a desktop that restarts often would ask the model on every start.
type proactiveState struct {
	// LLMLastAt is when the model was last called (success or failure), so a
	// failing endpoint is retried in an hour rather than on every turn.
	LLMLastAt int64 `json:"llm_last_at"`
	// LLMCursorAt is the time of the newest observation the last successful
	// pass had read. Corrections after it are "new".
	LLMCursorAt int64 `json:"llm_cursor_at"`
	// DiscoveryLLMLastAt rate-limits State-Diff LLM Task Discovery.
	DiscoveryLLMLastAt int64 `json:"discovery_llm_last_at,omitempty"`
	// AutonomousDate + AutonomousCount enforce the daily cap on autonomous execution.
	AutonomousDate  string `json:"autonomous_date,omitempty"`
	AutonomousCount int    `json:"autonomous_count,omitempty"`
}

func (h *proactiveHost) proactiveStatePath() string {
	if h.dep().DataDir() == "" {
		return ""
	}
	return filepath.Join(h.dep().DataDir(), "proactive", "state.json")
}

func (h *proactiveHost) loadProactiveState() proactiveState {
	var st proactiveState
	if path := h.proactiveStatePath(); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(b, &st)
		}
	}
	return st
}

// saveProactiveState writes atomically: a half-written budget file would read
// as "never called" and spend the budget again.
func (h *proactiveHost) saveProactiveState(st proactiveState) {
	path := h.proactiveStatePath()
	if path == "" {
		return
	}
	b, err := json.Marshal(st)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
	}
}

// ScanResult says what one scan did, for the CLI and for tests.
type ScanResult struct {
	// Patterns are the deterministic candidates newly recorded.
	Patterns []proactive.Delivery `json:"patterns"`
	// Model are the model's candidates newly recorded.
	Model []proactive.Delivery `json:"model"`
	// ModelRan is whether the model was called at all, and Skipped says why not.
	ModelRan bool               `json:"model_ran"`
	Skipped  string             `json:"skipped,omitempty"`
	Gen      proactive.GenStats `json:"gen"`
	Error    string             `json:"error,omitempty"`
}

// proactiveScan runs the deterministic pass and, when allowed, the model pass.
// complete is the model call; nil means this process's configured model (and
// no model pass at all when the switch is off or no key is set).
func (h *proactiveHost) proactiveScan(complete proactive.Completer) ScanResult {
	var res ScanResult
	if h.proactiveFor() == nil {
		return res
	}
	res.Patterns = h.proactiveShadowPass()
	if complete == nil {
		if !config.ProactiveLLM.On() && !h.ProactiveSettings().LLMEnabled {
			res.Skipped = "model pass is off (AGENTGO_PROACTIVE_LLM=0)"
			return res
		}
		cfg := h.dep().LLMConfig()
		if strings.TrimSpace(cfg.APIKey) == "" {
			res.Skipped = "no model API key configured"
			return res
		}
		complete = func(ctx context.Context, system, user string) (string, error) {
			return ChatOnce(ctx, cfg, system, user)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), proactiveLLMTimeout)
	defer cancel()
	return h.proactiveGenerate(ctx, complete, time.Now(), res)
}

// correctionKinds are the observations that count as new signal for the model
// budget. An ask is context, not a trigger; a finished turn is neither.
func isModelSignal(k proactive.Kind) bool {
	switch k {
	case proactive.KindSteer, proactive.KindApprovalRejected, proactive.KindRollback,
		proactive.KindGateHit, proactive.KindTaskFailed:
		return true
	}
	return false
}

// proactiveGenerate runs one model pass if the budget allows, and records what
// the validator kept. res carries the deterministic pass's result through.
func (h *proactiveHost) proactiveGenerate(ctx context.Context, complete proactive.Completer, now time.Time, res ScanResult) ScanResult {
	p := h.proactiveFor()
	if p == nil {
		return res
	}
	st := h.loadProactiveState()
	if gap := now.Sub(time.Unix(st.LLMLastAt, 0)); st.LLMLastAt > 0 && gap < proactiveLLMEvery {
		res.Skipped = "model was asked " + gap.Round(time.Minute).String() + " ago; at most one pass per hour"
		return res
	}
	obs := p.snapshot()
	fresh, newest := 0, st.LLMCursorAt
	for _, o := range obs {
		if o.At > newest {
			newest = o.At
		}
		if o.At > st.LLMCursorAt && isModelSignal(o.Kind) {
			fresh++
		}
	}
	if fresh < proactiveLLMMinNew {
		res.Skipped = "only " + itoa(fresh) + " new corrections since the last pass; the model waits for " + itoa(proactiveLLMMinNew)
		return res
	}

	var existing []string
	if ds, err := p.store.All(); err == nil {
		for i := len(ds) - 1; i >= 0 && len(existing) < proactiveLLMExisting; i-- {
			existing = append(existing, ds[i].Task)
		}
	}

	gen := proactive.Generator{Complete: complete, Now: func() time.Time { return now }}
	cands, stats, err := gen.Generate(ctx, obs, existing)
	res.ModelRan = true
	res.Gen = stats
	// Spent either way: a failing endpoint must not be hammered on every turn.
	st.LLMLastAt = now.Unix()
	if err != nil {
		log.Printf("[proactive] model pass failed: %v", err)
		res.Error = err.Error()
		h.saveProactiveState(st)
		return res
	}
	st.LLMCursorAt = newest
	h.saveProactiveState(st)
	metas := make(map[string]candidateMeta, len(cands))
	for _, c := range cands {
		metas[c.ID()] = candidateMeta{Source: "model", Category: "digest"}
	}
	res.Model = p.recordWithMeta(cands, now, metas)
	return res
}

func itoa(n int) string { return strconv.Itoa(n) }
