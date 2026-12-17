package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"agentgo/internal/tools"
)

// connectorTestServer serves a one-tool MCP server over Streamable HTTP. When
// wantToken is set, requests without "Authorization: Bearer <wantToken>" get a 401.
func connectorTestServer(t *testing.T, label, wantToken string) string {
	t.Helper()
	s := server.NewMCPServer(label, "1.0.0")
	s.AddTool(
		mcp.NewTool("echo", mcp.WithDescription("echo"), mcp.WithString("text", mcp.Required()), mcp.WithReadOnlyHintAnnotation(true)),
		func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return mcp.NewToolResultText(label + ":" + req.GetString("text", "")), nil
		})
	inner := server.NewStreamableHTTPServer(s)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wantToken != "" && r.Header.Get("Authorization") != "Bearer "+wantToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { ts.CloseClientConnections(); ts.Close() })
	return ts.URL + "/mcp"
}

func connectorService(t *testing.T) (*AppService, *tools.Registry, string) {
	t.Helper()
	dir := t.TempDir()
	reg := tools.NewRegistry()
	reg.SetMCPConfigDir(dir)
	t.Cleanup(reg.CloseMCPServers)
	return &AppService{rt: (&Runtime{dataDir: dir, toolReg: reg}).bindProactive()}, reg, reg.MCPConfigPath()
}

func onlyConnector(t *testing.T, list MCPConnectorList) MCPConnectorView {
	t.Helper()
	if len(list.Connectors) != 1 {
		t.Fatalf("want exactly one connector, got %+v", list.Connectors)
	}
	return list.Connectors[0]
}

func savedConnector(t *testing.T, path, name string) tools.MCPServerConfig {
	t.Helper()
	cfg, err := tools.ReadMCPConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := cfg.MCPServers[name]
	if !ok {
		t.Fatalf("%q is not in %s: %+v", name, path, cfg.MCPServers)
	}
	return got
}

