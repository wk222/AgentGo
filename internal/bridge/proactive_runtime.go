package bridge

import (
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"agentgo/internal/proactive"
)

// The proactive loop, wired to the runtime this process actually has.
//
// Stage one is shadow-only: observations are collected and candidates are
// produced and recorded, but nothing is ever shown. That is not timidity, it is
// the only way to get the counterfactual label. A suggestion that is delivered
// changes what happens next, so the question "would they have done this anyway"
// becomes unanswerable the moment it is spoken. Recording first is what makes
// the later replay honest.
//
// The observation log on disk is the source of truth and a process's memory is a
// cache of it. The desktop app writes while the CLI is a different process that
// reads; a memory-only collector made the CLI report zero about a person who had
// made plenty of corrections.

const (
	// proactiveWindow is how far back the collector looks for observations.
	proactiveWindow = 30 * 24 * time.Hour
	// proactiveMaxObservations caps memory for a long-lived runtime; the log
	// keeps more, this only bounds what one analysis reads.
	proactiveMaxObservations = 20000
	// proactiveScanEvery is the shortest gap between two background scans.
	proactiveScanEvery = 10 * time.Minute
	// proactiveReplayMin is how strongly a later ask must restate a candidate
	// (proactive.RestatementScore) to count as "they asked for this themselves".
	// The same number is used by the report and by calibration, so the two can
	// never disagree about a match. At 0.5, synthetic unrelated candidates replayed
	// over one real history matched 1.4-2.5% of the time; 0.6 would give 0.5-1.5%
	// for about 7-14 points of recall on a synthetic restatement proxy.
	proactiveReplayMin = 0.5
	// proactiveAskRunes caps the person's own words kept per ask. A replay needs
	// the gist, not an essay, and the log is a second copy of what they typed.
	proactiveAskRunes = 500
)

// proactiveLoop holds the collector, store and judge for one process.
type proactiveLoop struct {
	mu        sync.Mutex
	host      *proactiveHost
	obs       []proactive.Observation
	seen      map[string]bool
	store     *proactive.Store
	obsLog    *proactive.Log
	mute      *proactive.MuteStore
	cfg       proactive.JudgeConfig
	scanEvery time.Duration
	lastScan  time.Time
	scanning  bool
	// dirty is set when something new was observed since the last scan.
	dirty bool
	// cal is the track record read at the start of the last scan; the judge
	// applies it to the next candidates.
	cal proactive.Calibrations
}

// proactiveFor returns the loop, building it on first use. Nil when the feature
// is off, and off is the default: an always-on observer is a decision a person
// makes, not one a default makes for them.
func (h *proactiveHost) proactiveFor() *proactiveLoop {
	if !h.proactiveEnabled() {
		return nil
	}
	h.proactiveOnce.Do(func() {
		p := &proactiveLoop{
			host:      h,
			seen:      map[string]bool{},
			store:     proactive.NewStore(h.dep().DataDir()),
			obsLog:    proactive.NewLog(h.dep().DataDir()),
			mute:      proactive.NewMuteStore(h.dep().DataDir()),
			cfg:       proactive.DefaultJudgeConfig(),
			scanEvery: proactiveScanEvery,
		}
		p.refresh()
		h.proactive = p
	})
	return h.proactive
}

// observe records one thing that happened. It never returns an error: an
// observation is a note about the past, and a note that cannot be written must
// not break the turn it describes.
func (p *proactiveLoop) observe(o proactive.Observation) {
	if p == nil {
		return
	}
	o = proactive.NewObservation(o)
	if !p.add(o) {
		return
	}
	if err := p.obsLog.Append(o); err != nil {
		log.Printf("[proactive] observation kept in memory only: %v", err)
	}
}

// add puts o in memory; false when its id was already known.
func (p *proactiveLoop) add(o proactive.Observation) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if o.ID != "" {
		if p.seen[o.ID] {
			return false
		}
		p.seen[o.ID] = true
	}
	p.obs = append(p.obs, o)
	p.dirty = true
	p.trimLocked()
	return true
}

