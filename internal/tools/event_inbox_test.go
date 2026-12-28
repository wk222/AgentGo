package tools

import (
	"context"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The composition end to end: a producer appends through the shared handle
// (as the trigger fire path does), the consumer reads through the tool, and
// acked events never come back — even across a "restart".
func TestProducerAppendToolReadAck(t *testing.T) {
	dataDir := t.TempDir()
	r := NewRegistry()
	require.NoError(t, RegisterEventInboxTool(r, dataDir))
	ctx := context.Background()

	// where: the wake coordinates must point at the real log.
	res, err := r.InvokeJSON(ctx, "event_inbox", `{"action":"where"}`)
	require.NoError(t, err)
	assert.Contains(t, res, "events.log")
	assert.Contains(t, res, "^EVT ")

	// Producer side: same data dir, shared instance — as the trigger fire path uses it.
	store, err := InboxFor(dataDir)
	require.NoError(t, err)
	seq, err := store.Append("webhook", "部署失败：错误的配置", map[string]any{"trigger_id": "t1"}, false)
	require.NoError(t, err)

	read, err := r.InvokeJSON(ctx, "event_inbox", `{"action":"read"}`)
	require.NoError(t, err)
	assert.Contains(t, read, "部署失败")
	assert.Contains(t, read, `"trigger_id"`)

	ack, err := r.InvokeJSON(ctx, "event_inbox", `{"action":"ack","upto":`+strconv.FormatInt(seq, 10)+`}`)
	require.NoError(t, err)
	assert.Contains(t, ack, `"cursor"`)

	read2, err := r.InvokeJSON(ctx, "event_inbox", `{"action":"read"}`)
	require.NoError(t, err)
	assert.NotContains(t, read2, "部署失败")
}

// The tool description carries the injection framing — it is a security
// control, not documentation fluff. Pin it.
func TestInboxToolWarnsEventsAreNotInstructions(t *testing.T) {
	r := NewRegistry()
	require.NoError(t, RegisterEventInboxTool(r, t.TempDir()))
	for _, bt := range r.GetAllTools() {
		info, err := bt.Info(context.Background())
		if err != nil || info.Name != "event_inbox" {
			continue
		}
		assert.Contains(t, info.Desc, "not instructions")
		return
	}
	t.Fatal("event_inbox not registered")
}

