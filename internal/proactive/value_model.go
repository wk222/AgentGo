package proactive

import (
	"fmt"
	"strings"
	"time"
)

// Branch is the 3-way intervention outcome from the Value Model.
type Branch string

const (
	BranchSilence    Branch = "silence"
	BranchRecommend  Branch = "recommend"
	BranchAutonomous Branch = "autonomous"
)

// TimingContext supplies real-time interruption cost modifiers.
type TimingContext struct {
	OSIdleSecs      int
	InFullscreen    bool
	JustSwitchedApp bool
	InQuietHours    bool
}

// InterventionDecision captures the final 3-way policy decision alongside timing cost and expiry.
type InterventionDecision struct {
	Decision
	Branch               Branch  `json:"branch"`
	EffectiveCostSeconds float64 `json:"effective_cost_seconds"`
	TimingNote           string  `json:"timing_note,omitempty"`
	Expired              bool    `json:"expired,omitempty"`
}

// EvaluateIntervention combines base Judge utility, timing sensitivity, expiry, and safety gates
// into Silence / Recommend / Autonomous Execution.
func EvaluateIntervention(
	task DiscoveredTask,
	timing TimingContext,
	cfg JudgeConfig,
	autoAllowed bool,
	now time.Time,
) InterventionDecision {
	if task.ExpiresAt > 0 && now.Unix() > task.ExpiresAt {
		return InterventionDecision{
			Decision: Decision{
				Action:      ActionAbstain,
				Reason:      "opportunity expired before intervention",
				Can:         task.Can,
				Want:        task.Want,
				CostSeconds: task.Cost.Seconds(),
			},
			Branch:               BranchSilence,
			EffectiveCostSeconds: task.Cost.Seconds(),
			TimingNote:           "expired",
			Expired:              true,
		}
	}

	c := task.Candidate
	baseCost := c.Cost.Seconds()
	var notes []string
	extraReview := 0

	if timing.InQuietHours && c.Cost.Interrupt >= 3 {
		extraReview += 120
		notes = append(notes, "quiet_hours:+120s")
	}
	if timing.InFullscreen {
		extraReview += 90
		notes = append(notes, "fullscreen:+90s")
	} else if !timing.JustSwitchedApp && timing.OSIdleSecs >= 0 && timing.OSIdleSecs < 2 {
		extraReview += 45
		notes = append(notes, "typing_burst:+45s")
	} else if timing.JustSwitchedApp || (timing.OSIdleSecs >= 3 && timing.OSIdleSecs <= 30) {
		// Task-switch boundary lowers cognitive switch penalty.
		if c.Cost.Interrupt > 1 {
			c.Cost.Interrupt--
			notes = append(notes, "boundary_window:-interrupt")
		}
	}
	c.Cost.ReviewSecs += extraReview

	// Adjust candidate ReviewSecs so Judge evaluates net gain with true timing cost.
	d := Judge(c, cfg)
	effCost := d.CostSeconds

	res := InterventionDecision{
		Decision:             d,
		EffectiveCostSeconds: effCost,
		TimingNote:           fmt.Sprintf("base=%.0fs %s", baseCost, strings.Join(notes, ",")),
	}
	if d.Action == ActionAbstain {
		res.Branch = BranchSilence
		return res
	}

	canAutonomous := autoAllowed &&
		task.ActionKind == "autonomous" &&
		task.Reversible &&
		task.Can >= 0.85 &&
		task.Want >= 0.80 &&
		strings.EqualFold(task.Cost.Risk, RiskLow) &&
		d.Utility > 0

	if canAutonomous {
		res.Action = ActionAct
		res.Reason = "reversible low-risk task with high confidence and positive net utility"
		res.Branch = BranchAutonomous
		return res
	}

	res.Branch = BranchRecommend
	return res
}