// trimLocked drops the oldest observations past the cap, and their ids with
// them so the dedupe set cannot outgrow the list it guards.
func (p *proactiveLoop) trimLocked() {
	if len(p.obs) <= proactiveMaxObservations {
		return
	}
	cut := len(p.obs) - proactiveMaxObservations
	for _, o := range p.obs[:cut] {
		delete(p.seen, o.ID)
	}
	p.obs = append([]proactive.Observation(nil), p.obs[cut:]...)
}

// refresh folds in what other processes wrote since this one last looked. It
// only adds: an observation whose disk write failed stays in memory.
func (p *proactiveLoop) refresh() {
	if p == nil {
		return
	}
	disk, err := p.obsLog.Load(time.Now().Add(-proactiveWindow), proactiveMaxObservations)
	if err != nil {
		log.Printf("[proactive] observation log unreadable: %v", err)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	added := false
	for _, o := range disk {
		if o.ID != "" {
			if p.seen[o.ID] {
				continue
			}
			p.seen[o.ID] = true
		}
		p.obs = append(p.obs, o)
		added = true
	}
	if added {
		sort.SliceStable(p.obs, func(i, j int) bool { return p.obs[i].At < p.obs[j].At })
		p.trimLocked()
		p.dirty = true
	}
}

// snapshot returns a copy of the observations in time order.
func (p *proactiveLoop) snapshot() []proactive.Observation {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]proactive.Observation, len(p.obs))
	copy(out, p.obs)
	sort.SliceStable(out, func(i, j int) bool { return out[i].At < out[j].At })
	return out
}

// --- the runtime's own events become observations -----------------------------

// ObserveSteer records a mid-run instruction. The agent was going one way and
// the person redirected it: the strongest correction signal the runtime has.
// Two identical steers are two corrections; nothing here dedupes by content.
func (h *proactiveHost) ObserveSteer(sessionID, instruction string) {
	p := h.proactiveFor()
	if p == nil {
		return
	}
	p.observe(proactive.Observation{
		Kind: proactive.KindSteer, SessionID: sessionID, Text: instruction,
	})
}

// ObserveApprovalRejected records a refused tool call: which tool, and the
// reason the person gave. The approval id names the event, so a decision
// delivered twice is one refusal.
//
// The call's arguments are deliberately not taken. Nothing here reads them, and
// they are where a command line carries a token; the log is plaintext on disk.
// What was refused is the tool, and the reason is the person's own words.
func (h *proactiveHost) ObserveApprovalRejected(sessionID, approvalID, toolName, reason string) {
	p := h.proactiveFor()
	if p == nil {
		return
	}
	o := proactive.Observation{
		Kind: proactive.KindApprovalRejected, SessionID: sessionID,
		Subject: toolName, Text: reason,
	}
	if approvalID != "" {
		o.ID = "approval:" + approvalID
	}
	p.observe(o)
}

// ObserveRollback records work that was undone.
func (h *proactiveHost) ObserveRollback(sessionID, scope string) {
	p := h.proactiveFor()
	if p == nil {
		return
	}
	p.observe(proactive.Observation{Kind: proactive.KindRollback, SessionID: sessionID, Subject: scope})
}

// ObserveGateHit records a completion gate that caught an unfinished job. The
// kind of gate is the subject; the phrase that tripped it is the model's own
// text, so it goes in Detail and never in Text, which holds only the person's
// words.
func (h *proactiveHost) ObserveGateHit(sessionID, kind, evidence string) {
	p := h.proactiveFor()
	if p == nil {
		return
	}
	p.observe(proactive.Observation{
		Kind: proactive.KindGateHit, SessionID: sessionID, Subject: kind,
		Detail: map[string]string{"evidence": truncateRunes(evidence, 120)},
	})
}

