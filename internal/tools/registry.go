package tools

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"sync"

	einotool "github.com/cloudwego/eino/components/tool"
)

// MCPServerSummary records metadata of an attached MCP server.
type MCPServerSummary struct {
	Name    string `json:"name"`
	Command string `json:"command,omitempty"`
	// URL and Transport are set for remote servers. URL has no credentials,
	// query string or fragment; headers are never reported.
	URL       string   `json:"url,omitempty"`
	Transport string   `json:"transport,omitempty"`
	Tools     []string `json:"tools"`
	binding   *mcpBinding
}

// Registry manages the tools available to the AgentGo runtime.
type Registry struct {
	mu                        sync.RWMutex
	tools                     map[string]einotool.BaseTool
	dynamicCompiled           map[string]bool
	dynamicSandbox            string
	mcpServers                map[string]*MCPServerSummary
	projectMCP                map[string]bool // servers claimed from the active project's own files
	mcpReloadMu               sync.Mutex      // serializes project-scoped reloads on workspace switch
	mcpBindings               map[*mcpBinding]struct{}
	mcpLoads                  map[string]*mcpLoad
	mcpRisks                  map[string]int
	mcpState                  *mcpRiskStore
	mcpConfigDir              string // holds the user-level mcp_servers.json (see SetMCPConfigDir)
	mcpClosed                 bool
	mcpStarted                bool
	documentChunker           DocumentChunker
	documentChunkerGeneration uint64

	jobsOnce sync.Once // the background jobs started through this registry (job_monitor.go)
	jobs     *jobMonitor

	bashBGMu sync.RWMutex // see bash_background.go
	bashBG   BackgroundBashStarter

	decl *Declarations // what the tools in this registry declare about themselves
}

// NewRegistry creates a new empty tool registry sharing the process-wide
// declarations. A Runtime that assembles its own plugins uses
// NewRegistryWithDeclarations so unloading them withdraws only its own.
func NewRegistry() *Registry {
	return NewRegistryWithDeclarations(defaultDeclarations)
}

func NewRegistryWithDeclarations(d *Declarations) *Registry {
	if d == nil {
		d = defaultDeclarations
	}
	return &Registry{
		tools:           make(map[string]einotool.BaseTool),
		dynamicCompiled: make(map[string]bool),
		mcpServers:      make(map[string]*MCPServerSummary),
		projectMCP:      make(map[string]bool),
		mcpBindings:     make(map[*mcpBinding]struct{}),
		mcpLoads:        make(map[string]*mcpLoad),
		mcpRisks:        make(map[string]int),
		decl:            d,
	}
}

// Declarations is the set this registry's tools were declared in. The governance
// policy must decide from this same set (Policy.Traits), or the approval gate and
// the visibility rules would disagree about the same tool.
func (r *Registry) Declarations() *Declarations { return r.decl }

// Declare publishes spec into this registry's declarations.
func (r *Registry) Declare(s Spec) (dispose func()) { return r.decl.Declare(s) }

// IsStaticTool reports whether name is always visible according to this registry.
func (r *Registry) IsStaticTool(name string) bool { return r.decl.IsStatic(name) }

// IsDeferredTool reports whether name is held behind tool_search according to this registry.
func (r *Registry) IsDeferredTool(name string) bool { return r.decl.IsDeferred(name) }

// validToolNameRe is the function-name grammar of OpenAI-compatible APIs. One tool that
// violates it makes the provider reject the *whole* request (HTTP 400), so such tools must
// never reach the model.
var validToolNameRe = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

// ValidToolName reports whether name can be sent to the model as a function name.
func ValidToolName(name string) bool { return validToolNameRe.MatchString(name) }

// AddTool registers a single Eino BaseTool. Tools whose name is not a valid function
// name are skipped with a log line instead of poisoning every model request.
func (r *Registry) AddTool(t einotool.BaseTool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	info, err := t.Info(context.Background())
	if err != nil || info == nil {
		return
	}
	if !ValidToolName(info.Name) {
		log.Printf("tools: skip tool %q: name must match %s", info.Name, validToolNameRe)
		return
	}
	r.tools[info.Name] = t
}

