package bridge

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"

	"agentgo/internal/tools"
)

// Connectors: the settings page's view of MCP servers. What a person adds here
// lives in <data dir>/mcp_servers.json (read at every start, see
// tools.Registry.SetMCPConfigDir); servers that came from a workspace file or from
// the agent itself are listed too but are read-only.
//
// Secrets are write-only: an environment value, an access token or a URL query
// string never leaves this process once saved. The page gets names and flags
// (env_keys, token_set), and an edit that leaves a secret empty keeps the saved one.

// MCPConnectorView is one connector as the page shows it.
type MCPConnectorView struct {
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`   // "local" (a program on this computer) | "remote" (a web address)
	Source      string   `json:"source"` // "user" (editable here) | "other" (workspace file or agent tool)
	Enabled     bool     `json:"enabled"`
	Connected   bool     `json:"connected"`
	Description string   `json:"description"`
	Command     string   `json:"command"`   // local: the program, never its arguments
	Args        []string `json:"args"`      // local, user-added only (needed to edit)
	EnvKeys     []string `json:"env_keys"`  // local: variable names only
	Address     string   `json:"address"`   // remote: no credentials, query string or fragment
	Transport   string   `json:"transport"` // "", "http" or "sse" as saved; what actually connected when it did
	TokenSet    bool     `json:"token_set"` // remote: an Authorization header is saved
	Tools       []string `json:"tools"`     // the server's own tool names while connected
	Error       string   `json:"error"`     // why the last attempt in this session failed
}

// MCPConnectorList is everything the page needs in one call.
type MCPConnectorList struct {
	ConfigPath string             `json:"config_path"`
	Problem    string             `json:"problem"` // the config file could not be read; nothing is overwritten
	Connectors []MCPConnectorView `json:"connectors"`
}

// MCPConnectorRequest is the add/edit form. Empty secrets keep what is saved.
type MCPConnectorRequest struct {
	Create      bool              `json:"create"` // adding: refuse a name that is already taken
	Name        string            `json:"name"`
	Kind        string            `json:"kind"` // "local" | "remote"
	Description string            `json:"description"`
	Command     string            `json:"command"`
	Args        []string          `json:"args"`
	Env         map[string]string `json:"env"` // the wanted variable set; an empty value keeps the saved one
	URL         string            `json:"url"` // empty keeps the saved address
	Transport   string            `json:"transport"`
	Token       string            `json:"token"`       // sent as "Authorization: Bearer <token>"
	ClearToken  bool              `json:"clear_token"` // drop the saved token
	Enabled     bool              `json:"enabled"`     // connect now and at every start
}

// MCPTestResult is the outcome of a trial connection (nothing is mounted).
type MCPTestResult struct {
	OK        bool     `json:"ok"`
	Error     string   `json:"error"`
	Transport string   `json:"transport"`
	Tools     []string `json:"tools"`
}

var (
	// Serialises everything that changes the config file or a connection, so two
	// quick clicks cannot interleave their read-modify-write.
	mcpConnectorsMu sync.Mutex
	// config path + NUL + name → the last failed attempt's error text.
	mcpErrors sync.Map

	mcpEnvNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

func mcpErrKey(path, name string) string { return path + "\x00" + name }

func (s *AppService) mcpRegistry() (*tools.Registry, string, error) {
	if s.rt == nil || s.rt.toolReg == nil {
		return nil, "", errors.New("连接器暂时用不了：工具还没有启动")
	}
	path := s.rt.toolReg.MCPConfigPath()
	if path == "" {
		return nil, "", errors.New("连接器暂时用不了：没有可保存配置的位置")
	}
	return s.rt.toolReg, path, nil
}

// ListMCPConnectors lists the connectors saved here plus those that came from
// elsewhere and are running.
func (s *AppService) ListMCPConnectors() (MCPConnectorList, error) {
	reg, path, err := s.mcpRegistry()
	if err != nil {
		return MCPConnectorList{}, err
	}
	return mcpSnapshot(reg, path), nil
}

// SaveMCPConnector adds or edits a connector. When it is enabled it connects first and
// saves only if that worked, so a typo never replaces a working connection.
func (s *AppService) SaveMCPConnector(req MCPConnectorRequest) (MCPConnectorList, error) {
	reg, path, err := s.mcpRegistry()
	if err != nil {
		return MCPConnectorList{}, err
	}
	mcpConnectorsMu.Lock()
	defer mcpConnectorsMu.Unlock()

	name := strings.TrimSpace(req.Name)
	if !tools.ValidMCPServerName(name) {
		return MCPConnectorList{}, errors.New("名称只能用英文字母、数字、下划线和短横线，最长 40 个字符")
	}
	file, err := tools.ReadMCPConfig(path)
	if err != nil {
		return MCPConnectorList{}, fmt.Errorf("连接器配置文件读不了，已停止保存以免覆盖：%w", err)
	}
	saved, exists := file.MCPServers[name]
	if req.Create && (exists || mcpRunning(reg, name)) {
		return MCPConnectorList{}, fmt.Errorf("已经有叫「%s」的连接器了，换个名字", name)
	}
	if !req.Create && !exists {
		return MCPConnectorList{}, errors.New("没有找到这个连接器，可能已被删除")
	}
	var base *tools.MCPServerConfig
	if exists {
		base = &saved
	}
	cfg, err := buildMCPConnector(req, base)
	if err != nil {
		return MCPConnectorList{}, err
	}
	if cfg.Disabled {
		reg.UnloadMCPServer(name)
	} else {
		sum, cerr := reg.ConnectMCPServer(context.Background(), name, cfg)
		if cerr != nil {
			mcpErrors.Store(mcpErrKey(path, name), cerr.Error())
			return mcpSnapshot(reg, path), cerr
		}
		cfg = rememberMCPTransport(cfg, sum)
	}
	mcpErrors.Delete(mcpErrKey(path, name))
	if err := tools.UpsertMCPConfig(path, name, cfg); err != nil {
		return mcpSnapshot(reg, path), fmt.Errorf("已连接，但没能保存设置，下次启动会丢失：%w", err)
	}
	return mcpSnapshot(reg, path), nil
}

// SetMCPConnectorEnabled switches a saved connector on (connecting it, which is
// also how a failed one is retried) or off.
func (s *AppService) SetMCPConnectorEnabled(name string, enabled bool) (MCPConnectorList, error) {
	reg, path, err := s.mcpRegistry()
	if err != nil {
		return MCPConnectorList{}, err
	}
	mcpConnectorsMu.Lock()
	defer mcpConnectorsMu.Unlock()

	name = strings.TrimSpace(name)
	file, err := tools.ReadMCPConfig(path)
	if err != nil {
		return MCPConnectorList{}, fmt.Errorf("连接器配置文件读不了：%w", err)
	}
	cfg, exists := file.MCPServers[name]
	if !exists {
		return MCPConnectorList{}, errors.New("只能启用或停用在这里添加的连接器")
	}
	if enabled {
		cfg.Disabled = false
		sum, cerr := reg.ConnectMCPServer(context.Background(), name, cfg)
		if cerr != nil {
			mcpErrors.Store(mcpErrKey(path, name), cerr.Error())
			return mcpSnapshot(reg, path), cerr
		}
		cfg = rememberMCPTransport(cfg, sum)
	} else {
		reg.UnloadMCPServer(name)
		cfg.Disabled = true
	}
	mcpErrors.Delete(mcpErrKey(path, name))
	if err := tools.UpsertMCPConfig(path, name, cfg); err != nil {
		return mcpSnapshot(reg, path), fmt.Errorf("没能保存设置：%w", err)
	}
	return mcpSnapshot(reg, path), nil
}

// RemoveMCPConnector disconnects a connector and forgets it.
func (s *AppService) RemoveMCPConnector(name string) (MCPConnectorList, error) {
	reg, path, err := s.mcpRegistry()
	if err != nil {
		return MCPConnectorList{}, err
	}
	mcpConnectorsMu.Lock()
	defer mcpConnectorsMu.Unlock()

	name = strings.TrimSpace(name)
	file, err := tools.ReadMCPConfig(path)
	if err != nil {
		return MCPConnectorList{}, fmt.Errorf("连接器配置文件读不了：%w", err)
	}
	if _, exists := file.MCPServers[name]; !exists {
		return MCPConnectorList{}, errors.New("这个连接器不是在这里添加的，只能在它原来的位置删除")
	}
	reg.UnloadMCPServer(name)
	if err := tools.RemoveMCPConfig(path, name); err != nil {
		return mcpSnapshot(reg, path), fmt.Errorf("没能删除设置：%w", err)
	}
	mcpErrors.Delete(mcpErrKey(path, name))
	return mcpSnapshot(reg, path), nil
}

// TestMCPConnector tries the form's settings without saving or mounting anything.
func (s *AppService) TestMCPConnector(ctx context.Context, req MCPConnectorRequest) MCPTestResult {
	fail := func(msg string) MCPTestResult { return MCPTestResult{Error: msg, Tools: []string{}} }
	_, path, err := s.mcpRegistry()
	if err != nil {
		return fail(err.Error())
	}
	var base *tools.MCPServerConfig
	if file, rerr := tools.ReadMCPConfig(path); rerr == nil {
		if saved, ok := file.MCPServers[strings.TrimSpace(req.Name)]; ok {
			base = &saved
		}
	}
	cfg, err := buildMCPConnector(req, base)
	if err != nil {
		return fail(err.Error())
	}
	probe, err := tools.ProbeMCPServer(ctx, cfg)
	if err != nil {
		res := fail(err.Error())
		res.Transport = probe.Transport
		return res
	}
	return MCPTestResult{OK: true, Transport: probe.Transport, Tools: probe.Tools}
}

func mcpRunning(reg *tools.Registry, name string) bool {
	for _, sum := range reg.ListMCPServers() {
		if sum.Name == name {
			return true
		}
	}
	return false
}

// rememberMCPTransport stores the transport that worked for a remote server
// that was left on auto, so the next start does not probe both again.
func rememberMCPTransport(cfg tools.MCPServerConfig, sum tools.MCPServerSummary) tools.MCPServerConfig {
	if strings.TrimSpace(cfg.URL) != "" && strings.TrimSpace(cfg.Type) == "" &&
		(sum.Transport == "http" || sum.Transport == "sse") {
		cfg.Type = sum.Transport
	}
	return cfg
}

// buildMCPConnector turns the form into a config entry, filling secrets the form
// left empty from what is already saved (base, nil for a new connector).
func buildMCPConnector(req MCPConnectorRequest, base *tools.MCPServerConfig) (tools.MCPServerConfig, error) {
	cfg := tools.MCPServerConfig{Description: strings.TrimSpace(req.Description), Disabled: !req.Enabled}
	if len([]rune(cfg.Description)) > 200 {
		return cfg, errors.New("说明太长了，请控制在 200 字以内")
	}
	switch req.Kind {
	case "local":
		return buildLocalConnector(cfg, req, base)
	case "remote":
		return buildRemoteConnector(cfg, req, base)
	}
	return cfg, errors.New("请先选择连接方式")
}

func buildLocalConnector(cfg tools.MCPServerConfig, req MCPConnectorRequest, base *tools.MCPServerConfig) (tools.MCPServerConfig, error) {
	cfg.Command = strings.TrimSpace(req.Command)
	if cfg.Command == "" {
		return cfg, errors.New("请填写要运行的程序")
	}
	if strings.ContainsAny(cfg.Command, "\r\n") {
		return cfg, errors.New("程序名不能换行")
	}
	for _, a := range req.Args {
		if a = strings.TrimSpace(a); a != "" {
			cfg.Args = append(cfg.Args, a)
		}
	}
	var savedEnv map[string]string
	if base != nil && strings.TrimSpace(base.Command) != "" {
		savedEnv, cfg.Cwd = base.Env, base.Cwd
	}
	keys := make([]string, 0, len(req.Env))
	for k := range req.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, raw := range keys {
		key := strings.TrimSpace(raw)
		if !mcpEnvNameRe.MatchString(key) {
			return cfg, fmt.Errorf("环境变量名「%s」不对：只能用英文字母、数字和下划线，且不能以数字开头", key)
		}
		value := strings.TrimSpace(req.Env[raw])
		if value == "" {
			kept, ok := savedEnv[key]
			if !ok || kept == "" {
				return cfg, fmt.Errorf("请填写环境变量「%s」的值", key)
			}
			value = kept
		}
		if cfg.Env == nil {
			cfg.Env = map[string]string{}
		}
		cfg.Env[key] = value
	}
	return cfg, nil
}

func buildRemoteConnector(cfg tools.MCPServerConfig, req MCPConnectorRequest, base *tools.MCPServerConfig) (tools.MCPServerConfig, error) {
	rawURL := strings.TrimSpace(req.URL)
	var savedHeaders map[string]string
	if base != nil && strings.TrimSpace(base.URL) != "" {
		savedHeaders = base.Headers
		if rawURL == "" {
			rawURL = strings.TrimSpace(base.URL)
		}
	}
	if rawURL == "" {
		return cfg, errors.New("请填写服务地址")
	}
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return cfg, errors.New("服务地址要以 http:// 或 https:// 开头")
	}
	if strings.ContainsAny(rawURL, " \t\r\n") {
		return cfg, errors.New("服务地址里不能有空格或换行")
	}
	cfg.URL = rawURL
	switch t := strings.ToLower(strings.TrimSpace(req.Transport)); t {
	case "", "http", "sse":
		cfg.Type = t
	default:
		return cfg, errors.New("通信方式只能选「自动」「HTTP」或「SSE」")
	}
	headers := make(map[string]string, len(savedHeaders)+1)
	for k, v := range savedHeaders {
		headers[k] = v
	}
	if req.ClearToken {
		dropHeader(headers, "Authorization")
	}
	if token := strings.TrimSpace(req.Token); token != "" {
		if strings.ContainsAny(token, "\r\n") {
			return cfg, errors.New("访问口令里不能有换行，请重新粘贴")
		}
		value := token
		if !strings.HasPrefix(strings.ToLower(token), "bearer ") {
			value = "Bearer " + token
		}
		dropHeader(headers, "Authorization")
		headers["Authorization"] = value
	}
	if len(headers) > 0 {
		cfg.Headers = headers
	}
	return cfg, nil
}

func dropHeader(headers map[string]string, name string) {
	for k := range headers {
		if strings.EqualFold(strings.TrimSpace(k), name) {
			delete(headers, k)
		}
	}
}

func hasHeader(headers map[string]string, name string) bool {
	for k, v := range headers {
		if strings.EqualFold(strings.TrimSpace(k), name) && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

// mcpAddressOf is the form of a saved address that is safe to show.
func mcpAddressOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return u.String()
}

// mcpSnapshot merges the saved connectors with what is running right now.
func mcpSnapshot(reg *tools.Registry, path string) MCPConnectorList {
	out := MCPConnectorList{ConfigPath: path, Connectors: []MCPConnectorView{}}
	file, err := tools.ReadMCPConfig(path)
	if err != nil {
		out.Problem = err.Error()
		file = &tools.MCPConfigFile{}
	}
	running := map[string]tools.MCPServerSummary{}
	for _, sum := range reg.ListMCPServers() {
		running[sum.Name] = sum
	}

	names := make([]string, 0, len(file.MCPServers))
	for name := range file.MCPServers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		cfg := file.MCPServers[name]
		sum, on := running[name]
		view := MCPConnectorView{
			Name: name, Source: "user", Enabled: !cfg.Disabled, Connected: on,
			Description: cfg.Description, Args: []string{}, EnvKeys: []string{}, Tools: []string{},
			Transport: strings.TrimSpace(cfg.Type),
		}
		if v, ok := mcpErrors.Load(mcpErrKey(path, name)); ok {
			view.Error, _ = v.(string)
		}
		if strings.TrimSpace(cfg.URL) != "" {
			view.Kind, view.Address = "remote", mcpAddressOf(cfg.URL)
			view.TokenSet = hasHeader(cfg.Headers, "Authorization")
		} else {
			view.Kind, view.Command = "local", cfg.Command
			view.Args = append(view.Args, cfg.Args...)
			for k := range cfg.Env {
				view.EnvKeys = append(view.EnvKeys, k)
			}
			sort.Strings(view.EnvKeys)
		}
		if on {
			view.Transport = firstNonEmpty(sum.Transport, view.Transport)
			view.Tools = shortToolNames(name, sum.Tools)
		}
		out.Connectors = append(out.Connectors, view)
	}

	var others []string
	for name := range running {
		if _, saved := file.MCPServers[name]; !saved {
			others = append(others, name)
		}
	}
	sort.Strings(others)
	for _, name := range others {
		sum := running[name]
		view := MCPConnectorView{
			Name: name, Source: "other", Enabled: true, Connected: true,
			Args: []string{}, EnvKeys: []string{}, Transport: sum.Transport,
			Tools: shortToolNames(name, sum.Tools),
		}
		if sum.URL != "" {
			view.Kind, view.Address = "remote", sum.URL
		} else {
			view.Kind, view.Command = "local", sum.Command
		}
		out.Connectors = append(out.Connectors, view)
	}
	return out
}

func shortToolNames(server string, full []string) []string {
	out := make([]string, 0, len(full))
	for _, n := range full {
		out = append(out, strings.TrimPrefix(n, server+"_"))
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
