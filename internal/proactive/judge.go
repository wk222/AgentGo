package proactive

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"strings"
)

// Action is what the system may do about a candidate.
type Action string

const (
	// ActionAbstain says nothing and does nothing. It is a real decision with a
	// recorded reason, not the absence of one: a system that never records
	// silence cannot tell "nothing was needed" from "we missed it".
	ActionAbstain Action = "abstain"
	// ActionAsk asks whether to do it. Used when the person's wish is uncertain
	// but acting would be cheap: asking is cheaper than a wrong action.
	ActionAsk Action = "ask"
	// ActionPrepare does the work in a sandbox and leaves it for review. Safe
	// when the work is reversible and the interruption is small.
	ActionPrepare Action = "prepare"
	// ActionDeliver interrupts with the result or proposal.
	ActionDeliver Action = "deliver"
	// ActionAct executes. Only for actions already granted as reversible.
	ActionAct Action = "act"
)

// Cost is what an action costs the person, in a unit that is comparable across
// candidates: seconds of attention plus a risk term. Keeping it explicit is
// what makes "do nothing" comparable to "say something" instead of a tie.
type Cost struct {
	// Interrupt is 1 (invisible, e.g. a digest) .. 5 (stops work).
	Interrupt int
	// ReviewSecs is how long the person must look at the result to judge it.
	ReviewSecs int
	// Risk is low | mid | high, mapped onto a seconds-equivalent below.
	Risk string
}

const (
	RiskLow  = "low"
	RiskMid  = "mid"
	RiskHigh = "high"
	// riskSeconds prices risk into the same unit as attention. The numbers are
	// a policy choice, not a measurement: a high-risk action costs what a
	// minute of the person's attention costs, because that is the size of the
	// review it should trigger. Re-tuning them changes behaviour and belongs in
	// the plan document, not in a model prompt.
	riskLowSeconds  = 0
	riskMidSeconds  = 20
	riskHighSeconds = 60
)

// Seconds is the whole cost in one unit.
func (c Cost) Seconds() float64 {
	s := float64(c.ReviewSecs)
	switch c.Interrupt {
	case 0, 1:
		// invisible or a digest line
	case 2, 3:
		s += 15
	case 4, 5:
		s += 60
	}
	switch strings.ToLower(strings.TrimSpace(c.Risk)) {
	case RiskMid:
		s += riskMidSeconds
	case RiskHigh:
		s += riskHighSeconds
	}
	return s
}

// Candidate is one thing the system is considering doing for the person.
//
// Can and Want are separate probabilities on purpose. Can is measurable with a
// verifier — the same task either passes its checks or it does not — so it can
// be calibrated well. Want is only learnable from what people accept and
// ignore. Collapsing them into one "should I intervene" score is what lets a
// system recommend something it cannot do, which costs more than silence.
type Candidate struct {
	// Key is what makes two candidates the same proposal. A pattern candidate
	// sets it to the pattern's signature, because its task text carries a
	// running count that changes every time the pattern recurs. Empty means the
	// task text itself is the identity.
	Key string
	// At is the candidate's event time, set by whoever produced it. A pattern
	// candidate takes the time its last correction happened (the moment a
	// continuously-running system could first have spoken, so the scan's own
	// schedule cannot move the replay window); a model candidate takes the
	// moment the model looked. Zero means "now" to the recorder.
	At int64
	// Task is the action in one line.
	Task string
	// SessionID is the conversation this candidate belongs to. A pattern seen
	// across several sessions has no single owner; it is recorded as "" so a
	// replay matches it against any session instead of one fabricated name.
	SessionID string
	// Evidence is where the inference came from: observation ids, session turns,
	// file paths. A candidate with no evidence must not be delivered, so the
	// judge treats an empty slice as an automatic abstain.
	Evidence []string
	// Can is the probability it can be done (0..1).
	Can float64
	// Want is the probability the person wants it (0..1).
	Want float64
	// BenefitSecs is the time it saves if the person wanted it and it worked.
	BenefitSecs float64
	// Cost is what acting costs them.
	Cost Cost
	// Reversible says whether acting can be undone.
	Reversible bool
}

// ID is the candidate's identity, stable across scans: the same proposal found
// again is the same proposal. It is also the anti-repetition rule — a system
// that re-proposes what it already proposed is the one people mute.
func (c Candidate) ID() string {
	key := c.Key
	if strings.TrimSpace(key) == "" {
		key = c.Task
	}
	key = strings.ToLower(strings.Join(strings.Fields(key), " "))
	sum := sha256.Sum256([]byte(key))
	return "c-" + hex.EncodeToString(sum[:])[:12]
}

// Decision is the judge's answer: what to do, why, and the numbers behind it.
type Decision struct {
	Action Action `json:"action"`
	Reason string `json:"reason"`
	// Utility is the expected net seconds of the chosen action. Negative means
	// the person is better off unsaved: the honest unit for "was this worth it".
	Utility float64 `json:"utility"`
	// Can, Want and CostSeconds echo the inputs so a replay can recalibrate
	// without the original candidate.
	Can         float64 `json:"can"`
	Want        float64 `json:"want"`
	CostSeconds float64 `json:"cost_seconds"`
}

