package tools

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func connectCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestConnectMCPServerMountsAndReplacesByName(t *testing.T) {
	r := contractRegistry(t)
	first, _ := httpMCP(t, "one")
	second, _ := httpMCP(t, "two")

	sum, err := r.ConnectMCPServer(connectCtx(t), "svc", MCPServerConfig{URL: first})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Name != "svc" || !reflect.DeepEqual(sum.Tools, []string{"svc_echo"}) || sum.Transport != "http" {
		t.Fatalf("summary: %+v", sum)
	}
	if got := callEcho(t, r, "svc_echo", "hi"); !strings.Contains(got, "one:hi") {
		t.Fatalf("first server answered %q", got)
	}

	if _, err := r.ConnectMCPServer(connectCtx(t), " svc ", MCPServerConfig{URL: second}); err != nil {
		t.Fatal(err)
	}
	if got := callEcho(t, r, "svc_echo", "hi"); !strings.Contains(got, "two:hi") {
		t.Fatalf("replacement server answered %q", got)
	}
	if n := len(r.ListMCPServers()); n != 1 {
		t.Fatalf("a replaced server must not stay listed twice, got %d", n)
	}
}

func TestConnectMCPServerKeepsTheRunningOneWhenTheReplacementFails(t *testing.T) {
	r := contractRegistry(t)
	addr, _ := httpMCP(t, "good")
	if _, err := r.ConnectMCPServer(connectCtx(t), "svc", MCPServerConfig{URL: addr}); err != nil {
		t.Fatal(err)
	}

	_, err := r.ConnectMCPServer(connectCtx(t), "svc", MCPServerConfig{URL: "http://127.0.0.1:1/mcp", Type: "http"})
	if err == nil {
		t.Fatal("an unreachable address must fail")
	}
	if got := callEcho(t, r, "svc_echo", "still"); !strings.Contains(got, "good:still") {
		t.Fatalf("the working connection was lost: %q", got)
	}
}

func TestConnectMCPServerValidatesBeforeConnecting(t *testing.T) {
	r := contractRegistry(t)
	cases := map[string]struct {
		name string
		cfg  MCPServerConfig
	}{
		"bad name":         {"has space", MCPServerConfig{URL: "http://127.0.0.1:1/mcp"}},
		"empty config":     {"svc", MCPServerConfig{}},
		"both command+url": {"svc", MCPServerConfig{Command: "x", URL: "http://127.0.0.1:1/mcp"}},
		"not http url":     {"svc", MCPServerConfig{URL: "ftp://example.com/mcp", Type: "http"}},
	}
	for label, c := range cases {
		if _, err := r.ConnectMCPServer(connectCtx(t), c.name, c.cfg); err == nil {
			t.Errorf("%s: want an error", label)
		}
	}
	if n := len(r.ListMCPServers()); n != 0 {
		t.Fatalf("nothing may be mounted after failures, got %d", n)
	}
}

func TestProbeMCPServerListsToolsWithoutMounting(t *testing.T) {
	httpAddr, _ := httpMCP(t, "h")
	probe, err := ProbeMCPServer(connectCtx(t), MCPServerConfig{URL: httpAddr})
	if err != nil {
		t.Fatal(err)
	}
	if probe.Transport != "http" || !reflect.DeepEqual(probe.Tools, []string{"echo"}) {
		t.Fatalf("http probe: %+v", probe)
	}

	sseAddr, _ := sseMCP(t, "s")
	probe, err = ProbeMCPServer(connectCtx(t), MCPServerConfig{URL: sseAddr})
	if err != nil {
		t.Fatal(err)
	}
	if probe.Transport != "sse" || !reflect.DeepEqual(probe.Tools, []string{"echo"}) {
		t.Fatalf("sse probe (auto must fall back from http): %+v", probe)
	}

	if _, err := ProbeMCPServer(connectCtx(t), MCPServerConfig{URL: "http://127.0.0.1:1/mcp", Type: "http"}); err == nil {
		t.Fatal("an unreachable address must fail")
	}
	if _, err := ProbeMCPServer(connectCtx(t), MCPServerConfig{}); err == nil {
		t.Fatal("an empty config must fail")
	}
}

