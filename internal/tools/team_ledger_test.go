package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The load-bearing promise: a send that really went out writes its own entry —
// the model never has to (and cannot be trusted to) remember. Read back
// through team_ledger, the fact is there with provenance.
func TestRealSendCommitsLedgerEntry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	t.Cleanup(srv.Close)

	dataDir := t.TempDir()
	t.Cleanup(CloseLedgersForTest)
	r := NewRegistry()
	require.NoError(t, RegisterChannelManagerTool(r, t.TempDir(), dataDir))
	require.NoError(t, RegisterTeamLedgerTool(r, dataDir))
	ctx := context.Background()

	upsert, _ := json.Marshal(map[string]any{
		"action": "upsert", "name": "alerts", "kind": "webhook", "webhook_url": srv.URL,
	})
	_, err := r.InvokeJSON(ctx, "manage_channel", string(upsert))
	require.NoError(t, err)

	send, _ := json.Marshal(map[string]any{
		"action": "send", "name": "alerts", "title": "周通报已发出", "text": "无数字版本",
	})
	res, err := r.InvokeJSON(ctx, "manage_channel", string(send))
	require.NoError(t, err)
	assert.Contains(t, res, `"success":true`)

	entries, err := r.InvokeJSON(ctx, "team_ledger", `{"action":"entries"}`)
	require.NoError(t, err)
	assert.Contains(t, entries, "channel_send")
	assert.Contains(t, entries, "周通报已发出")
	assert.Contains(t, entries, "alerts")
}

// A dry run is not a send and must not be ledgered — the ledger's whole value
// is that entries are facts.
func TestDryRunCommitsNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(200)
	}))
	t.Cleanup(srv.Close)

	dataDir := t.TempDir()
	t.Cleanup(CloseLedgersForTest)
	r := NewRegistry()
	require.NoError(t, RegisterChannelManagerTool(r, t.TempDir(), dataDir))
	require.NoError(t, RegisterTeamLedgerTool(r, dataDir))
	ctx := context.Background()

	upsert, _ := json.Marshal(map[string]any{
		"action": "upsert", "name": "alerts2", "kind": "webhook", "webhook_url": srv.URL,
	})
	_, err := r.InvokeJSON(ctx, "manage_channel", string(upsert))
	require.NoError(t, err)

	send, _ := json.Marshal(map[string]any{
		"action": "send", "name": "alerts2", "text": "彩排", "dry_run": true,
	})
	_, err = r.InvokeJSON(ctx, "manage_channel", string(send))
	require.NoError(t, err)

	entries, err := r.InvokeJSON(ctx, "team_ledger", `{"action":"entries"}`)
	require.NoError(t, err)
	assert.NotContains(t, entries, "channel_send")
}

// The model half of the book: issues accumulate and list.
func TestIssueLogAndListThroughTool(t *testing.T) {
	dataDir := t.TempDir()
	t.Cleanup(CloseLedgersForTest)
	r := NewRegistry()
	require.NoError(t, RegisterTeamLedgerTool(r, dataDir))
	ctx := context.Background()

	log, _ := json.Marshal(map[string]any{
		"action": "log", "subject": "网关延迟", "aspect": "p99", "value": "800ms", "status": "open",
	})
	res, err := r.InvokeJSON(ctx, "team_ledger", string(log))
	require.NoError(t, err)
	assert.Contains(t, res, `"key"`)

	issues, err := r.InvokeJSON(ctx, "team_ledger", `{"action":"issues"}`)
	require.NoError(t, err)
	assert.Contains(t, issues, "网关延迟")
	assert.Contains(t, issues, "800ms")
}
