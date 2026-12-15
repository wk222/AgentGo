package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

// Approval friction answers one question: how often does this runtime stop to ask a
// person, and how long does it wait when it does? A policy can look relaxed on paper,
// with few tools marked approval-required, and still interrupt on every edit. The count
// that matters is prompts per session, and nothing measured it.
//
// It is also what decides whether a change helped. "Editing a file no longer asks" is
// a claim; prompts_per_session going from 14 to 2 is evidence.

// FrictionWindow bounds a measurement. Since is unix seconds; 0 means no lower bound.
type FrictionWindow struct {
	Since int64
	Until int64
}

// WindowSince is the window covering the last d. d <= 0 means the whole log.
func WindowSince(d time.Duration) FrictionWindow {
	if d <= 0 {
		return FrictionWindow{}
	}
	return FrictionWindow{Since: time.Now().Add(-d).Unix()}
}

// ToolFriction is one tool's share of the interruption cost.
type ToolFriction struct {
	Tool string `json:"tool"`
	// Asked is how many approval requests were created for this tool.
	Asked int `json:"asked"`
	// Approved and Rejected are how the person answered.
	Approved int `json:"approved"`
	Rejected int `json:"rejected"`
	// NeverAnswered is how many were still pending. A high number is not friction but
	// a stuck queue, and it needs a different fix: the request may never have reached
	// a surface a person looks at.
	NeverAnswered int `json:"never_answered"`
	// WaitedMS is the total time between asking and answering, over answered prompts.
	WaitedMS int64 `json:"waited_ms"`
	// MedianWaitMS is the typical wait. The total alone hides the shape: ten answers at
	// 2s and one at 20 minutes share a total with eleven at 2 minutes.
	MedianWaitMS int64 `json:"median_wait_ms"`
	// MaxWaitMS is the worst single wait.
	MaxWaitMS int64 `json:"max_wait_ms"`
}

// SurfaceFriction is the same accounting per operation surface (hostShell, fileEdit,
// computer, mcp, ...), because a policy is configured per surface. A tool table says
// what to whitelist; a surface table says which setting is wrong.
type SurfaceFriction struct {
	Surface string `json:"surface"`
	Asked   int    `json:"asked"`
	// Skipped is how many calls shadow mode says the relaxed policy would have let
	// through without asking: the size of the win a policy change would buy, measured
	// on real work instead of guessed.
	Skipped int `json:"skipped"`
}

// FrictionReport is one measurement over one window.
type FrictionReport struct {
	Window FrictionWindow `json:"window"`
	// Sessions is how many conversations had at least one prompt. Prompts per session
	// is the headline: it is what "it interrupted me a lot" actually means.
	Sessions int `json:"sessions"`
	// Prompts is every approval asked for, answered or not.
	Prompts int `json:"prompts"`
	// AnsweredPrompts is how many of those a person actually resolved.
	AnsweredPrompts int `json:"answered_prompts"`
	Approved        int `json:"approved"`
	Rejected        int `json:"rejected"`
	// Remembered is calls that ran under an earlier answer (session memory or a saved
	// pattern rule). These are the prompts that were avoided: the machinery worked.
	Remembered int `json:"remembered"`
	// Denied is calls refused without asking (static policy, or inside execute_code
	// where no person can be asked). Not prompts, but they do stop work.
	Denied int `json:"denied"`
	// WaitedMS is the total time spent waiting for a person, over answered prompts.
	WaitedMS int64 `json:"waited_ms"`
	// ShadowWouldSkip is how many calls shadow mode says the relaxed policy would have
	// let through. 0 when shadow mode was off.
	ShadowWouldSkip int `json:"shadow_would_skip"`

	ByTool    []ToolFriction    `json:"by_tool"`
	BySurface []SurfaceFriction `json:"by_surface"`
	// Notes carries what the numbers cannot say alone, e.g. that there are no rows yet
	// so every count is 0 for lack of data rather than lack of friction.
	Notes []string `json:"notes,omitempty"`

	// answerWaits is every answered prompt's wait, kept unexported so it stays out of
	// the JSON: the per-tool medians are the reported form, and this is only input to
	// AnswerMedianWaitMS.
	answerWaits []int64
}

// AnswerMedianWaitMS is the typical wait over all answered prompts. It uses the
// individual waits, not an average of per-tool medians, which would weight a tool
// asked once the same as a tool asked twenty times.
func (r FrictionReport) AnswerMedianWaitMS() int64 {
	return median(r.answerWaits)
}