func TestUserLevelMCPFileIsAutoLoaded(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	addr, _ := httpMCP(t, "user")
	offAddr, _ := httpMCP(t, "off")

	dir := t.TempDir()
	if err := UpsertMCPConfig(filepath.Join(dir, MCPUserConfigFile), "mine", MCPServerConfig{URL: addr, Type: "http"}); err != nil {
		t.Fatal(err)
	}
	if err := UpsertMCPConfig(filepath.Join(dir, MCPUserConfigFile), "parked", MCPServerConfig{URL: offAddr, Disabled: true}); err != nil {
		t.Fatal(err)
	}

	r := contractRegistry(t)
	if r.MCPConfigPath() != "" {
		t.Fatalf("no directory yet, got %q", r.MCPConfigPath())
	}
	AutoLoadMCPServers(connectCtx(t), r, t.TempDir())
	if n := len(r.ListMCPServers()); n != 0 {
		t.Fatalf("without a directory nothing is loaded, got %d", n)
	}

	r.SetMCPConfigDir(" " + dir + " ")
	if want := filepath.Join(dir, MCPUserConfigFile); r.MCPConfigPath() != want {
		t.Fatalf("path %q, want %q", r.MCPConfigPath(), want)
	}
	AutoLoadMCPServers(connectCtx(t), r, t.TempDir())
	servers := r.ListMCPServers()
	if len(servers) != 1 || servers[0].Name != "mine" {
		t.Fatalf("want only the enabled server, got %+v", servers)
	}
	if got := callEcho(t, r, "mine_echo", "x"); !strings.Contains(got, "user:x") {
		t.Fatalf("unexpected answer %q", got)
	}
}

func TestMCPConfigHelpersRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp_servers.json")

	cfg, err := ReadMCPConfig(path)
	if err != nil || cfg == nil || cfg.MCPServers == nil || len(cfg.MCPServers) != 0 {
		t.Fatalf("a missing file is an empty config, got %+v err=%v", cfg, err)
	}

	secret := MCPServerConfig{URL: "https://example.com/mcp", Headers: map[string]string{"Authorization": "Bearer abc"}, Description: "d"}
	if err := UpsertMCPConfig(path, "remote", secret); err != nil {
		t.Fatal(err)
	}
	if err := UpsertMCPConfig(path, "local", MCPServerConfig{Command: "npx", Args: []string{"-y", "pkg"}, Env: map[string]string{"K": "v"}}); err != nil {
		t.Fatal(err)
	}
	cfg, err = ReadMCPConfig(path)
	if err != nil || len(cfg.MCPServers) != 2 {
		t.Fatalf("read back: %+v err=%v", cfg, err)
	}
	if got := cfg.MCPServers["remote"]; !reflect.DeepEqual(got, secret) {
		t.Fatalf("remote entry changed on the way: %+v", got)
	}

	if err := RemoveMCPConfig(path, "remote"); err != nil {
		t.Fatal(err)
	}
	if err := RemoveMCPConfig(path, "never-there"); err != nil {
		t.Fatalf("removing an unknown name is not an error: %v", err)
	}
	if err := RemoveMCPConfig(filepath.Join(t.TempDir(), "nope.json"), "x"); err != nil {
		t.Fatalf("removing from a missing file is not an error: %v", err)
	}
	cfg, _ = ReadMCPConfig(path)
	if _, still := cfg.MCPServers["remote"]; still || len(cfg.MCPServers) != 1 {
		t.Fatalf("after remove: %+v", cfg.MCPServers)
	}

	// A file we cannot parse is reported, so a caller never overwrites it.
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMCPConfig(path); err == nil {
		t.Fatal("a corrupt file must be an error")
	}
}

func TestValidMCPServerName(t *testing.T) {
	for _, ok := range []string{"a", "notion", "my-server_2", strings.Repeat("a", 40)} {
		if !ValidMCPServerName(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", " a", "a b", "名字", "a.b", strings.Repeat("a", 41)} {
		if ValidMCPServerName(bad) {
			t.Errorf("%q should be invalid", bad)
		}
	}
}
