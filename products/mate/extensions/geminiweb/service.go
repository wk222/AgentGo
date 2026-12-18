package geminiweb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentgo/internal/extension"
)

type state struct {
	Enabled bool   `json:"enabled"`
	Port    int    `json:"port"`
	Key     string `json:"key"`
	Model   string `json:"model"`
}

type canonicalToolCall struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type canonicalRecord struct {
	Role       string              `json:"role"`
	Content    string              `json:"content"`
	ToolCalls  []canonicalToolCall `json:"tool_calls,omitempty"`
	ToolCallID string              `json:"tool_call_id,omitempty"`
	Name       string              `json:"name,omitempty"`
}

type conversation struct {
	mu         sync.Mutex
	key        string
	transcript []string
	// tools fingerprints the tool set already sent into this webpage chat.
	tools    string
	lastUsed time.Time
}

const maxTrackedConversations = 64

type Service struct {
	host extension.Host
	dir  string
	gate chan struct{}

	controlMu sync.Mutex

	mu            sync.RWMutex
	state         state
	server        *http.Server
	browser       webBrowser
	models        []Model
	timeout       time.Duration
	maxPrompt     int
	maxConcurrent int
	ctx           context.Context
	cancel        context.CancelFunc

	activeMu  sync.Mutex
	activeSeq int
	active    map[int]context.CancelFunc

	convMu sync.Mutex
	convs  map[string]*conversation
}

