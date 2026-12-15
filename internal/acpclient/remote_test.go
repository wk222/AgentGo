package acpclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

// serveFake runs a fake ACP agent behind a WebSocket, the way a remote agent answers.
func serveFake(t *testing.T, a *fakeAgent) *httptest.Server {
	t.Helper()
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return // the client fails to dial, which says enough
		}
		stream := &wsStream{conn: c}
		a.out = stream
		go a.serve(stream)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func wsURL(srv *httptest.Server) string { return "ws://" + strings.TrimPrefix(srv.URL, "http://") }

func TestARemoteAgentAnswersOverAWebSocket(t *testing.T) {
	a := newFake(t)
	srv := serveFake(t, a)

	ctx := context.Background()
	conn, err := Launch(ctx, Config{Name: "far", URL: wsURL(srv), Cwd: "/remote/work"})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	turn, err := conn.Prompt(ctx, "hi", nil)
	if err != nil {
		t.Fatal(err)
	}
	if turn.Text != "ok" {
		t.Fatalf("text = %q, want %q", turn.Text, "ok")
	}
	if turn.SessionID != "s1" {
		t.Fatalf("session = %q, want s1", turn.SessionID)
	}
	a.mu.Lock()
	prompts, cwd := append([]string(nil), a.prompts...), a.cwd
	a.mu.Unlock()
	if len(prompts) != 1 || prompts[0] != "hi" {
		t.Fatalf("the agent saw %v, want [hi]", prompts)
	}
	// Nothing of ours runs on the agent's host, so its directory is passed on as it was written.
	if cwd != "/remote/work" {
		t.Fatalf("cwd = %q, want /remote/work", cwd)
	}
}

func TestARemoteAgentAsksPermissionOverAWebSocket(t *testing.T) {
	a := newFake(t)
	a.onPrompt = func(a *fakeAgent, id json.RawMessage, text string) {
		a.askPermission("execute", "run the tests")
		a.say("done")
		a.reply(id, map[string]any{"stopReason": "end_turn"})
	}
	srv := serveFake(t, a)

	ctx := context.Background()
	conn, err := Launch(ctx, Config{Name: "far", URL: wsURL(srv), Permission: ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	turn, err := conn.Prompt(ctx, "run them", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(turn.Denied) != 1 || !strings.Contains(turn.Denied[0], "run the tests") {
		t.Fatalf("denied = %v, want the execute request refused under read_only", turn.Denied)
	}
}

func TestARemotePresetNeedsNothingOnThisMachine(t *testing.T) {
	custom := map[string]string{"far": "wss://agent.example/acp", "mine": "my-agent --acp"}

	far, err := Lookup("far", custom)
	if err != nil {
		t.Fatal(err)
	}
	if !far.Remote() || far.Command != "" || far.Binary != "" {
		t.Fatalf("far = %+v, want a remote preset with no command", far)
	}
	if !far.Installed() {
		t.Fatal("a remote agent must count as installed: nothing is looked up on PATH")
	}

	mine, err := Lookup("mine", custom)
	if err != nil {
		t.Fatal(err)
	}
	if mine.Remote() || mine.Binary != "my-agent" {
		t.Fatalf("mine = %+v, want a local preset that runs my-agent", mine)
	}
}