func TestMCPConnectorLifecycleKeepsSecretsOnTheServerSide(t *testing.T) {
	svc, reg, path := connectorService(t)
	addr := connectorTestServer(t, "notes", "tok123")

	list, err := svc.ListMCPConnectors()
	if err != nil || len(list.Connectors) != 0 || list.ConfigPath != path || list.Problem != "" {
		t.Fatalf("empty list: %+v err=%v", list, err)
	}

	// Add: connects first, saves only because that worked.
	list, err = svc.SaveMCPConnector(MCPConnectorRequest{
		Create: true, Name: "notes", Kind: "remote", Description: "我的笔记",
		URL: addr + "?key=sekrit", Token: "tok123", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	c := onlyConnector(t, list)
	if c.Name != "notes" || c.Kind != "remote" || c.Source != "user" || !c.Enabled || !c.Connected {
		t.Fatalf("view: %+v", c)
	}
	if !c.TokenSet || c.Description != "我的笔记" || !reflect.DeepEqual(c.Tools, []string{"echo"}) || c.Transport != "http" {
		t.Fatalf("view details: %+v", c)
	}
	if strings.Contains(c.Address, "sekrit") || strings.Contains(c.Address, "?") {
		t.Fatalf("the address must not show the query string: %q", c.Address)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "sekrit") || strings.Contains(string(raw), "tok123") {
		t.Fatalf("a secret leaked into the IPC reply: %s", raw)
	}
	onDisk := savedConnector(t, path, "notes")
	if onDisk.Headers["Authorization"] != "Bearer tok123" || !strings.Contains(onDisk.URL, "key=sekrit") || onDisk.Type != "http" {
		t.Fatalf("saved entry: %+v", onDisk)
	}

	// Edit with the secrets left empty keeps them.
	list, err = svc.SaveMCPConnector(MCPConnectorRequest{Name: "notes", Kind: "remote", Description: "新说明", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	c = onlyConnector(t, list)
	if !c.TokenSet || !c.Connected || c.Description != "新说明" {
		t.Fatalf("after edit: %+v", c)
	}
	onDisk = savedConnector(t, path, "notes")
	if onDisk.Headers["Authorization"] != "Bearer tok123" || !strings.Contains(onDisk.URL, "key=sekrit") {
		t.Fatalf("an edit must keep the saved secrets: %+v", onDisk)
	}

	// A failed edit changes nothing: the working connection and the saved entry stay.
	list, err = svc.SaveMCPConnector(MCPConnectorRequest{Name: "notes", Kind: "remote", URL: "http://127.0.0.1:1/mcp", Transport: "http", Enabled: true})
	if err == nil {
		t.Fatal("an unreachable address must fail")
	}
	c = onlyConnector(t, list)
	if !c.Connected || c.Error == "" {
		t.Fatalf("the old connection must stay and the failure be shown: %+v", c)
	}
	if got := savedConnector(t, path, "notes"); !strings.Contains(got.URL, "key=sekrit") {
		t.Fatalf("a failed edit must not be saved: %+v", got)
	}

	// Clearing the token against a server that needs it fails, and nothing is lost.
	if _, err = svc.SaveMCPConnector(MCPConnectorRequest{Name: "notes", Kind: "remote", ClearToken: true, Enabled: true}); err == nil {
		t.Fatal("the server needs the token, so connecting without it must fail")
	}
	if got := savedConnector(t, path, "notes"); got.Headers["Authorization"] != "Bearer tok123" {
		t.Fatalf("the token must still be saved: %+v", got)
	}

	// Off: unmounted and remembered as disabled. On again: reconnects and clears the error.
	list, err = svc.SetMCPConnectorEnabled("notes", false)
	if err != nil {
		t.Fatal(err)
	}
	c = onlyConnector(t, list)
	if c.Enabled || c.Connected || len(reg.ListMCPServers()) != 0 || !savedConnector(t, path, "notes").Disabled {
		t.Fatalf("after switching off: %+v", c)
	}
	list, err = svc.SetMCPConnectorEnabled("notes", true)
	if err != nil {
		t.Fatal(err)
	}
	c = onlyConnector(t, list)
	if !c.Enabled || !c.Connected || c.Error != "" || savedConnector(t, path, "notes").Disabled {
		t.Fatalf("after switching on: %+v", c)
	}

	// Taken names and unknown names are refused.
	if _, err = svc.SaveMCPConnector(MCPConnectorRequest{Create: true, Name: "notes", Kind: "remote", URL: addr, Token: "tok123", Enabled: true}); err == nil {
		t.Fatal("adding an existing name must fail")
	}
	if _, err = svc.SaveMCPConnector(MCPConnectorRequest{Name: "ghost", Kind: "remote", URL: addr, Enabled: true}); err == nil {
		t.Fatal("editing an unknown connector must fail")
	}
	if _, err = svc.SetMCPConnectorEnabled("ghost", true); err == nil {
		t.Fatal("switching an unknown connector must fail")
	}

	// Remove.
	list, err = svc.RemoveMCPConnector("notes")
	if err != nil || len(list.Connectors) != 0 || len(reg.ListMCPServers()) != 0 {
		t.Fatalf("after remove: %+v err=%v", list, err)
	}
	if cfg, _ := tools.ReadMCPConfig(path); len(cfg.MCPServers) != 0 {
		t.Fatalf("the entry must be gone from the file: %+v", cfg.MCPServers)
	}
	if _, err = svc.RemoveMCPConnector("notes"); err == nil {
		t.Fatal("removing it twice must fail")
	}
}

func TestMCPConnectorSavedDisabledDoesNotConnect(t *testing.T) {
	svc, reg, path := connectorService(t)
	// Nothing listens here: if saving tried to connect it would fail.
	list, err := svc.SaveMCPConnector(MCPConnectorRequest{Create: true, Name: "later", Kind: "remote", URL: "http://127.0.0.1:1/mcp", Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	c := onlyConnector(t, list)
	if c.Enabled || c.Connected || c.Error != "" || len(reg.ListMCPServers()) != 0 {
		t.Fatalf("view: %+v", c)
	}
	if !savedConnector(t, path, "later").Disabled {
		t.Fatal("must be saved as disabled")
	}
	// Turning it on is a real attempt and reports why it failed.
	list, err = svc.SetMCPConnectorEnabled("later", true)
	if err == nil {
		t.Fatal("nothing listens there")
	}
	c = onlyConnector(t, list)
	if c.Connected || c.Error == "" || !savedConnector(t, path, "later").Disabled {
		t.Fatalf("a failed enable stays off and says why: %+v", c)
	}
}

func TestMCPConnectorTestUsesSavedSecretsAndMountsNothing(t *testing.T) {
	svc, reg, _ := connectorService(t)
	addr := connectorTestServer(t, "svc", "tok")
	ctx := context.Background()

	if res := svc.TestMCPConnector(ctx, MCPConnectorRequest{Name: "x", Kind: "remote", URL: addr, Token: "tok"}); !res.OK || !reflect.DeepEqual(res.Tools, []string{"echo"}) || res.Transport != "http" {
		t.Fatalf("a good token: %+v", res)
	}
	if res := svc.TestMCPConnector(ctx, MCPConnectorRequest{Name: "x", Kind: "remote", URL: addr, Token: "wrong"}); res.OK || res.Error == "" || res.Tools == nil {
		t.Fatalf("a wrong token must fail with a message and a non-nil tool list: %+v", res)
	}
	if res := svc.TestMCPConnector(ctx, MCPConnectorRequest{Name: "x", Kind: "remote", URL: "http://127.0.0.1:1/mcp", Transport: "http"}); res.OK {
		t.Fatalf("unreachable: %+v", res)
	}
	if res := svc.TestMCPConnector(ctx, MCPConnectorRequest{Name: "x", Kind: "local"}); res.OK || !strings.Contains(res.Error, "程序") {
		t.Fatalf("a form error comes back as a failed test: %+v", res)
	}
	if n := len(reg.ListMCPServers()); n != 0 {
		t.Fatalf("a test must not mount anything, got %d", n)
	}

	// With the connector saved, a test with the token left empty uses the saved one.
	if _, err := svc.SaveMCPConnector(MCPConnectorRequest{Create: true, Name: "svc", Kind: "remote", URL: addr, Token: "tok", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if res := svc.TestMCPConnector(ctx, MCPConnectorRequest{Name: "svc", Kind: "remote"}); !res.OK {
		t.Fatalf("the saved URL and token must be used: %+v", res)
	}
}

func TestMCPConnectorsFromOtherSourcesAreListedReadOnly(t *testing.T) {
	svc, reg, _ := connectorService(t)
	addr := connectorTestServer(t, "ws", "")
	if _, err := reg.ConnectMCPServer(context.Background(), "ws", tools.MCPServerConfig{URL: addr + "?k=s"}); err != nil {
		t.Fatal(err)
	}
	list, err := svc.ListMCPConnectors()
	if err != nil {
		t.Fatal(err)
	}
	c := onlyConnector(t, list)
	if c.Source != "other" || !c.Connected || c.Kind != "remote" || strings.Contains(c.Address, "?") {
		t.Fatalf("view: %+v", c)
	}
	if _, err := svc.RemoveMCPConnector("ws"); err == nil {
		t.Fatal("a connector from another place cannot be removed here")
	}
	if _, err := svc.SetMCPConnectorEnabled("ws", false); err == nil {
		t.Fatal("a connector from another place cannot be switched here")
	}
	if _, err := svc.SaveMCPConnector(MCPConnectorRequest{Create: true, Name: "ws", Kind: "remote", URL: addr, Enabled: true}); err == nil {
		t.Fatal("a name that is running must not be taken over")
	}
	if len(reg.ListMCPServers()) != 1 {
		t.Fatal("the running connector must be untouched")
	}
}

func TestMCPConnectorsRefuseToOverwriteAnUnreadableFile(t *testing.T) {
	svc, _, path := connectorService(t)
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := svc.ListMCPConnectors()
	if err != nil || list.Problem == "" {
		t.Fatalf("the problem must be reported: %+v err=%v", list, err)
	}
	if _, err = svc.SaveMCPConnector(MCPConnectorRequest{Create: true, Name: "a", Kind: "remote", URL: "http://127.0.0.1:1/mcp"}); err == nil {
		t.Fatal("saving over a file we cannot read must fail")
	}
	if b, _ := os.ReadFile(path); string(b) != "{broken" {
		t.Fatalf("the file must be left alone, got %q", b)
	}
}

func TestMCPConnectorsNeedARuntime(t *testing.T) {
	svc := &AppService{}
	if _, err := svc.ListMCPConnectors(); err == nil {
		t.Fatal("list without a runtime must be an error")
	}
	if _, err := svc.SaveMCPConnector(MCPConnectorRequest{Create: true, Name: "a", Kind: "remote", URL: "http://x"}); err == nil {
		t.Fatal("save without a runtime must be an error")
	}
	if _, err := svc.SetMCPConnectorEnabled("a", true); err == nil {
		t.Fatal("enable without a runtime must be an error")
	}
	if _, err := svc.RemoveMCPConnector("a"); err == nil {
		t.Fatal("remove without a runtime must be an error")
	}
	if res := svc.TestMCPConnector(context.Background(), MCPConnectorRequest{}); res.OK || res.Error == "" {
		t.Fatalf("test without a runtime: %+v", res)
	}
	// A registry without a directory has nowhere to save.
	svc = &AppService{rt: (&Runtime{toolReg: tools.NewRegistry()}).bindProactive()}
	if _, err := svc.ListMCPConnectors(); err == nil {
		t.Fatal("no config directory must be an error")
	}
}

func TestBuildLocalConnectorMergesEnvironmentValues(t *testing.T) {
	saved := &tools.MCPServerConfig{Command: "old", Cwd: `C:\work`, Env: map[string]string{"A": "1", "B": "2", "GONE": "x"}}
	cfg, err := buildMCPConnector(MCPConnectorRequest{
		Kind: "local", Command: "  npx ", Args: []string{" -y ", "", "pkg"}, Enabled: true,
		Env: map[string]string{"A": "", "B": " new ", "C": "3"},
	}, saved)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Command != "npx" || !reflect.DeepEqual(cfg.Args, []string{"-y", "pkg"}) || cfg.Cwd != `C:\work` || cfg.Disabled {
		t.Fatalf("config: %+v", cfg)
	}
	if want := map[string]string{"A": "1", "B": "new", "C": "3"}; !reflect.DeepEqual(cfg.Env, want) {
		t.Fatalf("env %v, want %v (empty keeps the saved value, omitted keys are dropped)", cfg.Env, want)
	}

	for label, req := range map[string]MCPConnectorRequest{
		"no program":        {Kind: "local"},
		"new key no value":  {Kind: "local", Command: "x", Env: map[string]string{"D": ""}},
		"bad variable name": {Kind: "local", Command: "x", Env: map[string]string{"1X": "v"}},
		"line break":        {Kind: "local", Command: "a\nb"},
	} {
		if _, err := buildMCPConnector(req, saved); err == nil {
			t.Errorf("%s: want an error", label)
		}
	}
	// A saved remote entry has no environment to inherit.
	remote := &tools.MCPServerConfig{URL: "https://x.test/mcp", Env: map[string]string{"A": "1"}}
	if _, err := buildMCPConnector(MCPConnectorRequest{Kind: "local", Command: "x", Env: map[string]string{"A": ""}}, remote); err == nil {
		t.Error("switching from remote to local must not inherit values")
	}
}

func TestBuildRemoteConnectorHandlesTokenAndAddress(t *testing.T) {
	saved := &tools.MCPServerConfig{
		URL: "https://x.test/mcp?k=1", Type: "sse",
		Headers: map[string]string{"authorization": "Bearer old", "X-Team": "red"},
	}
	// Left empty: keeps the saved address and headers.
	cfg, err := buildMCPConnector(MCPConnectorRequest{Kind: "remote", Transport: "sse", Enabled: true}, saved)
	if err != nil || cfg.URL != saved.URL || !reflect.DeepEqual(cfg.Headers, saved.Headers) || cfg.Type != "sse" {
		t.Fatalf("keep: %+v err=%v", cfg, err)
	}
	// A new token replaces the old one whatever its capitalisation, other headers stay.
	cfg, err = buildMCPConnector(MCPConnectorRequest{Kind: "remote", Token: "new", Enabled: true}, saved)
	if err != nil || !reflect.DeepEqual(cfg.Headers, map[string]string{"Authorization": "Bearer new", "X-Team": "red"}) {
		t.Fatalf("replace: %+v err=%v", cfg, err)
	}
	// A pasted "Bearer ..." is not doubled.
	cfg, _ = buildMCPConnector(MCPConnectorRequest{Kind: "remote", URL: "https://y.test/mcp", Token: "Bearer abc"}, nil)
	if cfg.Headers["Authorization"] != "Bearer abc" {
		t.Fatalf("bearer: %+v", cfg)
	}
	// Clearing drops only the token.
	cfg, _ = buildMCPConnector(MCPConnectorRequest{Kind: "remote", ClearToken: true}, saved)
	if !reflect.DeepEqual(cfg.Headers, map[string]string{"X-Team": "red"}) {
		t.Fatalf("clear: %+v", cfg.Headers)
	}
	// A saved local entry has no address or headers to inherit.
	if _, err = buildMCPConnector(MCPConnectorRequest{Kind: "remote"}, &tools.MCPServerConfig{Command: "x"}); err == nil {
		t.Error("switching from local to remote needs an address")
	}

	for label, req := range map[string]MCPConnectorRequest{
		"no address":       {Kind: "remote"},
		"not http":         {Kind: "remote", URL: "ftp://x.test/mcp"},
		"space":            {Kind: "remote", URL: "https://x.test/a b"},
		"bad transport":    {Kind: "remote", URL: "https://x.test/mcp", Transport: "ws"},
		"token line break": {Kind: "remote", URL: "https://x.test/mcp", Token: "a\nb"},
		"no kind":          {},
		"long note":        {Kind: "remote", URL: "https://x.test/mcp", Description: strings.Repeat("字", 201)},
	} {
		if _, err := buildMCPConnector(req, nil); err == nil {
			t.Errorf("%s: want an error", label)
		}
	}
}

func TestMCPAddressOfDropsCredentials(t *testing.T) {
	for in, want := range map[string]string{
		"https://user:pw@x.test:8443/mcp?key=s#frag": "https://x.test:8443/mcp",
		"http://127.0.0.1:9/sse":                     "http://127.0.0.1:9/sse",
		"not a url":                                  "",
		"":                                           "",
	} {
		if got := mcpAddressOf(in); got != want {
			t.Errorf("mcpAddressOf(%q) = %q, want %q", in, got, want)
		}
	}
}