// ObserveTurnEnded records an ordinary finished turn: the denominator of every
// per-turn rate. The run id names the event; without one (a source that has no
// run) each call is its own turn.
func (h *proactiveHost) ObserveTurnEnded(sessionID, runID string) {
	p := h.proactiveFor()
	if p == nil {
		return
	}
	o := proactive.Observation{Kind: proactive.KindTurnEnded, SessionID: sessionID, TurnID: runID}
	if runID != "" {
		o.ID = "turn:" + runID
	}
	p.observe(o)
}

// ObserveTaskFailed records a turn that ended in an error that was not the
// person pressing stop. The error text is not taken: nothing reads it, an
// upstream error can echo a URL or a header, and the run log already holds it
// for anyone who needs to know why. The turn id points there.
func (h *proactiveHost) ObserveTaskFailed(sessionID, runID string) {
	p := h.proactiveFor()
	if p == nil {
		return
	}
	o := proactive.Observation{Kind: proactive.KindTaskFailed, SessionID: sessionID, TurnID: runID}
	if runID != "" {
		o.ID = "fail:" + runID
	}
	p.observe(o)
}

// ObserveUserAsked records the person's explicit request: the ground truth a
// replay matches candidates against.
func (h *proactiveHost) ObserveUserAsked(sessionID, runID, text string) {
	p := h.proactiveFor()
	if p == nil {
		return
	}
	if text = truncateRunes(strings.TrimSpace(text), proactiveAskRunes); text == "" {
		return
	}
	o := proactive.Observation{Kind: proactive.KindUserAsked, SessionID: sessionID, TurnID: runID, Text: text}
	if runID != "" {
		o.ID = "ask:" + runID
	}
	p.observe(o)
}

// ObserveOpenLoop records an extracted unresolved follow-up from conversation.
func (h *proactiveHost) ObserveOpenLoop(sessionID, runID string, loop proactive.OpenLoop) {
	p := h.proactiveFor()
	if p == nil || strings.TrimSpace(loop.Summary) == "" {
		return
	}
	o := proactive.Observation{
		Kind:      proactive.KindOpenLoop,
		SessionID: sessionID,
		TurnID:    runID,
		Subject:   loop.Key,
		Text:      loop.Summary,
	}
	if loop.DueHint != "" {
		o.Detail = map[string]string{"due_hint": loop.DueHint}
	}
	if runID != "" && loop.Key != "" {
		o.ID = "loop:" + runID + ":" + loop.Key
	}
	p.observe(o)
}

// ObserveWorkspaceSignal records a background task, cron, trigger or workspace change signal.
func (h *proactiveHost) ObserveWorkspaceSignal(sessionID, id, subject, text string, detail map[string]string) {
	p := h.proactiveFor()
	if p == nil {
		return
	}
	o := proactive.Observation{
		Kind:      proactive.KindWorkspaceSignal,
		SessionID: sessionID,
		Subject:   subject,
		Text:      truncateRunes(strings.TrimSpace(text), proactiveAskRunes),
		Detail:    detail,
	}
	if id != "" {
		o.ID = "wsig:" + id
	}
	p.observe(o)
}

// proactiveFriction reports the correction rate over a window.
func (h *proactiveHost) proactiveFriction(since time.Time) proactive.Friction {
	p := h.proactiveFor()
	if p == nil {
		return proactive.Friction{}
	}
	all := p.snapshot()
	cutoff := since.Unix()
	window := make([]proactive.Observation, 0, len(all))
	for _, o := range all {
		if o.At >= cutoff {
			window = append(window, o)
		}
	}
	return proactive.SumFriction(window)
}

// proactivePatterns finds corrections that happened more than once, across
// sessions. These are the seeds a candidate is built from.
func (h *proactiveHost) proactivePatterns(minCount, minSessions int) []proactive.Pattern {
	p := h.proactiveFor()
	if p == nil {
		return nil
	}
	return proactive.FindPatterns(p.snapshot(), minCount, minSessions)
}

