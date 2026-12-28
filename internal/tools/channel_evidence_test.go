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
	evidence.SharedNumPool().Add(`{"calc_result": {"growth": 37.8}}`)
	r, ctx := setupEvidenceChannel(t)
	res := sendText(t, r, ctx, "我县增速 37.8% 创纪录")
	assert.Contains(t, res, `"success":true`, res)
}

// Casual messages without substantive numbers are untouched.
func TestCasualMessageUnaffected(t *testing.T) {
	r, ctx := setupEvidenceChannel(t)
	res := sendText(t, r, ctx, "明天下午 3 点会议室见")
	assert.Contains(t, res, `"success":true`, res)
}
