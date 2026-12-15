package extpack

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"agentgo/internal/processutil"
)

// ServiceStatus is the runtime health view of a background service declared by an Extension Pack.
type ServiceStatus struct {
	PackID      string `json:"pack_id"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	State       string `json:"state"` // running | external | starting | stopped | error
	PID         int    `json:"pid,omitempty"`
	Managed     bool   `json:"managed"`
	HealthURL   string `json:"health_url,omitempty"`
	WebUIURL    string `json:"web_ui_url,omitempty"`
	LogPath     string `json:"log_path,omitempty"`
	LastError   string `json:"last_error,omitempty"`
}

type managedService struct {
	spec    ResolvedService
	status  ServiceStatus
	cmd     *exec.Cmd
	logFile *os.File
	done    chan struct{}
}

// ServiceManager supervises background daemon services declared by enabled Extension Packs.
// It adopts already-healthy external services without spawning duplicates, and only stops
// child processes that it launched itself.
type ServiceManager struct {
	mu      sync.Mutex
	logDir  string
	entries map[string]*managedService
	client  *http.Client
}

// NewServiceManager constructs a manager writing child logs under logDir.
func NewServiceManager(logDir string) *ServiceManager {
	return &ServiceManager{
		logDir:  strings.TrimSpace(logDir),
		entries: map[string]*managedService{},
		client:  &http.Client{Timeout: 2 * time.Second},
	}
}

func serviceKey(packID, id string) string {
	return strings.TrimSpace(packID) + ":" + strings.TrimSpace(id)
}

func serviceSpecEqual(a, b ResolvedService) bool {
	if a.PackID != b.PackID || a.Decl.ID != b.Decl.ID ||
		a.Decl.Command != b.Decl.Command || a.Decl.Cwd != b.Decl.Cwd ||
		a.Decl.HealthURL != b.Decl.HealthURL || len(a.Decl.Args) != len(b.Decl.Args) {
		return false
	}
	for i := range a.Decl.Args {
		if a.Decl.Args[i] != b.Decl.Args[i] {
			return false
		}
	}
	return true
}

func serviceAutoStart(d ServiceDecl) bool {
	if d.AutoStart == nil {
		return true
	}
	return *d.AutoStart
}

// Sync reconciles active extension services with running processes.
func (m *ServiceManager) Sync(services []ResolvedService) {
	if m == nil {
		return
	}
	desired := make(map[string]ResolvedService, len(services))
	for _, s := range services {
		k := serviceKey(s.PackID, s.Decl.ID)
		if strings.TrimSpace(s.Decl.ID) == "" || strings.TrimSpace(s.Decl.Command) == "" {
			continue
		}
		desired[k] = s
	}

	m.mu.Lock()
	// Stop removed or changed managed services.
	for k, cur := range m.entries {
		next, keep := desired[k]
		if !keep || !serviceSpecEqual(cur.spec, next) {
			m.stopEntryLocked(cur)
			delete(m.entries, k)
		}
	}
	// Start or adopt desired services.
	var toStart []ResolvedService
	for k, spec := range desired {
		if cur, exists := m.entries[k]; exists {
			if cur.status.State == "running" || cur.status.State == "starting" || cur.status.State == "external" {
				continue
			}
		}
		toStart = append(toStart, spec)
	}
	m.mu.Unlock()

	for _, spec := range toStart {
		if !serviceAutoStart(spec.Decl) {
			m.mu.Lock()
			m.entries[serviceKey(spec.PackID, spec.Decl.ID)] = &managedService{
				spec: spec,
				status: ServiceStatus{
					PackID:      spec.PackID,
					ID:          spec.Decl.ID,
					Name:        nonEmpty(spec.Decl.Name, spec.Decl.ID),
					Description: spec.Decl.Description,
					State:       "stopped",
					HealthURL:   spec.Decl.HealthURL,
					WebUIURL:    spec.Decl.WebUIURL,
				},
			}
			m.mu.Unlock()
			continue
		}
		_, _ = m.startOrAdopt(spec)
	}
}

func (m *ServiceManager) startOrAdopt(spec ResolvedService) (ServiceStatus, error) {
	key := serviceKey(spec.PackID, spec.Decl.ID)
	name := nonEmpty(spec.Decl.Name, spec.Decl.ID)

	// If health_url is already returning 2xx, adopt external process instead of spawning a duplicate.
	if spec.Decl.HealthURL != "" && m.probeHealth(spec.Decl.HealthURL) {
		st := ServiceStatus{
			PackID:      spec.PackID,
			ID:          spec.Decl.ID,
			Name:        name,
			Description: spec.Decl.Description,
			State:       "external",
			Managed:     false,
			HealthURL:   spec.Decl.HealthURL,
			WebUIURL:    spec.Decl.WebUIURL,
		}
		m.mu.Lock()
		m.entries[key] = &managedService{spec: spec, status: st}
		m.mu.Unlock()
		return st, nil
	}

	cmd := exec.Command(spec.Decl.Command, spec.Decl.Args...)
	if strings.TrimSpace(spec.Decl.Cwd) != "" {
		cmd.Dir = spec.Decl.Cwd
	} else if strings.TrimSpace(spec.ExtDir) != "" {
		cmd.Dir = spec.ExtDir
	}
	if len(spec.Decl.Env) > 0 {
		env := append([]string{}, os.Environ()...)
		for k, v := range spec.Decl.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
	}
	processutil.HideWindow(cmd)

	var logPath string
	var lf *os.File
	if m.logDir != "" {
		if err := os.MkdirAll(m.logDir, 0o755); err == nil {
			logPath = filepath.Join(m.logDir, fmt.Sprintf("ext-%s-%s.log", spec.PackID, spec.Decl.ID))
			if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
				lf = f
				cmd.Stdout = f
				cmd.Stderr = f
			}
		}
	}

	if err := cmd.Start(); err != nil {
		if lf != nil {
			_ = lf.Close()
		}
		st := ServiceStatus{
			PackID:      spec.PackID,
			ID:          spec.Decl.ID,
			Name:        name,
			Description: spec.Decl.Description,
			State:       "error",
			Managed:     false,
			HealthURL:   spec.Decl.HealthURL,
			WebUIURL:    spec.Decl.WebUIURL,
			LogPath:     logPath,
			LastError:   err.Error(),
		}
		m.mu.Lock()
		m.entries[key] = &managedService{spec: spec, status: st}
		m.mu.Unlock()
		return st, err
	}

	initialState := "running"
	if spec.Decl.HealthURL != "" {
		initialState = "starting"
	}
	doneCh := make(chan struct{})
	entry := &managedService{
		spec:    spec,
		cmd:     cmd,
		logFile: lf,
		done:    doneCh,
		status: ServiceStatus{
			PackID:      spec.PackID,
			ID:          spec.Decl.ID,
			Name:        name,
			Description: spec.Decl.Description,
			State:       initialState,
			PID:         cmd.Process.Pid,
			Managed:     true,
			HealthURL:   spec.Decl.HealthURL,
			WebUIURL:    spec.Decl.WebUIURL,
			LogPath:     logPath,
		},
	}

	m.mu.Lock()
	if prev, ok := m.entries[key]; ok {
		m.stopEntryLocked(prev)
	}
	m.entries[key] = entry
	m.mu.Unlock()

	go func() {
		err := cmd.Wait()
		close(doneCh)
		m.mu.Lock()
		defer m.mu.Unlock()
		if entry.logFile != nil {
			_ = entry.logFile.Close()
			entry.logFile = nil
		}
		if cur, ok := m.entries[key]; ok && cur == entry {
			entry.status.PID = 0
			if entry.status.State != "stopped" {
				if err != nil {
					entry.status.State = "error"
					entry.status.LastError = err.Error()
				} else {
					entry.status.State = "stopped"
				}
			}
		}
	}()

	if spec.Decl.HealthURL != "" {
		// Brief inline wait so fast local servers are ready before Sync returns.
		if m.waitHealth(entry, 2500*time.Millisecond) {
			m.mu.Lock()
			entry.status.State = "running"
			entry.status.LastError = ""
			st := entry.status
			m.mu.Unlock()
			return st, nil
		}
		timeoutSec := spec.Decl.ReadyTimeoutSec
		if timeoutSec <= 0 {
			timeoutSec = 15
		}
		go func() {
			if m.waitHealth(entry, time.Duration(timeoutSec)*time.Second) {
				m.mu.Lock()
				if entry.status.State == "starting" {
					entry.status.State = "running"
					entry.status.LastError = ""
				}
				m.mu.Unlock()
			}
		}()
	}

	m.mu.Lock()
	st := entry.status
	m.mu.Unlock()
	return st, nil
}

func (m *ServiceManager) waitHealth(entry *managedService, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-entry.done:
			return false
		default:
		}
		if m.probeHealth(entry.spec.Decl.HealthURL) {
			return true
		}
		time.Sleep(250 * time.Millisecond)
	}
	return m.probeHealth(entry.spec.Decl.HealthURL)
}

func (m *ServiceManager) probeHealth(rawURL string) bool {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return false
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return false
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

// EnsureReady waits until the named service's health URL responds 2xx or timeout elapses.
func (m *ServiceManager) EnsureReady(ctx context.Context, packID, svcID string, timeout time.Duration) error {
	if m == nil {
		return nil
	}
	key := serviceKey(packID, svcID)
	m.mu.Lock()
	entry := m.entries[key]
	m.mu.Unlock()
	if entry == nil {
		return fmt.Errorf("未找到扩展服务 %s", key)
	}
	if entry.spec.Decl.HealthURL == "" {
		return nil
	}
	if m.probeHealth(entry.spec.Decl.HealthURL) {
		m.mu.Lock()
		if entry.status.State == "starting" {
			entry.status.State = "running"
		}
		m.mu.Unlock()
		return nil
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if entry.done != nil {
			select {
			case <-entry.done:
				m.mu.Lock()
				lastErr := entry.status.LastError
				m.mu.Unlock()
				if lastErr != "" {
					return fmt.Errorf("扩展服务已退出: %s", lastErr)
				}
				return fmt.Errorf("扩展服务已退出")
			default:
			}
		}
		if m.probeHealth(entry.spec.Decl.HealthURL) {
			m.mu.Lock()
			if entry.status.State == "starting" || entry.status.State == "stopped" {
				if entry.status.Managed {
					entry.status.State = "running"
				} else {
					entry.status.State = "external"
				}
			}
			m.mu.Unlock()
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("等待扩展服务 %s 就绪超时（%s）", key, entry.spec.Decl.HealthURL)
}

// Restart stops a managed service (if managed) and launches it again.
func (m *ServiceManager) Restart(packID, svcID string) (ServiceStatus, error) {
	if m == nil {
		return ServiceStatus{}, fmt.Errorf("service manager unavailable")
	}
	key := serviceKey(packID, svcID)
	m.mu.Lock()
	entry := m.entries[key]
	if entry == nil {
		m.mu.Unlock()
		return ServiceStatus{}, fmt.Errorf("未找到扩展服务 %s", key)
	}
	spec := entry.spec
	m.stopEntryLocked(entry)
	delete(m.entries, key)
	m.mu.Unlock()
	return m.startOrAdopt(spec)
}

// StopAll cleanly terminates all child processes launched by this manager.
func (m *ServiceManager) StopAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, entry := range m.entries {
		m.stopEntryLocked(entry)
		delete(m.entries, k)
	}
}

func (m *ServiceManager) stopEntryLocked(entry *managedService) {
	if entry == nil {
		return
	}
	if entry.status.Managed && entry.cmd != nil && entry.cmd.Process != nil {
		entry.status.State = "stopped"
		_ = entry.cmd.Process.Kill()
		if entry.done != nil {
			select {
			case <-entry.done:
			case <-time.After(1500 * time.Millisecond):
			}
		}
	}
	if entry.logFile != nil {
		_ = entry.logFile.Close()
		entry.logFile = nil
	}
}

// Statuses returns live statuses for all registered extension services sorted by PackID/ID.
func (m *ServiceManager) Statuses() []ServiceStatus {
	if m == nil {
		return []ServiceStatus{}
	}
	m.mu.Lock()
	snapshot := make([]*managedService, 0, len(m.entries))
	for _, e := range m.entries {
		snapshot = append(snapshot, e)
	}
	m.mu.Unlock()

	out := make([]ServiceStatus, 0, len(snapshot))
	for _, entry := range snapshot {
		healthy := entry.spec.Decl.HealthURL != "" && m.probeHealth(entry.spec.Decl.HealthURL)
		m.mu.Lock()
		st := entry.status
		if entry.spec.Decl.HealthURL != "" {
			if healthy {
				if st.Managed {
					st.State = "running"
				} else {
					st.State = "external"
				}
				st.LastError = ""
				entry.status = st
			} else if !st.Managed && st.State == "external" {
				st.State = "stopped"
				entry.status = st
			}
		}
		m.mu.Unlock()
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PackID != out[j].PackID {
			return out[i].PackID < out[j].PackID
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func nonEmpty(a, b string) string {
	if s := strings.TrimSpace(a); s != "" {
		return s
	}
	return strings.TrimSpace(b)
}

func isLoopbackHost(host string) bool {
	h := strings.TrimSpace(strings.ToLower(host))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// ResolvePresetAPIKey resolves an API key for an extension-contributed LLM preset from
// env var, local file, or a strictly loopback-only local JSON endpoint.
func ResolvePresetAPIKey(ctx context.Context, preset ResolvedLLMPreset) (string, error) {
	if envName := strings.TrimSpace(preset.Decl.APIKeyEnv); envName != "" {
		if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
			return v, nil
		}
	}
	if filePath := strings.TrimSpace(preset.Decl.APIKeyFile); filePath != "" {
		raw, err := os.ReadFile(filePath)
		if err != nil {
			return "", fmt.Errorf("读取预设密钥文件失败: %w", err)
		}
		if v := strings.TrimSpace(string(raw)); v != "" {
			return v, nil
		}
	}
	if rawURL := strings.TrimSpace(preset.Decl.APIKeyURL); rawURL != "" {
		u, err := url.Parse(rawURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return "", fmt.Errorf("预设密钥地址无效: %q", rawURL)
		}
		if !isLoopbackHost(u.Hostname()) {
			return "", fmt.Errorf("安全限制：api_key_url 仅允许访问本机回环地址（收到 %q）", u.Hostname())
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return "", err
		}
		client := &http.Client{Timeout: 3 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			return "", fmt.Errorf("请求本机密钥接口失败: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", fmt.Errorf("本机密钥接口返回 HTTP %d", resp.StatusCode)
		}
		var payload struct {
			APIKey   string `json:"api_key"`
			Accounts []struct {
				APIKey string `json:"api_key"`
			} `json:"accounts"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&payload); err != nil {
			return "", fmt.Errorf("解析本机密钥响应失败: %w", err)
		}
		if k := strings.TrimSpace(payload.APIKey); k != "" {
			return k, nil
		}
		for _, acc := range payload.Accounts {
			if k := strings.TrimSpace(acc.APIKey); k != "" {
				return k, nil
			}
		}
	}
	return "", nil
}
