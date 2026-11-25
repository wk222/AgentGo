package governance

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
)

const executionSchema = `
CREATE TABLE IF NOT EXISTS governance_daily_budget (
 day TEXT PRIMARY KEY, units INTEGER NOT NULL DEFAULT 0 CHECK(units>=0));
CREATE TABLE IF NOT EXISTS governance_tool_starts (
 id TEXT PRIMARY KEY, execution_id TEXT NOT NULL, tool_name TEXT NOT NULL,
 started_at INTEGER NOT NULL, day TEXT NOT NULL, units INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_governance_starts_scope
 ON governance_tool_starts(execution_id,tool_name,started_at);
`

// Keep the existing ten-minute call window, now shared across middleware
// constructions and persisted across checkpoint/process restart.
const executionWindow = 10 * time.Minute

// recentCalls counts how many times one tool ran in this run. It drives the
// per-tool rate limit, which is about volume: "this tool has been called 20
// times" is worth a cap whatever the arguments were.
func (q *ApprovalQueue) recentCalls(ctx context.Context, root, name string) (int, error) {
	if q == nil {
		return 0, fmt.Errorf("governance: execution store unavailable")
	}
	var n int
	err := q.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM governance_tool_starts WHERE execution_id=? AND tool_name=? AND started_at>=?`, root, name, time.Now().Add(-executionWindow).Unix()).Scan(&n)
	return n, err
}

// repeatedIdenticalCalls counts how many times this exact call — same tool, same
// arguments, same result — already ran in this run. It drives loop detection.
//
// Why not just count the tool: "view ran eight times" is normal work (eight files),
// while "view ran eight times with identical arguments and identical output" is a
// loop. Counting the tool name alone makes the guard fire on healthy sessions and
// makes it useless in the one case it exists for.
//
// A row with no signature (recorded before signatures existed, or by an older
// build) never matches, so an upgrade cannot retroactively trip the guard.
func (q *ApprovalQueue) repeatedIdenticalCalls(ctx context.Context, root, signature string) (int, error) {
	if q == nil {
		return 0, fmt.Errorf("governance: execution store unavailable")
	}
	if signature == "" {
		return 0, nil
	}
	var n int
	err := q.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM governance_tool_starts WHERE execution_id=? AND signature=? AND started_at>=?`,
		root, signature, time.Now().Add(-executionWindow).Unix()).Scan(&n)
	return n, err
}

// CallSignature identifies one exact call: the tool plus its arguments.
//
// It exists so the loop guard can tell "the same call again" from "the same tool
// on something else". The crash-course case is view: eight files in eight calls is
// normal work, eight calls with identical arguments is a loop, and only the
// signature separates them.
//
// Arguments are hashed rather than stored: the guard only needs equality, and the
// raw JSON of every call is already in the audit log — a second copy in the
// counters table would double the storage for no new information.
func CallSignature(toolName, argumentsJSON string) string {
	name := strings.TrimSpace(toolName)
	if name == "" {
		return ""
	}
	// Whitespace inside JSON is not part of the call's identity; two spellings of
	// the same arguments must compare equal or the guard misses a real loop.
	normalized := compactJSON(argumentsJSON)
	h := sha256.New()
	h.Write([]byte(name))
	h.Write([]byte{0})
	h.Write([]byte(normalized))
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// compactJSON removes insignificant whitespace. It leaves anything it cannot parse
// alone, so a non-JSON argument string still has a stable signature.
func compactJSON(s string) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(s)); err != nil {
		return strings.TrimSpace(s)
	}
	return buf.String()
}