// PromptsPerSession is the headline number. It is 0 when no session was touched,
// because a rate with no denominator is not a rate.
func (r FrictionReport) PromptsPerSession() float64 {
	if r.Sessions == 0 {
		return 0
	}
	return float64(r.Prompts) / float64(r.Sessions)
}

// frictionRow is one approval reduced to what the report needs. The tool name lives in
// metadata rather than a column, so it is pulled out here instead of with
// json_extract in SQL, which would tie this to a particular SQLite build.
type frictionRow struct {
	tool       string
	session    string
	status     string
	createdAt  int64
	resolvedAt sql.NullInt64
}

// ApprovalFriction measures how much this runtime interrupts a person over a window.
// It reads the approvals table rather than the audit log because only that table has
// both timestamps: the audit log records the decision but not how long it took.
//
// The result is a report, not a verdict. Nothing here changes a policy.
func (q *ApprovalQueue) ApprovalFriction(ctx context.Context, w FrictionWindow) (FrictionReport, error) {
	rep := FrictionReport{Window: w, ByTool: []ToolFriction{}, BySurface: []SurfaceFriction{}}
	if q == nil || q.db == nil {
		rep.Notes = append(rep.Notes, "no approval queue; nothing to measure")
		return rep, nil
	}

	rows, err := q.approvalFrictionRows(ctx, w)
	if err != nil {
		return rep, err
	}

	byTool := map[string]*ToolFriction{}
	waits := map[string][]int64{}
	sessions := map[string]struct{}{}

	for _, r := range rows {
		name := r.tool
		if name == "" {
			name = "(unknown)"
		}
		tf := byTool[name]
		if tf == nil {
			tf = &ToolFriction{Tool: name}
			byTool[name] = tf
		}
		tf.Asked++
		rep.Prompts++

		// Count the session even when the prompt is still pending: a session that was
		// interrupted and never answered still interrupted the person.
		if r.session != "" {
			sessions[r.session] = struct{}{}
		}

		switch r.status {
		case "approved":
			tf.Approved++
			rep.Approved++
			rep.AnsweredPrompts++
		case "rejected":
			tf.Rejected++
			rep.Rejected++
			rep.AnsweredPrompts++
		default:
			tf.NeverAnswered++
		}

		if r.resolvedAt.Valid && r.createdAt > 0 {
			d := (r.resolvedAt.Int64 - r.createdAt) * 1000
			if d < 0 {
				// The clock moved backwards (restored database, DST jump). A negative
				// wait is not a measurement, and counting it would under-report.
				d = 0
			}
			tf.WaitedMS += d
			rep.WaitedMS += d
			if d > tf.MaxWaitMS {
				tf.MaxWaitMS = d
			}
			waits[name] = append(waits[name], d)
			rep.answerWaits = append(rep.answerWaits, d)
		}
	}
	rep.Sessions = len(sessions)

	for name, tf := range byTool {
		tf.MedianWaitMS = median(waits[name])
		rep.ByTool = append(rep.ByTool, *tf)
	}
	// Most-bothersome first: a long tail of one-off prompts is not the problem, the
	// tool that asks ten times a session is.
	sort.Slice(rep.ByTool, func(i, j int) bool {
		if rep.ByTool[i].Asked != rep.ByTool[j].Asked {
			return rep.ByTool[i].Asked > rep.ByTool[j].Asked
		}
		return rep.ByTool[i].Tool < rep.ByTool[j].Tool
	})

	rep.BySurface = q.surfaceFriction(ctx, w, byTool)

	if err := q.frictionAuditCounts(ctx, w, &rep); err != nil {
		rep.Notes = append(rep.Notes, "audit counts unavailable: "+err.Error())
	}
	if rep.Prompts == 0 && len(rep.Notes) == 0 {
		rep.Notes = append(rep.Notes, "no approval requests in this window: either nothing needed one, or the window is empty")
	}
	if rep.ShadowWouldSkip > 0 {
		rep.Notes = append(rep.Notes, fmt.Sprintf(
			"shadow mode observed %d call(s) the relaxed policy would have let through without asking", rep.ShadowWouldSkip))
	}
	return rep, nil
}

