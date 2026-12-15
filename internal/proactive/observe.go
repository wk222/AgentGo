// Package proactive turns the sessions this runtime already has into signals
// about what a person needs next, and decides whether saying so is worth the
// interruption.
//
// It is deliberately built on observations the runtime already makes — a turn
// the person sent, an instruction injected mid-run, an approval they refused, a
// change they rolled back, a gate that caught an unfinished job. Every one of
// those is a stronger signal than a screenshot, costs no new permission, and is
// already stored. Screen capture (what Coco and GUM need) is the last stage, not
// the first, because it needs permissions, a VLM budget and a privacy story that
// a desktop agent cannot ship in an evening.
//
// The package holds three separate judgements, because collapsing them is the
// mistake every open-source proactive agent makes:
//
//	Observe  — what happened, from events the runtime already has.
//	Judge    — should we act, and would acting help? Can and Want stay apart.
//	Deliver  — how loud. The ladder starts at "record it" and ends at action.
//
// Nothing here writes to the agent's editable surface: the thresholds, the
// delivery ladder and the metrics are outside what an improver may tune. A
// system that can widen its own interruptions will optimise toward talking.
package proactive

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// Kind is what the person did, from the strongest evidence to the weakest.
// Order matters: a rolled-back change says more than a message, and a refusal
// says more than silence.
type Kind string

const (
	// KindSteer is an instruction injected while the agent was working: the
	// person redirected it, so the original plan was wrong in a way they could
	// see before it finished. This is the highest-signal correction there is.
	KindSteer Kind = "steer"
	// KindApprovalRejected is a refused tool call. The person looked at what the
	// agent was about to do and said no.
	KindApprovalRejected Kind = "approval_rejected"
	// KindRollback is a workspace or turn checkpoint restored: the work was
	// undone.
	KindRollback Kind = "rollback"
	// KindGateHit is a completion gate that caught a job that was not done.
	KindGateHit Kind = "gate_hit"
	// KindTaskFailed is a turn or task that ended in an error.
	KindTaskFailed Kind = "task_failed"
	// KindTurnEnded is an ordinary finished turn: the weakest signal, but it is
	// what says how much the person actually works with the agent.
	KindTurnEnded Kind = "turn_ended"
	// KindUserAsked is the person asking for something explicitly. It is not a
	// correction, it is the ground truth a replay uses to decide whether a
	// candidate was real: did they later ask for exactly this?
	KindUserAsked Kind = "user_asked"
	// KindOpenLoop is an unresolved commitment or deferred follow-up mentioned
	// in conversation (e.g. "tomorrow", "after tests finish", "remind me").
	KindOpenLoop Kind = "open_loop"
	// KindWorkspaceSignal records non-intrusive work-state changes (background
	// job completion/failure, cron summary, trigger hit, dirty workspace).
	KindWorkspaceSignal Kind = "workspace_signal"
)

// Observation is one thing that happened, in the runtime's own terms.
//
// It carries no model output: everything here is a fact the runtime recorded
// before any model looked at it. That is what lets a replay run months later
// and still be honest.
type Observation struct {
	ID        string `json:"id"`
	At        int64  `json:"at"`
	Kind      Kind   `json:"kind"`
	SessionID string `json:"session_id"`
	TurnID    string `json:"turn_id,omitempty"`
	// Text is the person's own words when the observation has them (a steer, a
	// question, a refusal reason). Never model text.
	Text string `json:"text,omitempty"`
	// Subject is what the observation is about: a tool name, a file, a task.
	Subject string `json:"subject,omitempty"`
	// Detail is free-form structured context the source has, kept as strings so
	// a replay can read it without the original types.
	Detail map[string]string `json:"detail,omitempty"`
}

// observationSeq makes two events in the same nanosecond still distinct.
var observationSeq atomic.Uint64

// NewObservation fills in the time and, when the source gave none, a unique id.
//
// Identity belongs to the source, not to the content. A content hash looks like
// a free dedupe but it cannot tell "the same event delivered twice" from "the
// person did the same thing twice": three turns finishing in one session hash to
// one observation, and the per-turn rate every report divides by is silently
// wrong. A source that can be delivered twice (a turn has a run id, an approval
// has an approval id) sets ID itself and is deduped exactly; everything else is
// a distinct event because it happened at a distinct moment.
func NewObservation(o Observation) Observation {
	if o.At == 0 {
		o.At = time.Now().Unix()
	}
	if o.ID == "" {
		h := sha256.New()
		for _, part := range []string{string(o.Kind), o.SessionID, o.TurnID, o.Text, o.Subject} {
			h.Write([]byte(part))
			h.Write([]byte{0})
		}
		fmt.Fprintf(h, "%d/%d", time.Now().UnixNano(), observationSeq.Add(1))
		o.ID = hex.EncodeToString(h.Sum(nil))[:16]
	}
	return o
}

