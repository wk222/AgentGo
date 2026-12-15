package proactive

import (
	"sort"
	"time"
)

// Calibration turns shadow candidates plus what the person did afterwards into
// (prediction, outcome) pairs, so "70%" can be checked against what happened.
//
// There are two predictions and they get two different, differently weak,
// labels. Neither is ground truth, and the report says so:
//
//	Want — the person later asked for this themselves (inside ReplayWindow).
//	       A candidate nobody asked for after the window is a "no". "No ask" is
//	       not "did not want it", only "did not ask in time", which is why a
//	       candidate whose window is still open is pending, never a no.
//	Can  — the turn started by that later ask finished with no correction in
//	       it. A clean turn is a proxy for "the agent can do this kind of
//	       thing", not proof the work was right, and it exists only for the
//	       candidates people asked for — the tasks they already believed the
//	       agent could do. It is biased upward; treat it as a floor on how
//	       over-confident the model is, not a measurement of how good it is.

// MinCalibrationN is how many resolved pairs a calibration needs before it may
// change a prediction. Below it, Adjust is the identity: a correction learned
// from five points is noise wearing a number.
const MinCalibrationN = 20

// cleanWindow bounds the aftermath attributed to one turn: whatever the person
// corrected between their ask and their next ask, but no longer than this.
const cleanWindow = 6 * time.Hour

// Calibrations is both tracks plus the bookkeeping that explains them.
type Calibrations struct {
	Want Calibration `json:"want"`
	Can  Calibration `json:"can"`
	// Resolved is how many candidates have an outcome (asked-for, or
	// unmatched after the whole window).
	Resolved int `json:"resolved"`
	// Pending is candidates still inside their window with no match yet:
	// excluded, because silence so far is not evidence of a no.
	Pending int `json:"pending"`
	// CanLabelled is the matched candidates whose following turn finished, the
	// only ones that give Can a label.
	CanLabelled int `json:"can_labelled"`
}

// Calibrate reads outcomes from a replay. now fixes which windows are closed.
func Calibrate(reps []Replay, obs []Observation, now time.Time) Calibrations {
	var out Calibrations
	for _, r := range reps {
		c := r.Candidate
		matched := r.LaterAsk != nil
		if !matched && now.Sub(time.Unix(c.At, 0)) < ReplayWindow {
			out.Pending++
			continue
		}
		out.Resolved++
		out.Want.Add(c.Want, matched)
		if !matched {
			continue
		}
		if clean, known := CleanTurn(*r.LaterAsk, obs); known {
			out.CanLabelled++
			out.Can.Add(c.Can, clean)
		}
	}
	return out
}

// CalibrateWithVerdicts folds explicit user verdicts on non-shadow deliveries
// into Want calibration alongside replay results.
func CalibrateWithVerdicts(reps []Replay, deliveries []Delivery, obs []Observation, now time.Time) Calibrations {
	out := Calibrate(reps, obs, now)
	seen := make(map[string]bool, len(reps))
	for _, r := range reps {
		if r.Candidate.ID != "" && r.LaterAsk != nil {
			seen[r.Candidate.ID] = true
		}
	}
	for _, d := range deliveries {
		if d.Stage == StageRecord || d.ID == "" || seen[d.ID] {
			continue
		}
		switch d.Verdict {
		case "accepted":
			out.Resolved++
			out.Want.Add(d.Want, true)
		case "rejected":
			out.Resolved++
			out.Want.Add(d.Want, false)
		}
	}
	return out
}

// CleanTurn reports whether the turn the person started with ask ended with no
// correction. known is false when the turn is not seen to have finished (no
// finished-turn observation in its window), in which case there is no label —
// not a clean one.
//
// The window is from the ask to the person's next ask in the same session, at
// most cleanWindow. The thing a person does right after a turn is ask again or
// undo it, so everything corrected before the next ask is the turn's aftermath:
// that is what lets a rollback made after the turn ended still count against it.
func CleanTurn(ask Observation, obs []Observation) (clean, known bool) {
	end := ask.At + int64(cleanWindow/time.Second)
	for _, o := range obs {
		if o.Kind == KindUserAsked && o.SessionID == ask.SessionID && o.At > ask.At && o.At < end {
			end = o.At
		}
	}
	finished := false
	for _, o := range obs {
		if o.Kind != KindTurnEnded || o.SessionID != ask.SessionID {
			continue
		}
		if ask.TurnID != "" && o.TurnID == ask.TurnID {
			finished = true
			break
		}
		if ask.TurnID == "" && o.At >= ask.At && o.At <= end {
			finished = true
			break
		}
	}
	if !finished {
		return false, false
	}
	for _, o := range obs {
		if o.SessionID != ask.SessionID || o.At < ask.At || o.At >= end {
			continue
		}
		switch o.Kind {
		case KindSteer, KindApprovalRejected, KindRollback, KindGateHit, KindTaskFailed:
			return false, true
		}
	}
	return true, true
}

// Adjust maps a raw prediction to what this system's track record says that
// kind of prediction is worth: the observed frequency in the prediction's decile,
// shrunk toward the prediction itself by priorStrength pseudo-observations, so a
// sparse bucket moves it a little and a populated one moves it a lot. Below
// MinCalibrationN it is the identity.
func (c *Calibration) Adjust(p float64) float64 {
	if c == nil || c.N < MinCalibrationN {
		return p
	}
	const priorStrength = 5.0
	b := c.Buckets[decileKey(p)]
	return (b.Actual + priorStrength*p) / (float64(b.N) + priorStrength)
}

// Ready reports whether the calibration has enough pairs to be believed.
func (c *Calibration) Ready() bool { return c != nil && c.N >= MinCalibrationN }

// BucketRows lists the populated deciles in order, for a report that shows the
// reader the table the ECE came from rather than only its summary.
func (c *Calibration) BucketRows() []BucketRow {
	if c == nil {
		return nil
	}
	keys := make([]string, 0, len(c.Buckets))
	for k := range c.Buckets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	rows := make([]BucketRow, 0, len(keys))
	for _, k := range keys {
		b := c.Buckets[k]
		if b.N == 0 {
			continue
		}
		rows = append(rows, BucketRow{
			Decile: k, N: b.N,
			Predicted: b.Predicted / float64(b.N), Actual: b.Actual / float64(b.N),
		})
	}
	return rows
}

// BucketRow is one decile with its means.
type BucketRow struct {
	Decile    string  `json:"decile"`
	N         int     `json:"n"`
	Predicted float64 `json:"predicted"`
	Actual    float64 `json:"actual"`
}