// --- candidates from patterns -------------------------------------------------

// maxEvidence caps the observation ids one candidate cites.
const maxEvidence = 20

// CandidateFromPattern turns a repeated correction into a proposal. It is
// deliberately the dumbest possible generator: a pattern that keeps happening
// becomes "remember this", with the evidence being the corrections themselves.
//
// The model-based generator (proactive_generate.go) honours the same contract:
// every candidate carries the observation ids it came from, and a candidate with
// no evidence is refused by the judge.
func CandidateFromPattern(p proactive.Pattern) proactive.Candidate {
	task := ""
	switch p.Kind {
	case proactive.KindApprovalRejected:
		task = fmt.Sprintf("运行 %s 前先确认参数，最近被拒绝 %d 次", p.Objection, p.Count)
	case proactive.KindSteer:
		task = fmt.Sprintf("把「%s」记进工作约定：最近被打断纠正 %d 次", p.Objection, p.Count)
	case proactive.KindRollback:
		task = fmt.Sprintf("改动 %s 后先自查再交付：最近回滚 %d 次", p.Objection, p.Count)
	}
	if task == "" {
		return proactive.Candidate{}
	}
	// Can is high because the action is "write a note", which always succeeds.
	// Want is estimated from repetition: the same correction across several
	// sessions is evidence the person wants the behaviour to change, but it is
	// a guess, and it is stored as such so calibration can later correct it.
	want := 0.3 + 0.1*float64(p.Count)
	if want > 0.9 {
		want = 0.9
	}
	evidence := p.IDs
	if len(evidence) > maxEvidence {
		evidence = evidence[len(evidence)-maxEvidence:]
	}
	// A pattern that spans sessions has no single conversation to attribute the
	// candidate to. Fabricating one (joining them) makes a later replay filter
	// on a session name that never existed and silently match nothing.
	session := ""
	if len(p.Sessions) == 1 {
		session = p.Sessions[0]
	}
	return proactive.Candidate{
		// The signature, not the task text, is the identity: the text carries a
		// count that changes each time the pattern recurs, and a recurrence is
		// the same proposal, not a new one.
		Key:         p.Signature,
		At:          p.LastAt,
		Task:        task,
		SessionID:   session,
		Evidence:    append([]string(nil), evidence...),
		Can:         0.95,
		Want:        want,
		BenefitSecs: 60 * float64(p.Count), // each recurrence costs about a minute
		Cost:        proactive.Cost{Interrupt: 1, ReviewSecs: 5, Risk: proactive.RiskLow},
		Reversible:  true,
	}
}

type candidateMeta struct {
	Source   string
	Category string
	Payload  map[string]string
}

func (p *proactiveLoop) record(cands []proactive.Candidate, now time.Time) []proactive.Delivery {
	return p.recordWithMeta(cands, now, nil)
}