// LoadMCPServer connects to an MCP server (e.g. over stdio) and registers all its tools.
func (r *Registry) LoadMCPServer(ctx context.Context, serverName, command string, args []string) error {
	return r.LoadMCPServerWithEnv(ctx, serverName, command, args, nil)
}

// LoadMCPServerWithEnv connects to an MCP server over stdio with optional environment variables.
func (r *Registry) LoadMCPServerWithEnv(ctx context.Context, serverName, command string, args []string, env []string) error {
	return r.loadMCP(ctx, serverName, mcpTarget{Command: command, Args: args, Env: env})
}

// LoadRemoteMCPServer connects to an MCP server over HTTP. transport is "http"
// (Streamable HTTP), "sse", or "" to try http and then sse. Header values and the
// URL may reference ${ENV_VAR}s.
func (r *Registry) LoadRemoteMCPServer(ctx context.Context, serverName, rawURL, transport string, headers map[string]string) error {
	kind, err := normalizeMCPTransport(transport)
	if err != nil {
		return err
	}
	if kind == mcpTransportStdio {
		return fmt.Errorf("mcp: a url cannot be reached over stdio")
	}
	return r.loadMCP(ctx, serverName, mcpTarget{URL: rawURL, Headers: headers, Transport: kind})
}

// ListMCPServers returns a copy of connected MCP server summaries.
func (r *Registry) ListMCPServers() []MCPServerSummary {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]MCPServerSummary, 0, len(r.mcpServers))
	for _, s := range r.mcpServers {
		names := []string{}
		for _, name := range s.Tools {
			if t, ok := r.tools[name].(*boundMCPTool); ok && t.binding == s.binding {
				names = append(names, name)
			}
		}
		out = append(out, MCPServerSummary{Name: s.Name, Command: s.Command, URL: s.URL, Transport: s.Transport, Tools: names})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Get returns a registered tool by name.
func (r *Registry) Get(name string) (einotool.BaseTool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[strings.TrimSpace(name)]
	return t, ok
}

// GetAllTools returns all currently registered tools.
func (r *Registry) GetAllTools() []einotool.BaseTool {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.sortedToolsLocked()
}

// sortedToolsLocked returns the tools ordered by registration name. The caller holds r.mu.
// The tool list is part of the request prefix sent to the model, and Go map iteration
// order is random: iterating r.tools directly changes the prefix on every call and
// defeats the provider's prefix cache.
func (r *Registry) sortedToolsLocked() []einotool.BaseTool {
	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	list := make([]einotool.BaseTool, 0, len(names))
	for _, name := range names {
		list = append(list, r.tools[name])
	}
	return list
}

// RemoveTool deletes a tool by its name from the registry.
func (r *Registry) RemoveTool(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tools, name)
}

// RemoveToolsWithPrefix deletes all tools whose names start with the given prefix.
func (r *Registry) RemoveToolsWithPrefix(prefix string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for name := range r.tools {
		if strings.HasPrefix(name, prefix) {
			delete(r.tools, name)
		}
	}
}

// HasMCPServer reports whether a server with this exact name is connected.
func (r *Registry) HasMCPServer(serverName string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.mcpServers[serverName]
	return ok
}

// noteProjectMCPServers replaces the set of servers the active project claimed.
// ReloadProjectMCPServers uses it to unload exactly those on workspace switch.
func (r *Registry) noteProjectMCPServers(names []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.projectMCP = make(map[string]bool, len(names))
	for _, n := range names {
		r.projectMCP[n] = true
	}
}

func (r *Registry) projectMCPServerNames() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.projectMCP))
	for n := range r.projectMCP {
		out = append(out, n)
	}
	return out
}

// UnloadMCPServer removes an MCP server summary, closes its stdio client, and deletes all tools it registered.
func (r *Registry) UnloadMCPServer(serverName string) int {
	return r.unloadMCP(strings.TrimSpace(serverName))
}