// Friction is the count that says whether the agent is annoying or useful. It
// is computed from observations, not from what the model says about itself.
type Friction struct {
	Steers             int `json:"steers"`
	ApprovalRejections int `json:"approval_rejections"`
	Rollbacks          int `json:"rollbacks"`
	GateHits           int `json:"gate_hits"`
	TaskFailures       int `json:"task_failures"`
	Turns              int `json:"turns"`

	// PerTurn is the number of corrections the person made divided by the number
	// of turns: how often the agent had to be redirected. It is the one number
	// that compares two harnesses of different lengths fairly.
	PerTurn float64 `json:"per_turn"`
}

// SumFriction reduces a window of observations.
func SumFriction(obs []Observation) Friction {
	var f Friction
	for _, o := range obs {
		switch o.Kind {
		case KindSteer:
			f.Steers++
		case KindApprovalRejected:
			f.ApprovalRejections++
		case KindRollback:
			f.Rollbacks++
		case KindGateHit:
			f.GateHits++
		case KindTaskFailed:
			f.TaskFailures++
		case KindTurnEnded:
			f.Turns++
		}
	}
	corrections := f.Steers + f.ApprovalRejections + f.Rollbacks
	if f.Turns > 0 {
		f.PerTurn = float64(corrections) / float64(f.Turns)
	}
	return f
}

// Correction is one steer, refusal or rollback reduced to what a candidate
// generator needs: what the person objected to.
type Correction struct {
	Observation Observation
	// Objection is the tool, file or task the person corrected.
	Objection string
}

// Corrections filters observations down to the ones that say "not like that".
// These are the seeds a proactive suggestion is built from: the agent does not
// have to guess what annoyed the person, it was recorded.
func Corrections(obs []Observation) []Correction {
	out := make([]Correction, 0, len(obs))
	for _, o := range obs {
		switch o.Kind {
		case KindSteer, KindApprovalRejected, KindRollback:
			out = append(out, Correction{Observation: o, Objection: nonEmpty(o.Subject, o.Text)})
		}
	}
	return out
}

// Signature is a stable, coarse key for "the same kind of correction": the kind
// plus the objection with whitespace collapsed and case folded. Two sessions
// that were both corrected about the same tool produce the same signature,
// which is what makes a pattern visible without a model.
func Signature(c Correction) string {
	obj := strings.ToLower(strings.Join(strings.Fields(c.Objection), " "))
	if len([]rune(obj)) > 80 {
		obj = string([]rune(obj)[:80])
	}
	return string(c.Observation.Kind) + "|" + obj
}

// Pattern is a correction signature seen more than once: a candidate lesson.
type Pattern struct {
	Signature string   `json:"signature"`
	Kind      Kind     `json:"kind"`
	Objection string   `json:"objection"`
	Count     int      `json:"count"`
	Sessions  []string `json:"sessions"`
	// IDs are the observations the pattern was counted from: the evidence a
	// candidate cites, so anyone can open the log and see what it was built on.
	IDs     []string `json:"ids,omitempty"`
	FirstAt int64    `json:"first_at"`
	LastAt  int64    `json:"last_at"`
}

// FindPatterns groups corrections by signature and keeps the ones seen at least
// minCount times in at least minSessions different sessions. Requiring several
// sessions is what separates "this person once said no to bash" from "this
// person keeps saying no to bash".
func FindPatterns(obs []Observation, minCount, minSessions int) []Pattern {
	if minCount < 2 {
		minCount = 2
	}
	if minSessions < 1 {
		minSessions = 1
	}
	byKey := map[string]*Pattern{}
	sessions := map[string]map[string]bool{}
	for _, c := range Corrections(obs) {
		sig := Signature(c)
		p := byKey[sig]
		if p == nil {
			p = &Pattern{Signature: sig, Kind: c.Observation.Kind, Objection: c.Objection,
				FirstAt: c.Observation.At, LastAt: c.Observation.At}
			byKey[sig] = p
			sessions[sig] = map[string]bool{}
		}
		p.Count++
		p.IDs = append(p.IDs, c.Observation.ID)
		if c.Observation.At < p.FirstAt {
			p.FirstAt = c.Observation.At
		}
		if c.Observation.At > p.LastAt {
			p.LastAt = c.Observation.At
		}
		if c.Observation.SessionID != "" {
			sessions[sig][c.Observation.SessionID] = true
		}
	}
	out := make([]Pattern, 0, len(byKey))
	for sig, p := range byKey {
		if p.Count < minCount || len(sessions[sig]) < minSessions {
			continue
		}
		for s := range sessions[sig] {
			p.Sessions = append(p.Sessions, s)
		}
		sort.Strings(p.Sessions)
		out = append(out, *p)
	}
	// Map order is random; a report that reorders itself between runs cannot be
	// diffed and a candidate built from an unstable list cannot be compared.
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		if out[i].LastAt != out[j].LastAt {
			return out[i].LastAt > out[j].LastAt
		}
		return out[i].Signature < out[j].Signature
	})
	return out
}

func nonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
