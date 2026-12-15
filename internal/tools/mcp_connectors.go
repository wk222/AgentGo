package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// What a settings screen needs on top of the agent-facing manage_mcp_server tool:
// a place for MCP servers that follows the person instead of the workspace folder,
// a hot-connect that takes a config entry, a probe that tries a server without
// mounting its tools, and exported readers/writers for the config file.

// MCPUserConfigFile is the name of the user-level config inside the directory
// given to Registry.SetMCPConfigDir.
const MCPUserConfigFile = "mcp_servers.json"

// How long a person waits for a connect started from a settings screen. A
// local program that is slow to start is usually still downloading itself the
// first time (npx and friends), so remote gets the longer budget only because
// of the two transports it may have to try.
const (
	MCPConnectLocalTimeout  = 10 * time.Second
	MCPConnectRemoteTimeout = 20 * time.Second
)

// SetMCPConfigDir makes AutoLoadMCPServers read <dir>/mcp_servers.json as well,
// after the workspace's own files (so a workspace can still override a name).
// It is the app's data folder: what a person connects follows them from
// workspace to workspace. An empty dir turns it off.
func (r *Registry) SetMCPConfigDir(dir string) {
	r.mu.Lock()
	r.mcpConfigDir = strings.TrimSpace(dir)
	r.mu.Unlock()
}

// MCPConfigPath is the user-level config file, or "" when no directory was set.
func (r *Registry) MCPConfigPath() string {
	r.mu.RLock()
	dir := r.mcpConfigDir
	r.mu.RUnlock()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, MCPUserConfigFile)
}

// ValidMCPServerName reports whether name can identify an MCP server: letters,
// digits, "_" and "-", up to 40 of them.
func ValidMCPServerName(name string) bool { return mcpServerNameRe.MatchString(name) }

func mcpConnectTimeout(t mcpTarget) time.Duration {
	if t.remote() {
		return MCPConnectRemoteTimeout
	}
	return MCPConnectLocalTimeout
}

// ConnectMCPServer mounts the server cfg describes under name, replacing a
// running one of the same name, and returns what it offers. It does not touch
// any config file; the caller decides what to remember.
func (r *Registry) ConnectMCPServer(ctx context.Context, name string, cfg MCPServerConfig) (MCPServerSummary, error) {
	name = strings.TrimSpace(name)
	if !ValidMCPServerName(name) {
		return MCPServerSummary{}, fmt.Errorf("mcp: name must be 1-40 letters, digits, _ or -")
	}
	target, err := cfg.target()
	if err != nil {
		return MCPServerSummary{}, err
	}
	initCtx, cancel := context.WithTimeout(ctx, mcpConnectTimeout(target))
	defer cancel()
	if err := r.loadMCP(initCtx, name, target); err != nil {
		return MCPServerSummary{}, err
	}
	for _, s := range r.ListMCPServers() {
		if s.Name == name {
			return s, nil
		}
	}
	return MCPServerSummary{Name: name}, nil
}

// MCPProbe is what a trial connection learned.
type MCPProbe struct {
	Transport string   // the transport that worked: stdio, http or sse
	Tools     []string // the server's own tool names, sorted
}

// ProbeMCPServer connects to the server cfg describes, reads its tool list and
// disconnects again. Nothing is mounted, so a trial can neither clash with nor
// replace a running server.
func ProbeMCPServer(ctx context.Context, cfg MCPServerConfig) (MCPProbe, error) {
	target, err := cfg.target()
	if err != nil {
		return MCPProbe{}, err
	}
	probeCtx, cancel := context.WithTimeout(ctx, mcpConnectTimeout(target))
	defer cancel()
	c, closer, via, err := connectMCP(probeCtx, target)
	if err != nil {
		return MCPProbe{}, err
	}
	defer func() { _ = closer.Close() }()
	catalog, err := readMCPCatalog(probeCtx, c)
	if err != nil {
		return MCPProbe{Transport: via}, fmt.Errorf("list tools: %w", err)
	}
	out := MCPProbe{Transport: via, Tools: make([]string, 0, len(catalog.Tools))}
	for _, t := range catalog.Tools {
		out.Tools = append(out.Tools, t.Name)
	}
	sort.Strings(out.Tools)
	return out, nil
}

// ReadMCPConfig reads an mcp_servers.json. A file that does not exist yet is an
// empty config; one that cannot be parsed is an error (never silently replaced).
func ReadMCPConfig(path string) (*MCPConfigFile, error) {
	cfg, err := LoadMCPConfigFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &MCPConfigFile{MCPServers: map[string]MCPServerConfig{}}, nil
	}
	if err != nil {
		return nil, err
	}
	if cfg.MCPServers == nil {
		cfg.MCPServers = map[string]MCPServerConfig{}
	}
	return cfg, nil
}

// UpsertMCPConfig writes one server into the file (creating it) and keeps the
// others. The write is atomic and the file is readable by its owner only.
func UpsertMCPConfig(path, name string, cfg MCPServerConfig) error {
	return upsertMCPConfigFile(path, name, cfg)
}

// RemoveMCPConfig drops one server from the file; a missing file or name is not
// an error.
func RemoveMCPConfig(path, name string) error {
	return removeMCPConfigEntry(path, name)
}
