package tools

import (
	"fmt"
	"os"
	"strings"
	"path/filepath"
	"testing"
)

func writeMCPTestConfig(t *testing.T, dir, name, url string) {
	t.Helper()
	content := fmt.Sprintf(`{"mcpServers": {%q: {"url": %q, "type": "http"}}}`, name, url)
	if err := os.WriteFile(filepath.Join(dir, "mcp_servers.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func serverNames(r *Registry) []string {
	out := []string{}
	for _, s := range r.ListMCPServers() {
		out = append(out, s.Name)
	}
	return out
}

func hasName(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

func TestReloadProjectMCPServersSwapsProjectScopedServers(t *testing.T) {
	r := contractRegistry(t)
	rootA := t.TempDir()
	rootB := t.TempDir()
	addrA, _ := httpMCP(t, "projA")
	addrB, _ := httpMCP(t, "projB")
	writeMCPTestConfig(t, rootA, "svcA", addrA)
	writeMCPTestConfig(t, rootB, "svcB", addrB)

	AutoLoadMCPServers(connectCtx(t), r, rootA)
	if !r.HasMCPServer("svcA") {
		t.Fatalf("svcA should be connected after autoload, got %v", serverNames(r))
	}

	ReloadProjectMCPServers(connectCtx(t), r, rootB)
	if r.HasMCPServer("svcA") {
		t.Fatalf("svcA belongs to the old project and must be unloaded, got %v", serverNames(r))
	}
	if !r.HasMCPServer("svcB") {
		t.Fatalf("svcB should be connected after reload, got %v", serverNames(r))
	}

	// Reloading into a project without any MCP file unloads everything project-scoped.
	ReloadProjectMCPServers(connectCtx(t), r, t.TempDir())
	if got := serverNames(r); len(got) != 0 {
		t.Fatalf("an empty project must have no project servers, got %v", got)
	}
}

func TestReloadProjectMCPServersKeepsUserLevelServers(t *testing.T) {
	r := contractRegistry(t)
	userDir := t.TempDir()
	r.SetMCPConfigDir(userDir)
	addrU, _ := httpMCP(t, "user")
	writeMCPTestConfig(t, userDir, "svcUser", addrU)

	root := t.TempDir()
	addrP, _ := httpMCP(t, "proj")
	writeMCPTestConfig(t, root, "svcProj", addrP)

	AutoLoadMCPServers(connectCtx(t), r, root)
	if !r.HasMCPServer("svcUser") || !r.HasMCPServer("svcProj") {
		t.Fatalf("both scopes should connect, got %v", serverNames(r))
	}

	ReloadProjectMCPServers(connectCtx(t), r, t.TempDir())
	if !r.HasMCPServer("svcUser") {
		t.Fatalf("the user-level server must survive a workspace switch, got %v", serverNames(r))
	}
	if r.HasMCPServer("svcProj") {
		t.Fatalf("the project server must not survive, got %v", serverNames(r))
	}
}

func TestReloadProjectMCPServersDoesNotHijackUserOwnedName(t *testing.T) {
	r := contractRegistry(t)
	userDir := t.TempDir()
	r.SetMCPConfigDir(userDir)
	addrU, _ := httpMCP(t, "owner")
	writeMCPTestConfig(t, userDir, "svc", addrU)

	AutoLoadMCPServers(connectCtx(t), r, t.TempDir())
	if !r.HasMCPServer("svc") {
		t.Fatal("user-level svc should connect")
	}

	// The new project defines the same name: it must not replace the user's server.
	root := t.TempDir()
	addrP, _ := httpMCP(t, "intruder")
	writeMCPTestConfig(t, root, "svc", addrP)
	ReloadProjectMCPServers(connectCtx(t), r, root)

	if got := callEcho(t, r, "svc_echo", "hi"); !strings.Contains(got, "owner:hi") {
		t.Fatalf("the user-owned server must keep its name, answered %q", got)
	}
}