// JudgeConfig holds the decision thresholds. They live here, in code an
// improver cannot reach, because a loop that can lower them will lower them.
type JudgeConfig struct {
	// MinEvidence is how many evidence references a candidate must carry.
	MinEvidence int
	// MinCan is the probability below which an action is not attempted at all,
	// however much the person might want it: promising what we cannot do is the
	// most expensive failure mode.
	MinCan float64
	// DeliverWant is the probability above which the person is asked or told.
	DeliverWant float64
	// AskWant is the lower bound for asking instead of acting: between AskWant
	// and DeliverWant, ask; below AskWant, stay quiet.
	AskWant float64
	// AutonomousWant is the probability an irreversible action needs before it
	// may run unattended. Irreversible work always needs more certainty.
	AutonomousWant float64
}

// DefaultJudgeConfig is the starting policy. Every number is a guess with a
// reason, and the plan document says which measurement should move it.
func DefaultJudgeConfig() JudgeConfig {
	return JudgeConfig{
		MinEvidence:    1,
		MinCan:         0.5,
		DeliverWant:    0.6,
		AskWant:        0.35,
		AutonomousWant: 0.9,
	}
}

// Judge decides what to do with a candidate.
//
// The rule is an expected-value comparison against doing nothing, not a
// checklist: doing nothing is worth zero seconds, and an action is worth
// Benefit * Can * Want minus its cost. That is why silence wins by default
// whenever any factor is small — which is the correct bias for an assistant
// that is always running in the background.
func Judge(c Candidate, cfg JudgeConfig) Decision {
	d := Decision{Can: c.Can, Want: c.Want, CostSeconds: c.Cost.Seconds()}

	if len(c.Evidence) < cfg.MinEvidence {
		d.Action, d.Reason = ActionAbstain, "no evidence: an inference without a reference is a guess"
		return d
	}
	if strings.TrimSpace(c.Task) == "" {
		d.Action, d.Reason = ActionAbstain, "nothing to propose"
		return d
	}
	if c.Can < cfg.MinCan {
		d.Action = ActionAbstain
		d.Reason = "cannot do it reliably; recommending what we cannot do costs more than silence"
		d.Utility = 0
		d.CostSeconds = c.Cost.Seconds()
		return d
	}

	gain := c.BenefitSecs * c.Can * c.Want
	net := gain - d.CostSeconds
	d.Utility = net

	switch {
	case net <= 0:
		d.Action = ActionAbstain
		d.Reason = "expected gain does not cover the interruption"
	case c.Want >= cfg.DeliverWant && net > 0:
		d.Action = ActionDeliver
		d.Reason = "wanted and worth the interruption"
	case c.Want >= cfg.AskWant:
		// Asking is cheaper than doing the wrong thing, and its cost is the
		// question rather than the work.
		askCost := Cost{Interrupt: 2, ReviewSecs: 10, Risk: RiskLow}.Seconds()
		if c.BenefitSecs*c.Can*c.Want > askCost {
			d.Action = ActionAsk
			d.Reason = "want is uncertain; asking is cheaper than acting on a guess"
			d.Utility = c.BenefitSecs*c.Can*c.Want - askCost
			d.CostSeconds = askCost
		} else {
			d.Action = ActionAbstain
			d.Reason = "not worth even a question"
		}
	default:
		d.Action = ActionAbstain
		d.Reason = "the person probably does not want this"
	}
	if d.Action != ActionAbstain && d.Action != ActionAsk && !c.Reversible && c.Want < cfg.AutonomousWant {
		d.Action = ActionAsk
		d.Reason = "irreversible work needs more certainty than this; asking instead"
	}
	return d
}

// Calibration is a probability estimate's track record. It is the only way to
// know whether "70%" means anything coming from this system.
type Calibration struct {
	N     int     `json:"n"`
	Brier float64 `json:"brier"`
	// Buckets maps a predicted-probability decile ("0","1",..,"9") to the count
	// of predictions in it and the fraction that came true. ECE is computed from
	// these by hand rather than stored, so the buckets stay auditable.
	Buckets map[string]Bucket `json:"buckets"`
}

// Bucket is one decile of predicted probability.
type Bucket struct {
	N         int     `json:"n"`
	Predicted float64 `json:"predicted"`
	Actual    float64 `json:"actual"`
}

// Add folds one prediction/outcome pair into the calibration.
func (c *Calibration) Add(predicted float64, happened bool) {
	if c == nil {
		return
	}
	if c.Buckets == nil {
		c.Buckets = map[string]Bucket{}
	}
	predicted = math.Max(0, math.Min(1, predicted))
	actual := 0.0
	if happened {
		actual = 1
	}
	c.N++
	c.Brier += (predicted - actual) * (predicted - actual)
	key := decileKey(predicted)
	b := c.Buckets[key]
	b.N++
	b.Predicted += predicted
	b.Actual += actual
	c.Buckets[key] = b
}

// ECE is the expected calibration error over the buckets, weighted by size.
func (c *Calibration) ECE() float64 {
	if c == nil || c.N == 0 {
		return 0
	}
	var sum float64
	for _, b := range c.Buckets {
		if b.N == 0 {
			continue
		}
		diff := b.Predicted/float64(b.N) - b.Actual/float64(b.N)
		if diff < 0 {
			diff = -diff
		}
		sum += diff * float64(b.N)
	}
	return sum / float64(c.N)
}

// MeanBrier is the per-prediction Brier score.
func (c *Calibration) MeanBrier() float64 {
	if c == nil || c.N == 0 {
		return 0
	}
	return c.Brier / float64(c.N)
}

func decileKey(p float64) string {
	i := int(p * 10)
	if i > 9 {
		i = 9
	}
	if i < 0 {
		i = 0
	}
	return string(rune('0' + i))
}