// recordWithMeta judges candidates, applies mute rules and delivery ladder stage ceiling,
// and writes newly recorded items once each.
func (p *proactiveLoop) recordWithMeta(cands []proactive.Candidate, now time.Time, metas map[string]candidateMeta) []proactive.Delivery {
	p.mu.Lock()
	cal := p.cal
	mute := p.mute
	rt := p.host
	p.mu.Unlock()

	maxStage := proactive.StageRecord
	prepareOn := false
	if rt != nil {
		maxStage = rt.effectiveProactiveStage()
		prepareOn = rt.ProactiveSettings().PrepareEnabled
	}

	out := make([]proactive.Delivery, 0, len(cands))
	for _, raw := range cands {
		if raw.Task == "" {
			continue
		}
		id := raw.ID()
		if mute != nil && (mute.IsMuted(id) || (raw.Key != "" && mute.IsMuted(raw.Key))) {
			continue
		}
		c := raw
		c.Can = cal.Can.Adjust(raw.Can)
		c.Want = cal.Want.Adjust(raw.Want)
		d := proactive.Judge(c, p.cfg)
		stage := proactive.ResolveStage(d, maxStage, c.Reversible, c.Can)
		at := raw.At
		if at == 0 {
			at = now.Unix()
		}
		rec := proactive.Delivery{
			ID:        id,
			At:        at,
			SessionID: raw.SessionID,
			Stage:     stage,
			Action:    string(d.Action),
			Key:       raw.Key,
			Task:      raw.Task,
			Evidence:  raw.Evidence,
			Can:       raw.Can,
			Want:      raw.Want,
			CanUsed:   c.Can,
			WantUsed:  c.Want,
			Utility:   d.Utility,
			Reason:    d.Reason,
		}
		if m, ok := metas[id]; ok {
			rec.Source = m.Source
			rec.Category = m.Category
			if len(m.Payload) > 0 {
				rec.Payload = m.Payload
			}
		}
		wrote, err := p.store.RecordOnce(rec)
		if err != nil {
			log.Printf("[proactive] record failed: %v", err)
			continue
		}
		if wrote {
			if stage == proactive.StagePrepare && prepareOn && rt != nil {
				copied := rec
				go rt.prepareDelivery(copied)
			} else if stage != proactive.StageRecord && rt != nil {
				rt.notifyProactiveUpdated()
			}
			out = append(out, rec)
		}
	}
	return out
}

// recalibrate reads the track record from the ledger and the observation log.
func (p *proactiveLoop) recalibrate(now time.Time) proactive.Calibrations {
	ds, err := p.store.All()
	if err != nil {
		return proactive.Calibrations{}
	}
	obs := p.snapshot()
	cal := proactive.CalibrateWithVerdicts(proactive.ReplayCandidates(ds, obs, proactiveReplayMin), ds, obs, now)
	p.mu.Lock()
	p.cal = cal
	p.mu.Unlock()
	return cal
}

// proactiveShadowPass runs one analysis: find patterns, judge them, and record
// the candidates at the configured stage ceiling. It is idempotent — a pattern
// already on file is not written again.
func (h *proactiveHost) proactiveShadowPass() []proactive.Delivery {
	p := h.proactiveFor()
	if p == nil {
		return nil
	}
	p.refresh()
	now := time.Now()
	p.recalibrate(now)
	patterns := proactive.FindPatterns(p.snapshot(), 2, 2)
	cands := make([]proactive.Candidate, 0, len(patterns))
	metas := make(map[string]candidateMeta, len(patterns))
	for _, pat := range patterns {
		if c := CandidateFromPattern(pat); c.Task != "" {
			cands = append(cands, c)
			metas[c.ID()] = patternCandidateMeta(pat, h.rulesTargetPath())
		}
	}
	return p.recordWithMeta(cands, now, metas)
}

func patternCandidateMeta(pat proactive.Pattern, rulesPath string) candidateMeta {
	switch pat.Kind {
	case proactive.KindApprovalRejected:
		return candidateMeta{
			Source:   "pattern",
			Category: "approval_policy",
			Payload: map[string]string{
				"tool_name":  pat.Objection,
				"draft_text": fmt.Sprintf("建议操作：将 %s 的常规用法加入工作区策略确认提示，或补充安全参数说明（最近被拒绝 %d 次）。", pat.Objection, pat.Count),
			},
		}
	case proactive.KindSteer, proactive.KindRollback:
		ruleLine := "- " + pat.Objection
		if pat.Kind == proactive.KindRollback {
			ruleLine = "- 改动 " + pat.Objection + " 后先执行自检/测试再交付"
		}
		return candidateMeta{
			Source:   "pattern",
			Category: "rule_patch",
			Payload: map[string]string{
				"rule_line":   ruleLine,
				"target_path": rulesPath,
				"draft_text":  "将追加到工作区约定：\n" + ruleLine,
			},
		}
	default:
		return candidateMeta{Source: "pattern"}
	}
}

