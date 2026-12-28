package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"agentgo/internal/evidence"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupEvidenceChannel(t *testing.T) (*Registry, context.Context) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	t.Cleanup(srv.Close)
	evidence.ResetSharedNumPoolForTest()
	r := NewRegistry()
	require.NoError(t, RegisterChannelManagerTool(r, t.TempDir(), t.TempDir()))
	ctx := context.Background()
	upsert, _ := json.Marshal(map[string]any{
		"action": "upsert", "name": "hook", "kind": "webhook", "webhook_url": srv.URL,
	})
	_, err := r.InvokeJSON(ctx, "manage_channel", string(upsert))
	require.NoError(t, err)
	return r, ctx
}

func sendText(t *testing.T, r *Registry, ctx context.Context, text string) string {
	t.Helper()
	send, _ := json.Marshal(map[string]any{"action": "send", "name": "hook", "text": text})
	res, err := r.InvokeJSON(ctx, "manage_channel", string(send))
	require.NoError(t, err)
	return res
}

// The hard wall: a number the model invented has no provenance anywhere, and
// provenance is the only currency the outbound surface accepts.
func TestFabricatedNumberCannotLeave(t *testing.T) {
	r, ctx := setupEvidenceChannel(t)
	res := sendText(t, r, ctx, "我县增速高达 37.8% 创纪录")
	assert.Contains(t, res, `"success":false`)
	assert.Contains(t, res, "找不到出处")
	assert.Contains(t, res, "37.8%")
}

// The same number, once it appears in a tool return (here: harvested into the
// shared pool the way the middleware does), flows out fine.
func TestToolSourcedNumberLeaves(t *testing.T) {
	r, ctx := setupEvidenceChannel(t)
	evidence.SharedNumPool().Add(`{"calc_result": {"growth": 37.8}}`)
	res := sendText(t, r, ctx, "我县增速 37.8% 创纪录")
	assert.Contains(t, res, `"success":true`, res)
}

// Casual messages without substantive numbers are untouched.
func TestCasualMessageUnaffected(t *testing.T) {
	r, ctx := setupEvidenceChannel(t)
	res := sendText(t, r, ctx, "明天下午 3 点会议室见")
	assert.Contains(t, res, `"success":true`, res)
}

// The degraded escape hatch, end to end: deployment opted in, caller names it,
// every stale number carries an as-of — the program itself prepends the
// honesty label, the fact lands in the ledger distinguishably.
func TestDegradedStaleSendEndToEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	t.Cleanup(srv.Close)
	evidence.ResetSharedNumPoolForTest()
	t.Setenv("AGENTGO_ALLOW_STALE_SEND", "on")

	// Stale evidence carrying an as-of — what a data tool returns when its
	// refresh failed but it still has the old snapshot.
	evidence.SharedNumPool().Add(`{"stale":true,"as_of":"15:04","growth":41.2}`)

	dataDir := t.TempDir()
	t.Cleanup(CloseLedgersForTest)
	r := NewRegistry()
	require.NoError(t, RegisterChannelManagerTool(r, t.TempDir(), dataDir))
	require.NoError(t, RegisterTeamLedgerTool(r, dataDir))
	ctx := context.Background()

	upsert, _ := json.Marshal(map[string]any{
		"action": "upsert", "name": "hook3", "kind": "webhook", "webhook_url": srv.URL,
	})
	_, err := r.InvokeJSON(ctx, "manage_channel", string(upsert))
	require.NoError(t, err)

	// Without allow_stale: hard refusal.
	send, _ := json.Marshal(map[string]any{"action": "send", "name": "hook3", "text": "增速 41.2%"})
	res, err := r.InvokeJSON(ctx, "manage_channel", string(send))
	require.NoError(t, err)
	assert.Contains(t, res, "过期")

	// With allow_stale: passes, program-labelled.
	send2, _ := json.Marshal(map[string]any{"action": "send", "name": "hook3", "text": "增速 41.2%", "allow_stale": true})
	res2, err := r.InvokeJSON(ctx, "manage_channel", string(send2))
	require.NoError(t, err)
	assert.Contains(t, res2, `"success":true`, res2)
	assert.Contains(t, res2, "数据截至 15:04")

	// Ledgered distinguishably.
	entries, err := r.InvokeJSON(ctx, "team_ledger", `{"action":"entries"}`)
	require.NoError(t, err)
	assert.Contains(t, entries, "channel_send_stale")
}

// Without the deployment opt-in, naming allow_stale is itself refused.
func TestDegradedSendRequiresDeploymentOptIn(t *testing.T) {
	r, ctx := setupEvidenceChannel(t)
	evidence.SharedNumPool().Add(`{"stale":true,"as_of":"15:04","growth":41.2}`)
	send, _ := json.Marshal(map[string]any{"action": "send", "name": "hook", "text": "增速 41.2%", "allow_stale": true})
	res, err := r.InvokeJSON(ctx, "manage_channel", string(send))
	require.NoError(t, err)
	assert.Contains(t, res, "没有开启过期降级发送")
}