func newService(host extension.Host) (*Service, error) {
	dir := host.DataDir()
	if dir == "" {
		return nil, errors.New("Gemini Web data directory is empty")
	}
	if err := os.MkdirAll(filepath.Join(dir, "browser-profile"), 0o700); err != nil {
		return nil, err
	}
	s := &Service{
		host: host, dir: dir,
		state:   state{Key: randomID(), Model: defaultModel},
		browser: &browser{dir: dir, path: host.Config("browser_path", "")},
		active:  make(map[int]context.CancelFunc),
		convs:   make(map[string]*conversation),
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	seconds, err := strconv.Atoi(host.Config("timeout_seconds", "180"))
	if err != nil || seconds < 10 || seconds > 1800 {
		return nil, errors.New("timeout_seconds must be between 10 and 1800")
	}
	s.timeout = time.Duration(seconds) * time.Second
	s.maxPrompt, err = strconv.Atoi(host.Config("max_prompt_bytes", "262144"))
	if err != nil || s.maxPrompt < 1024 || s.maxPrompt > 4<<20 {
		return nil, errors.New("max_prompt_bytes must be between 1024 and 4194304")
	}
	s.maxConcurrent, err = strconv.Atoi(host.Config("max_concurrent", "2"))
	if err != nil || s.maxConcurrent < 1 || s.maxConcurrent > 8 {
		return nil, errors.New("max_concurrent must be between 1 and 8")
	}
	s.gate = make(chan struct{}, s.maxConcurrent)
	raw, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err == nil {
		if err := json.Unmarshal(raw, &s.state); err != nil {
			return nil, errors.New("invalid Gemini Web session.json")
		}
		if len(s.state.Key) < 32 || s.state.Port < 0 || s.state.Port > 65535 || s.state.Model == "" {
			return nil, errors.New("invalid Gemini Web saved state")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if s.state.Enabled {
		if err := s.listen(); err != nil {
			s.cancel()
			return nil, err
		}
	}
	return s, nil
}

func (s *Service) acquire(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case s.gate <- struct{}{}:
		return func() { <-s.gate }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.ctx.Done():
		return nil, errors.New("Gemini Web extension is stopping")
	}
}

// acquireAll drains every generation slot so shutdown/disable does not close
// the browser while a cancelled request is still using a page.
func (s *Service) acquireAll(ctx context.Context) (func(), error) {
	held := 0
	release := func() {
		for i := 0; i < held; i++ {
			<-s.gate
		}
	}
	for held < cap(s.gate) {
		select {
		case s.gate <- struct{}{}:
			held++
		case <-ctx.Done():
			release()
			return nil, ctx.Err()
		}
	}
	return release, nil
}

func (s *Service) addActive(cancel context.CancelFunc) int {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	s.activeSeq++
	id := s.activeSeq
	s.active[id] = cancel
	return id
}

func (s *Service) removeActive(id int) {
	s.activeMu.Lock()
	delete(s.active, id)
	s.activeMu.Unlock()
}

func (s *Service) cancelActive() {
	s.activeMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(s.active))
	for _, cancel := range s.active {
		cancels = append(cancels, cancel)
	}
	s.activeMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

func (s *Service) activeCount() int {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	return len(s.active)
}

func (s *Service) save() error {
	// Rename a complete, private file; never leave truncated endpoint credentials.
	raw, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir, ".session-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0o600); err == nil {
		_, err = f.Write(raw)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, filepath.Join(s.dir, "session.json"))
}

func endpointBase(port int) string {
	return fmt.Sprintf("http://127.0.0.1:%d/v1", port)
}

func (s *Service) base() string {
	s.mu.RLock()
	port := s.state.Port
	s.mu.RUnlock()
	return endpointBase(port)
}

// modelLimits supplies conservative limits for the website-backed connection.
// Google does not publish reliable per-account web limits, so these values are
// deliberately bounded and only claim the extension's own loopback endpoint.
func (s *Service) modelLimits(apiBase, model string) (window, maxOutput int, ok bool) {
	if strings.TrimSpace(apiBase) != s.base() {
		return 0, 0, false
	}
	lowered := strings.ToLower(model)
	if strings.Contains(lowered, "pro") || strings.Contains(lowered, "thinking") || strings.Contains(lowered, "advanced") {
		return 65536, 16384, true
	}
	return 32768, 8192, true
}

func (s *Service) listen() error {
	if s.server != nil {
		return nil
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", s.state.Port))
	if err != nil {
		return fmt.Errorf("Gemini Web local endpoint: %w", err)
	}
	s.state.Port = ln.Addr().(*net.TCPAddr).Port
	s.server = &http.Server{Handler: http.HandlerFunc(s.serveHTTP),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	server := s.server
	go func() { _ = server.Serve(ln) }()
	return nil
}

func (s *Service) call(ctx context.Context, action, payload string) map[string]any {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	switch action {
	case "disable", "logout":
		return s.disable(ctx, action == "logout")
	case "status":
		return s.status(ctx, false)
	case "refresh":
		return s.status(ctx, true)
	}
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	switch action {
	case "login":
		return s.login(ctx)
	case "models":
		models, err := s.browser.models(ctx)
		if err != nil {
			return failure(err)
		}
		s.mu.Lock()
		s.models = models
		s.mu.Unlock()
		return map[string]any{"ok": true, "models": models}
	case "connect":
		return s.connect(ctx, payload)
	case "diagnose":
		s.mu.RLock()
		enabled := s.state.Enabled
		s.mu.RUnlock()
		if !enabled {
			return failure(errors.New("请先打开 Google 登录窗口或启用扩展"))
		}
		r, err := s.browser.diagnose(ctx)
		if err != nil {
			return failure(err)
		}
		return map[string]any{"ok": true, "diagnostics": map[string]any{
			"ready": r.Ready, "title": r.Title, "origin": r.Origin,
			"editorFound": r.EditorFound, "signIn": r.SignIn, "menuFound": r.MenuFound,
			"sendFound": r.SendFound, "options": r.Options, "responses": r.Responses,
			"stopVisible": r.StopVisible, "errorText": r.ErrorText, "counts": r.Counts,
		}}
	default:
		return failure(errors.New("unknown Gemini Web action"))
	}
}

func (s *Service) login(ctx context.Context) map[string]any {
	s.mu.Lock()
	before := s.state
	s.state.Enabled = true
	if err := s.listen(); err != nil {
		s.state = before
		s.mu.Unlock()
		return failure(err)
	}
	if err := s.save(); err != nil {
		if !before.Enabled && s.server != nil {
			_ = s.server.Close()
			s.server = nil
		}
		s.state = before
		s.mu.Unlock()
		return failure(err)
	}
	s.mu.Unlock()
	if err := s.browser.launchLogin(ctx); err != nil {
		return failure(err)
	}
	return map[string]any{"ok": true, "enabled": true}
}

func (s *Service) connect(ctx context.Context, payload string) map[string]any {
	var p struct{ Model string }
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		return failure(errors.New("invalid model selection"))
	}
	s.mu.RLock()
	enabled := s.state.Enabled
	s.mu.RUnlock()
	if !enabled {
		return failure(errors.New("请先打开登录窗口"))
	}
	if err := s.browser.ready(ctx); err != nil {
		return failure(err)
	}
	if p.Model == "" {
		p.Model = defaultModel
	}
	if p.Model != defaultModel {
		models, err := s.browser.models(ctx)
		if err != nil {
			return failure(err)
		}
		found := false
		for _, m := range models {
			found = found || m.ID == p.Model
		}
		if !found {
			return failure(errors.New("当前网页菜单中没有该模型"))
		}
	}
	s.mu.Lock()
	previous := s.state.Model
	s.state.Model = p.Model
	if err := s.save(); err != nil {
		s.state.Model = previous
		s.mu.Unlock()
		return failure(err)
	}
	port := s.state.Port
	key := s.state.Key
	s.mu.Unlock()
	if err := s.host.BindLLM(endpointBase(port), key, p.Model); err != nil {
		s.mu.Lock()
		s.state.Model = previous
		_ = s.save()
		s.mu.Unlock()
		return failure(err)
	}
	return map[string]any{"ok": true, "model": p.Model}
}

func (s *Service) status(ctx context.Context, attach bool) map[string]any {
	s.mu.RLock()
	enabled := s.state.Enabled
	model := s.state.Model
	port := s.state.Port
	models := append([]Model(nil), s.models...)
	s.mu.RUnlock()
	if s.activeCount() > 0 || len(s.gate) > 0 {
		return map[string]any{"ok": true, "enabled": enabled, "busy": true, "model": model}
	}
	if !s.controlMu.TryLock() {
		return map[string]any{"ok": true, "enabled": enabled, "busy": true, "model": model}
	}
	defer s.controlMu.Unlock()
	ready := false
	if attach && enabled {
		if err := s.browser.open(ctx); err != nil {
			return failure(fmt.Errorf("无法连接已登录的浏览器，请先关闭登录窗口后重试: %w", err))
		}
	}
	ready = s.browser.ready(ctx) == nil
	base, _ := s.host.CurrentLLM()
	return map[string]any{
		"ok": true, "enabled": enabled, "ready": ready,
		"connected": enabled && base == endpointBase(port),
		"busy":      false, "model": model, "models": models,
	}
}

func (s *Service) disable(ctx context.Context, logout bool) map[string]any {
	s.mu.Lock()
	before := s.state.Enabled
	s.state.Enabled = false
	if err := s.save(); err != nil {
		s.state.Enabled = before
		s.mu.Unlock()
		return failure(err)
	}
	s.mu.Unlock()
	s.cancelActive()
	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	release, err := s.acquireAll(waitCtx)
	if err != nil {
		return failure(err)
	}
	defer release()
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	if logout {
		if err := s.browser.clear(ctx); err != nil {
			return failure(err)
		}
	}
	s.browser.close()
	s.mu.Lock()
	if s.server != nil {
		_ = s.server.Close()
		s.server = nil
	}
	s.mu.Unlock()
	result := map[string]any{"ok": true, "enabled": false,
		"message": "扩展已停用；如当前模型仍指向它，请在「模型服务」中选择其他连接。"}
	if logout {
		result["message"] = "独立浏览器的本地登录态已清除，扩展已停用；未撤销其他设备上的 Google 会话。请另选模型连接。"
	}
	return result
}

func failure(err error) map[string]any {
	return map[string]any{"ok": false, "error": err.Error()}
}

func (s *Service) close() {
	s.cancel()
	s.mu.RLock()
	server := s.server
	s.mu.RUnlock()
	if server != nil {
		_ = server.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if release, err := s.acquireAll(ctx); err == nil {
		defer release()
	}
	s.controlMu.Lock()
	s.browser.close()
	s.controlMu.Unlock()
}

// canonicalMessage is the comparison form of a message. Clients re-serialize
// the assistant turns this extension produced, so a turn that called tools is
// identified by its call ids alone (their text and argument formatting are not
// compared), and all other text is compared without surrounding whitespace.
func canonicalMessage(m message) (string, error) {
	text, err := textContent(m.Content)
	if err != nil {
		return "", err
	}
	text = strings.TrimSpace(text)
	calls := make([]canonicalToolCall, 0, len(m.ToolCalls))
	for _, c := range m.ToolCalls {
		args := strings.TrimSpace(c.Function.Arguments)
		if args != "" && json.Valid([]byte(args)) {
			var buf bytes.Buffer
			if json.Compact(&buf, []byte(args)) == nil {
				args = buf.String()
			}
		}
		if m.Role == "assistant" {
			args = ""
		}
		calls = append(calls, canonicalToolCall{
			ID: c.ID, Type: c.Type, Name: c.Function.Name, Arguments: args,
		})
	}
	if m.Role == "assistant" && len(calls) > 0 {
		text = ""
	}
	raw, err := json.Marshal(canonicalRecord{
		Role: m.Role, Content: text, ToolCalls: calls,
		ToolCallID: m.ToolCallID, Name: m.Name,
	})
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func canonicalMessages(msgs []message) ([]string, error) {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		c, err := canonicalMessage(m)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func answerMessage(a answer) message {
	m := message{Role: "assistant", Content: jsonText(a.Content)}
	if len(a.ToolCalls) > 0 {
		m.ToolCalls = a.ToolCalls
	}
	return m
}

func prefixEqual(full, prefix []string) bool {
	if len(full) < len(prefix) {
		return false
	}
	for i := range prefix {
		if full[i] != prefix[i] {
			return false
		}
	}
	return true
}

func (s *Service) matchConversation(canonical []string) *conversation {
	s.convMu.Lock()
	defer s.convMu.Unlock()
	var best *conversation
	for _, entry := range s.convs {
		if len(canonical) <= len(entry.transcript) || !prefixEqual(canonical, entry.transcript) {
			continue
		}
		if best == nil || entry.lastUsed.After(best.lastUsed) {
			best = entry
		}
	}
	return best
}

func (s *Service) removeConversation(entry *conversation) {
	if entry == nil {
		return
	}
	s.convMu.Lock()
	if current, ok := s.convs[entry.key]; ok && current == entry {
		delete(s.convs, entry.key)
	}
	s.convMu.Unlock()
}

func (s *Service) remember(entry *conversation, requestCanonical []string, tools string, a answer) {
	transcript := append([]string(nil), requestCanonical...)
	if m, err := canonicalMessage(answerMessage(a)); err == nil {
		transcript = append(transcript, m)
	}
	s.convMu.Lock()
	entry.transcript = transcript
	entry.tools = tools
	entry.lastUsed = time.Now()
	s.convs[entry.key] = entry
	if len(s.convs) > maxTrackedConversations {
		var oldestKey string
		var oldest time.Time
		for key, item := range s.convs {
			if key == entry.key {
				continue
			}
			if oldestKey == "" || item.lastUsed.Before(oldest) {
				oldestKey, oldest = key, item.lastUsed
			}
		}
		if oldestKey != "" {
			delete(s.convs, oldestKey)
		}
	}
	s.convMu.Unlock()
}

func (s *Service) transcriptSnapshot(entry *conversation) (transcript []string, tools string) {
	s.convMu.Lock()
	defer s.convMu.Unlock()
	return append([]string(nil), entry.transcript...), entry.tools
}

func isProtocolViolation(err error) bool {
	var pv protocolViolation
	return errors.As(err, &pv)
}

// maxRepairRounds bounds how often a malformed reply (bad envelope, unknown
// tool, non-object arguments) is corrected inside the same webpage chat before
// the request fails. Nothing is executed during these rounds.
const maxRepairRounds = 2

func (s *Service) repairConversation(ctx context.Context, req chatRequest, nonce, convKey string, parseErr error) (answer, error) {
	for round := 0; round < maxRepairRounds; round++ {
		text, err := s.browser.generate(ctx, generateRequest{
			Model: req.Model, Prompt: buildRepairPrompt(req, nonce, parseErr.Error()), Conversation: convKey,
			Complete: envelopeComplete(req),
		})
		if err != nil {
			return answer{}, parseErr
		}
		ans, err := parseReply(text, req, nonce)
		if err == nil {
			return ans, nil
		}
		if !isProtocolViolation(err) {
			return answer{}, err
		}
		parseErr = err
	}
	return answer{}, parseErr
}

// parseReply is parseAnswer that records the start of a rejected reply in the
// log, so a recurring protocol violation can be diagnosed from what the website
// actually said.
func parseReply(text string, req chatRequest, nonce string) (answer, error) {
	ans, err := parseAnswer(text, req, nonce)
	if err != nil && isProtocolViolation(err) {
		shown := []rune(strings.TrimSpace(text))
		if len(shown) > 700 {
			shown = append(shown[:700], '…')
		}
		log.Printf("[geminiweb] reply rejected: %v; reply=%q", err, string(shown))
	}
	return ans, err
}

// finishTurn turns the website's reply into one the host can act on, working
// inside the same webpage chat: a malformed reply is corrected (maxRepairRounds)
// and a reply that only asks the helper tools gets their results (at most
// maxHelperRounds times), neither of which involves AgentGo.
func (s *Service) finishTurn(ctx context.Context, req chatRequest, nonce, convKey, text string) (answer, error) {
	for round := 0; ; round++ {
		ans, err := parseReply(text, req, nonce)
		if err != nil {
			if !isProtocolViolation(err) {
				return answer{}, err
			}
			if ans, err = s.repairConversation(ctx, req, nonce, convKey, err); err != nil {
				return answer{}, err
			}
		}
		if !isHelperTurn(ans) {
			return ans, nil
		}
		if round == maxHelperRounds {
			return answer{}, protocolViolation{"Gemini 反复查询工具信息而没有作答；未执行任何工具"}
		}
		prompt, err := buildHelperPrompt(req, ans.ToolCalls, nonce)
		if err != nil {
			return answer{}, err
		}
		if text, err = s.browser.generate(ctx, generateRequest{
			Model: req.Model, Prompt: prompt, Conversation: convKey, Complete: envelopeComplete(req),
		}); err != nil {
			return answer{}, err
		}
	}
}

// trackedMessages is the conversation as this extension remembers it: no system
// prompt (it may change every turn) and one assistant record per turn. The
// Responses API replays a turn's text and each of its tool calls as separate
// items; they are folded back into the single assistant message the extension
// answered with, or no later request would match the remembered chat.
func trackedMessages(msgs []message) []message {
	out := make([]message, 0, len(msgs))
	for _, m := range msgs {
		if m.Role == "system" || m.Role == "developer" {
			continue
		}
		if n := len(out); n > 0 && m.Role == "assistant" && len(m.ToolCalls) > 0 && out[n-1].Role == "assistant" {
			if text, err := textContent(m.Content); err == nil && strings.TrimSpace(text) == "" {
				prev := out[n-1]
				prev.ToolCalls = append(append([]toolCall(nil), prev.ToolCalls...), m.ToolCalls...)
				out[n-1] = prev
				continue
			}
		}
		out = append(out, m)
	}
	return out
}

func (s *Service) continueConversation(ctx context.Context, req chatRequest, tracked []message, canonical []string, nonce string, entry *conversation) (answer, bool, error) {
	entry.mu.Lock()
	defer entry.mu.Unlock()
	transcript, sentTools := s.transcriptSnapshot(entry)
	if len(canonical) <= len(transcript) || !prefixEqual(canonical, transcript) {
		return answer{}, false, nil
	}
	delta := tracked[len(transcript):]
	tools := toolsFingerprint(req)
	deltaPrompt, err := buildDeltaPrompt(req, delta, nonce, tools != "" && tools == sentTools)
	if err != nil {
		return answer{}, false, nil
	}
	if len(deltaPrompt) > s.maxPrompt {
		return answer{}, false, &httpError{
			status:  http.StatusRequestEntityTooLarge,
			message: "conversation delta exceeds max_prompt_bytes; nothing was truncated or sent",
		}
	}
	text, err := s.browser.generate(ctx, generateRequest{
		Model: req.Model, Prompt: deltaPrompt, Conversation: entry.key, Complete: envelopeComplete(req),
	})
	if errors.Is(err, errConversationLost) {
		s.removeConversation(entry)
		return answer{}, false, nil
	}
	if err != nil {
		s.browser.drop(ctx, entry.key)
		s.removeConversation(entry)
		return answer{}, false, err
	}
	ans, err := s.finishTurn(ctx, req, nonce, entry.key, text)
	if err != nil {
		s.browser.drop(ctx, entry.key)
		s.removeConversation(entry)
		return answer{}, false, err
	}
	s.remember(entry, canonical, tools, ans)
	return ans, true, nil
}

func (s *Service) answer(ctx context.Context, req chatRequest, nonce string) (answer, error) {
	tracked := trackedMessages(req.Messages)
	canonical, err := canonicalMessages(tracked)
	if err != nil {
		return answer{}, &httpError{status: http.StatusBadRequest, message: err.Error()}
	}
	if entry := s.matchConversation(canonical); entry != nil {
		ans, ok, err := s.continueConversation(ctx, req, tracked, canonical, nonce, entry)
		if err != nil {
			return answer{}, err
		}
		if ok {
			return ans, nil
		}
	}
	fullPrompt, err := buildPrompt(req, nonce)
	if err != nil {
		return answer{}, &httpError{status: http.StatusBadRequest, message: err.Error()}
	}
	if len(fullPrompt) > s.maxPrompt {
		return answer{}, &httpError{
			status:  http.StatusRequestEntityTooLarge,
			message: "conversation exceeds max_prompt_bytes; nothing was truncated or sent",
		}
	}
	convKey := randomID()
	text, err := s.browser.generate(ctx, generateRequest{
		Model: req.Model, Prompt: fullPrompt, Conversation: convKey, Fresh: true, Complete: envelopeComplete(req),
	})
	if err != nil {
		s.browser.drop(ctx, convKey)
		return answer{}, err
	}
	ans, err := s.finishTurn(ctx, req, nonce, convKey, text)
	if err != nil {
		s.browser.drop(ctx, convKey)
		return answer{}, err
	}
	entry := &conversation{key: convKey}
	s.remember(entry, canonical, toolsFingerprint(req), ans)
	return ans, nil
}
