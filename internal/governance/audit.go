package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// AuditEntry tracks dynamic tool invocation controls, HITL requests, approvals, bypasses, and denials.
type AuditEntry struct {
	ID             string            `json:"id"`
	Timestamp      int64             `json:"timestamp"`
	Channel        string            `json:"channel"` // agent, workflow, matrix, admin, inner_app
	SessionID      string            `json:"session_id"`
	Action         string            `json:"action"` // tool_invoke, approval_create, approval_approve, policy_deny, etc.
	ToolName       string            `json:"tool_name,omitempty"`
	Arguments      string            `json:"arguments,omitempty"`
	Result         string            `json:"result,omitempty"` // success, denied, error, interrupted
	RiskLevel      string            `json:"risk_level,omitempty"`
	PolicySnapshot map[string]string `json:"policy_snapshot,omitempty"`
	UserID         string            `json:"user_id,omitempty"`
	Explanation    string            `json:"explanation,omitempty"`
}

// RecordAudit persists a new audit log entry into the database.
func (q *ApprovalQueue) RecordAudit(ctx context.Context, entry AuditEntry) error {
	if q == nil || q.db == nil {
		return nil
	}
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	if entry.Timestamp == 0 {
		entry.Timestamp = time.Now().Unix()
	}
	snapBytes, _ := json.Marshal(entry.PolicySnapshot)
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO governance_audit_log (
			id, timestamp, channel, session_id, action, tool_name, arguments, result, risk_level, policy_snapshot, user_id, explanation
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
	`, entry.ID, entry.Timestamp, entry.Channel, entry.SessionID, entry.Action, entry.ToolName, entry.Arguments, entry.Result, entry.RiskLevel, string(snapBytes), entry.UserID, entry.Explanation)
	return err
}

// QueryAudit retrieves audit logs filtered by SessionID ordered by timestamp descending.
func (q *ApprovalQueue) QueryAudit(ctx context.Context, sessionID string) ([]AuditEntry, error) {
	if q == nil || q.db == nil {
		return nil, nil
	}
	rows, err := q.db.QueryContext(ctx, `
		SELECT id, timestamp, channel, session_id, action, tool_name, arguments, result, risk_level, policy_snapshot, user_id, explanation
		FROM governance_audit_log WHERE session_id = ? ORDER BY timestamp DESC, rowid DESC
	`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAuditRows(rows)
}

// Bounds of QueryAuditRecent: a page of the audit log is for reading, not for exporting the whole table.
const (
	defaultAuditRecent = 500
	maxAuditRecent     = 2000
)

// QueryAuditRecent returns the newest audit entries of every session, newest first, no older than since (unix
// seconds; 0 means no lower bound). limit <= 0 selects defaultAuditRecent and is capped at maxAuditRecent. The bool
// reports whether older matching entries were left out because of the limit.
func (q *ApprovalQueue) QueryAuditRecent(ctx context.Context, since int64, limit int) ([]AuditEntry, bool, error) {
	if q == nil || q.db == nil {
		return nil, false, nil
	}
	if limit <= 0 {
		limit = defaultAuditRecent
	}
	if limit > maxAuditRecent {
		limit = maxAuditRecent
	}
	// One more than asked for tells whether there is more, without a second COUNT over the table.
	rows, err := q.db.QueryContext(ctx, `
		SELECT id, timestamp, channel, session_id, action, tool_name, arguments, result, risk_level, policy_snapshot, user_id, explanation
		FROM governance_audit_log WHERE timestamp >= ? ORDER BY timestamp DESC, rowid DESC LIMIT ?
	`, since, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out, err := scanAuditRows(rows)
	if err != nil {
		return nil, false, err
	}
	truncated := len(out) > limit
	if truncated {
		out = out[:limit]
	}
	return out, truncated, nil
}

// scanAuditRows reads audit rows selected with the column list used by QueryAudit and QueryAuditRecent.
func scanAuditRows(rows *sql.Rows) ([]AuditEntry, error) {
	var out []AuditEntry
	for rows.Next() {
		var ae AuditEntry
		var toolName, arguments, result, riskLevel, policySnap, userID, explanation []byte
		err := rows.Scan(
			&ae.ID, &ae.Timestamp, &ae.Channel, &ae.SessionID, &ae.Action,
			&toolName, &arguments, &result, &riskLevel, &policySnap, &userID, &explanation,
		)
		if err != nil {
			return nil, err
		}
		if len(toolName) > 0 {
			ae.ToolName = string(toolName)
		}
		if len(arguments) > 0 {
			ae.Arguments = string(arguments)
		}
		if len(result) > 0 {
			ae.Result = string(result)
		}
		if len(riskLevel) > 0 {
			ae.RiskLevel = string(riskLevel)
		}
		if len(policySnap) > 0 {
			_ = json.Unmarshal(policySnap, &ae.PolicySnapshot)
		}
		if len(userID) > 0 {
			ae.UserID = string(userID)
		}
		if len(explanation) > 0 {
			ae.Explanation = string(explanation)
		}
		out = append(out, ae)
	}
	return out, rows.Err()
}