// admitExecution atomically claims an approval, a rate-limit slot and budget.
// No human wait or hook is held inside this transaction. Units are policy
// credits (100 per critical invocation, 1 per low-risk invocation), not money.
//
// signature identifies the call's arguments (CallSignature); it is what the loop
// guard counts, so "the same call again" is distinguished from "the same tool on
// something else".
func (q *ApprovalQueue) admitExecution(ctx context.Context, root, name string, risk RiskLevel, p Policy, approvalID, fingerprint, signature string) (string, error) {
	if q == nil {
		return "", fmt.Errorf("governance: execution store unavailable")
	}
	limit := p.MaxDailyBudget
	if limit == 0 {
		limit = DefaultPolicy().MaxDailyBudget
	} // bare Policy{} uses defaults
	if math.IsNaN(limit) || math.IsInf(limit, 0) || limit < 0 || limit > float64(math.MaxInt64/100) {
		return "", fmt.Errorf("governance: invalid daily budget")
	}
	maxUnits := int64(math.Floor(limit*100 + 1e-8))
	units := int64(0)
	if risk == RiskCritical {
		units = 100
	} else if risk == RiskLow {
		units = 1
	}
	day := time.Now().Format("2006-01-02")
	tx, err := q.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	// Acquire SQLite's writer lock before reading counts, including when two
	// queue handles/processes share the database.
	if _, err = tx.ExecContext(ctx, `INSERT INTO governance_daily_budget(day,units) VALUES (?,0) ON CONFLICT(day) DO NOTHING`, day); err != nil {
		return "", err
	}
	var n int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM governance_tool_starts WHERE execution_id=? AND tool_name=? AND started_at>=?`, root, name, time.Now().Add(-executionWindow).Unix()).Scan(&n); err != nil {
		return "", err
	}
	ctrl := p.NormalizeControl()
	if ctrl.MaxCallsPerTool > 0 && n >= ctrl.MaxCallsPerTool {
		return "", refuse([]Hint{HintReduceWork, HintStopRetrying},
			"governance: tool call rate limit reached (%d calls of %s in this run)", n, name)
	}
	// The loop guard counts identical ARGUMENTS, not calls of the tool. Counting the
	// tool alone fires on healthy work (viewing eight files) while a real loop —
	// the same call repeated — is what it exists for.
	if ctrl.StuckLoopKillThreshold > 0 && signature != "" {
		var repeats int
		if err = tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM governance_tool_starts WHERE execution_id=? AND signature=? AND started_at>=?`,
			root, signature, time.Now().Add(-executionWindow).Unix()).Scan(&repeats); err != nil {
			return "", err
		}
		if repeats >= ctrl.StuckLoopKillThreshold {
			return "", refuse([]Hint{HintStopRetrying, HintNoSubstitutePath},
				"governance: stuck tool loop blocked (%d identical calls to %s with the same arguments)", repeats, name)
		}
	}
	res, err := tx.ExecContext(ctx, `UPDATE governance_daily_budget SET units=units+? WHERE day=? AND units<=?-?`, units, day, maxUnits, units)
	if err != nil {
		return "", err
	}
	changed, err := res.RowsAffected()
	if err != nil {
		return "", err
	}
	if changed != 1 {
		return "", fmt.Errorf("governance: daily budget exceeded")
	}
	if approvalID != "" {
		if err = consumeBoundApproval(ctx, tx, approvalID, fingerprint, p.WorkspaceRoot); err != nil {
			return "", err
		}
	}
	id := uuid.NewString()
	if _, err = tx.ExecContext(ctx, `INSERT INTO governance_tool_starts(id,execution_id,tool_name,started_at,day,units,signature) VALUES (?,?,?,?,?,?,?)`, id, root, name, time.Now().Unix(), day, units, signature); err != nil {
		return "", err
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return id, nil
}

// A framework pause or cancellation before endpoint entry is not a completed
// attempt. Release credits/call slot; an approval claim never becomes reusable.
func (q *ApprovalQueue) releaseExecutionReservation(ctx context.Context, id string) error {
	tx, err := q.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var day string
	var units int64
	if err = tx.QueryRowContext(ctx, `DELETE FROM governance_tool_starts WHERE id=? RETURNING day,units`, id).Scan(&day, &units); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE governance_daily_budget SET units=units-? WHERE day=? AND units>=?`, units, day, units); err != nil {
		return err
	}
	return tx.Commit()
}