// approvalFrictionRows reads every approval in the window.
func (q *ApprovalQueue) approvalFrictionRows(ctx context.Context, w FrictionWindow) ([]frictionRow, error) {
	query := `SELECT status, created_at, resolved_at, metadata FROM approvals WHERE created_at >= ?`
	args := []any{w.Since}
	if w.Until > 0 {
		query += ` AND created_at <= ?`
		args = append(args, w.Until)
	}
	query += ` ORDER BY created_at DESC`

	rows, err := q.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []frictionRow
	for rows.Next() {
		var status string
		var createdAt int64
		var resolvedAt sql.NullInt64
		var metaRaw sql.NullString
		if err := rows.Scan(&status, &createdAt, &resolvedAt, &metaRaw); err != nil {
			return nil, err
		}
		r := frictionRow{status: status, createdAt: createdAt, resolvedAt: resolvedAt}
		if metaRaw.Valid && metaRaw.String != "" {
			var meta map[string]any
			if json.Unmarshal([]byte(metaRaw.String), &meta) == nil {
				if v, ok := meta["tool_name"].(string); ok {
					r.tool = v
				}
				if v, ok := meta["session_id"].(string); ok {
					r.session = v
				}
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// surfaceFriction groups the same prompts by operation surface and adds the shadow
// count, because the surface is where a policy change would land.
func (q *ApprovalQueue) surfaceFriction(ctx context.Context, w FrictionWindow, byTool map[string]*ToolFriction) []SurfaceFriction {
	out := map[string]*SurfaceFriction{}
	get := func(name string) *SurfaceFriction {
		if sf := out[name]; sf != nil {
			return sf
		}
		sf := &SurfaceFriction{Surface: name}
		out[name] = sf
		return sf
	}
	for name, tf := range byTool {
		get(string(SurfaceOf(name))).Asked += tf.Asked
	}
	// A shadow observation is recorded as its own audit action, never mixed into a
	// decision, so it is read separately rather than from the approvals table.
	if q != nil && q.db != nil {
		query := `SELECT tool_name, COUNT(*) FROM governance_audit_log
			WHERE action = 'shadow_would_skip' AND timestamp >= ?`
		args := []any{w.Since}
		if w.Until > 0 {
			query += ` AND timestamp <= ?`
			args = append(args, w.Until)
		}
		query += ` AND tool_name IS NOT NULL GROUP BY tool_name`
		if rows, err := q.db.QueryContext(ctx, query, args...); err == nil {
			for rows.Next() {
				var name string
				var n int
				if rows.Scan(&name, &n) == nil && name != "" {
					get(string(SurfaceOf(name))).Skipped += n
				}
			}
			rows.Close()
		}
	}
	// Only surfaces that were involved: a table of seven zeros says nothing.
	list := make([]SurfaceFriction, 0, len(out))
	for _, sf := range out {
		if sf.Asked == 0 && sf.Skipped == 0 {
			continue
		}
		list = append(list, *sf)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Asked != list[j].Asked {
			return list[i].Asked > list[j].Asked
		}
		return list[i].Surface < list[j].Surface
	})
	return list
}

// frictionAuditCounts adds the numbers only the audit log has: calls remembered under
// an earlier answer, calls denied without asking, and shadow observations.
func (q *ApprovalQueue) frictionAuditCounts(ctx context.Context, w FrictionWindow, rep *FrictionReport) error {
	if q == nil || q.db == nil {
		return nil
	}
	rows, err := q.db.QueryContext(ctx, `
		SELECT action, COUNT(*) FROM governance_audit_log
		WHERE timestamp >= ? AND (? = 0 OR timestamp <= ?)
		AND action IN ('approval_remembered','policy_deny','execution_deny','validator_deny')
		GROUP BY action
	`, w.Since, w.Until, w.Until)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var action string
		var n int
		if err := rows.Scan(&action, &n); err != nil {
			return err
		}
		switch action {
		case "approval_remembered":
			rep.Remembered += n
		case "policy_deny", "execution_deny", "validator_deny":
			rep.Denied += n
		}
	}
	return rows.Err()
}

// median returns the middle value of xs, or 0 for none. The input is not modified.
func median(xs []int64) int64 {
	if len(xs) == 0 {
		return 0
	}
	cp := make([]int64, len(xs))
	copy(cp, xs)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	mid := len(cp) / 2
	if len(cp)%2 == 1 {
		return cp[mid]
	}
	return (cp[mid-1] + cp[mid]) / 2
}