// proactiveMaybeScan starts a background scan when something new was observed
// and the last scan was long enough ago. It never blocks the turn that called
// it, and a failure in it cannot reach that turn. The returned channel closes
// when the scan ends (nil when none started); production ignores it, tests wait
// on it.
func (h *proactiveHost) proactiveMaybeScan() <-chan struct{} {
	p := h.proactiveFor()
	if p == nil || !p.claimScan(time.Now()) {
		return nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer p.releaseScan()
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[proactive] scan panicked: %v", r)
			}
		}()
		h.proactiveScan(nil)
	}()
	return done
}

// claimScan reports whether a scan should start now, and if so marks it started.
func (p *proactiveLoop) claimScan(now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.scanning || !p.dirty || now.Sub(p.lastScan) < p.scanEvery {
		return false
	}
	p.scanning, p.dirty, p.lastScan = true, false, now
	return true
}

func (p *proactiveLoop) releaseScan() {
	p.mu.Lock()
	p.scanning = false
	p.mu.Unlock()
}

// proactiveReplay pairs the shadow candidates with what the person later asked
// for and reports how many would have been right.
func (h *proactiveHost) proactiveReplay() []proactive.Replay {
	p := h.proactiveFor()
	if p == nil {
		return nil
	}
	ds, err := p.store.All()
	if err != nil {
		return nil
	}
	return proactive.ReplayCandidates(ds, p.snapshot(), proactiveReplayMin)
}

// proactiveMetrics summarises the delivery ledger.
func (h *proactiveHost) proactiveMetrics() proactive.Metrics {
	p := h.proactiveFor()
	if p == nil {
		return proactive.Metrics{}
	}
	ds, err := p.store.All()
	if err != nil {
		return proactive.Metrics{}
	}
	return proactive.ComputeMetrics(ds)
}

// ProactiveReport is what the CLI shows: the numbers, with no advice attached.
type ProactiveReport struct {
	Enabled  bool                `json:"enabled"`
	Friction proactive.Friction  `json:"friction"`
	Patterns []proactive.Pattern `json:"patterns"`
	Metrics  proactive.Metrics   `json:"metrics"`
	Replay   []proactive.Replay  `json:"replay"`
	// Actions counts the recorded candidates by what the judge decided. The
	// abstentions are the point: silence is a recorded decision, and the count
	// is what tells a system that is quiet from one that is not looking.
	Actions     map[string]int         `json:"actions"`
	Calibration proactive.Calibrations `json:"calibration"`
	// Log is where the observations live, so a reader can see that the report
	// and the desktop app are looking at the same file.
	Log  string `json:"log"`
	Note string `json:"note"`
}

// ProactiveReportFor builds the report for the last N days.
func (h *proactiveHost) ProactiveReportFor(days int) ProactiveReport {
	if days <= 0 {
		days = 7
	}
	p := h.proactiveFor()
	if p == nil {
		return ProactiveReport{Enabled: false,
			Note: "proactive is off; set AGENTGO_PROACTIVE=1 to collect observations (shadow only, nothing is shown)"}
	}
	p.refresh() // another process may have written since this one started
	since := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	actions := map[string]int{}
	if ds, err := p.store.All(); err == nil {
		for _, d := range ds {
			a := d.Action
			if a == "" {
				a = "unknown"
			}
			actions[a]++
		}
	}
	return ProactiveReport{
		Enabled:     true,
		Friction:    h.proactiveFriction(since),
		Patterns:    h.proactivePatterns(2, 2),
		Metrics:     h.proactiveMetrics(),
		Replay:      h.proactiveReplay(),
		Actions:     actions,
		Calibration: p.recalibrate(time.Now()),
		Log:         p.obsLog.Path(),
		Note:        "shadow mode: candidates are recorded and never shown",
	}
}
