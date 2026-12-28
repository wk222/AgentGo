package tools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agentgo/internal/evidence"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The pair end to end: text is sealed once, the send carries only the
// receipt, and what leaves the wire is the pinned original byte-for-byte —
// even though nothing in between ever re-read the text.
func TestSealThenSendByReceiptBytesIdentical(t *testing.T) {
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		gotBody, _ = io.ReadAll(req.Body)
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	r := NewRegistry()
	require.NoError(t, RegisterContentVaultTool(r, dataDir))
	require.NoError(t, RegisterChannelManagerTool(r, t.TempDir(), dataDir))
	ctx := context.Background()

	upsert, err := json.Marshal(map[string]any{
		"action": "upsert", "name": "hook", "kind": "webhook", "webhook_url": srv.URL,
	})
	require.NoError(t, err)
	res, err := r.InvokeJSON(ctx, "manage_channel", string(upsert))
	require.NoError(t, err)
	require.Contains(t, res, `"success":true`)

	// The send also passes the numeric-evidence check: every substantive number
	// must trace to a recent tool return — so harvest one, as a data tool would.
	exact := "通报：GDP 增长 5.2%，环比 +0.3pp —— 保留全角标点、空格  和格式"
	evidence.SharedNumPool().Add(`{"growth": 5.2, "delta": 0.3}`)
	seal, err := json.Marshal(map[string]any{"action": "seal", "text": exact})
	require.NoError(t, err)
	sealRes, err := r.InvokeJSON(ctx, "content_vault", string(seal))
	require.NoError(t, err)
	var out struct {
		Receipt string `json:"receipt"`
	}
	require.NoError(t, json.Unmarshal([]byte(sealRes), &out))
	require.True(t, strings.HasPrefix(out.Receipt, "cref:vault:"), sealRes)

	// Deliberately do not pass text: the receipt alone must carry the bytes.
	send, err := json.Marshal(map[string]any{"action": "send", "name": "hook", "text_ref": out.Receipt})
	require.NoError(t, err)
	sendRes, err := r.InvokeJSON(ctx, "manage_channel", string(send))
	require.NoError(t, err)
	require.Contains(t, sendRes, `"success":true`, sendRes)
	require.NotEmpty(t, gotBody)
	require.Contains(t, string(gotBody), exact)
}

func TestSendWithDriftedReceiptFailsClosed(t *testing.T) {
	dataDir := t.TempDir()
	r := NewRegistry()
	require.NoError(t, RegisterContentVaultTool(r, dataDir))
	require.NoError(t, RegisterChannelManagerTool(r, t.TempDir(), dataDir))
	ctx := context.Background()

	seal, _ := json.Marshal(map[string]any{"action": "seal", "text": "原文"})
	sealRes, err := r.InvokeJSON(ctx, "content_vault", string(seal))
	require.NoError(t, err)
	var out struct {
		Receipt string `json:"receipt"`
	}
	require.NoError(t, json.Unmarshal([]byte(sealRes), &out))
	drifted := out.Receipt[:len(out.Receipt)-1]
	if strings.HasSuffix(out.Receipt, "0") {
		drifted += "1"
	} else {
		drifted += "0"
	}
	send, _ := json.Marshal(map[string]any{"action": "send", "name": "whatever", "text_ref": drifted})
	sendRes, err := r.InvokeJSON(ctx, "manage_channel", string(send))
	require.NoError(t, err)
	assert.Contains(t, sendRes, `"success":false`)
	assert.Contains(t, sendRes, "回执")
}
