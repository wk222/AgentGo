package geminiweb

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agentgo/internal/browsercontrol"
)

const (
	defaultModel = "gemini-web-default"
	// maxConversationTabs bounds the open Gemini chats. A new conversation only
	// evicts the least recently used idle one, so side requests (titles,
	// summaries) do not close the tab of the chat the user is working in.
	maxConversationTabs = 6
)

//go:embed page.js
var pageScript string

type Model struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type generateRequest struct {
	Model        string
	Prompt       string
	Conversation string
	// Fresh starts a new webpage conversation; otherwise the request continues
	// the existing tab bound to Conversation and fails with errConversationLost
	// when that tab is gone so the caller can fall back to a full replay.
	Fresh bool
	// Complete, when set, tells whether a reply the page calls finished really
	// is: the page also looks idle while Gemini pauses mid-reply.
	Complete func(text string) bool
}

// Longest a reply that Complete rejects is waited for without growing, depending
// on whether the page still marks it as being written.
const (
	idleIncompleteGrace = 5 * time.Second
	busyIncompleteGrace = 45 * time.Second
)

var errConversationLost = errors.New("Gemini 网页会话标签已失效")

var errLoginWindowOpen = errors.New("Gemini 登录窗口已经打开（专用资料目录正被占用）：请直接在已打开的 Edge/Chrome 窗口里登录，完成后关闭它再点「刷新状态」；找不到窗口时，请在任务管理器里结束使用 browser-profile 目录的浏览器进程")

type webBrowser interface {
	open(context.Context) error
	launchLogin(context.Context) error
	ready(context.Context) error
	models(context.Context) ([]Model, error)
	generate(context.Context, generateRequest) (string, error)
	diagnose(context.Context) (pageResult, error)
	drop(context.Context, string)
	clear(context.Context) error
	close()
}

// selectorText accepts either a CSS selector string or a JSON array of
// fallback selectors in selectors.json, joining them into one CSS selector list.
type selectorText string

func (s *selectorText) UnmarshalJSON(data []byte) error {
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		*s = selectorText(single)
		return nil
	}
	var list []string
	if err := json.Unmarshal(data, &list); err == nil {
		*s = selectorText(strings.Join(list, ","))
		return nil
	}
	return errors.New("selector must be a string or an array of strings")
}

type selectors struct {
	Editor        selectorText `json:"editor"`
	Menu          selectorText `json:"menu"`
	Option        selectorText `json:"option"`
	Send          selectorText `json:"send"`
	Response      selectorText `json:"response"`
	Complete      selectorText `json:"complete"`
	Stop          selectorText `json:"stop"`
	Error         selectorText `json:"error"`
	Login         selectorText `json:"login"`
	LoginFallback selectorText `json:"loginFallback"`
}

var defaultSelectors = selectors{
	Editor:        `rich-textarea [contenteditable="true"], rich-textarea .ql-editor[contenteditable="true"], div.ql-editor[contenteditable="true"], div[contenteditable="true"][role="textbox"], textarea[aria-label], [aria-label="Enter a prompt here"], [aria-label="输入提示"]`,
	Menu:          `[data-test-id="bard-mode-menu-button"], [data-test-id="model-selector"], button[aria-label*="Choose a model" i], button[aria-label*="Select a model" i], button[aria-label*="选择模型"], button[aria-label*="模式选择器"], button[aria-label*="模型"], button[aria-label*="model" i]`,
	Option:        `[data-test-id^="bard-mode-option"], [role="menuitemradio"], [role="menuitemcheckbox"], [role="menuitem"], [role="option"]`,
	Send:          `button.send-button, [data-test-id="send-button"], button[aria-label="Send message"], button[aria-label="发送消息"], button[aria-label*="Send" i], button[aria-label*="发送"]`,
	Response:      `section[data-test-id="model-response"], model-response message-content .markdown, model-response .markdown-main-panel, model-response .model-response-text, model-response .response-content, model-response message-content, model-response`,
	Complete:      `button[data-test-id="copy-button"], button[data-testid="response-copy-button"], button[aria-label*="Copy response" i], button[aria-label*="复制回答"], button[aria-label*="Copy" i], button[aria-label*="复制"]`,
	Stop:          `button.stop-button, [data-test-id="stop-button"], button[aria-label="Stop response"], button[aria-label="停止回答"], button[aria-label*="Stop response" i], button[aria-label*="停止"]`,
	Error:         `model-response .error-message, .response-error, [data-test-id="error-message"], .error-message, .quota-limit-message`,
	Login:         `a[href*="accounts.google.com/ServiceLogin"],a[href*="accounts.google.com/AccountChooser"]`,
	LoginFallback: `a[href*="accounts.google.com/v3/signin"], button[data-test-id="sign-in-button"], a[data-test-id="sign-in-button"]`,
}

type pageResult struct {
	Ready       bool           `json:"ready"`
	OK          bool           `json:"ok"`
	Models      []Model        `json:"models"`
	Text        string         `json:"text"`
	Done        bool           `json:"done"`
	Busy        bool           `json:"busy"`
	Error       string         `json:"error"`
	Title       string         `json:"title"`
	Origin      string         `json:"origin"`
	EditorFound bool           `json:"editorFound"`
	SignIn      bool           `json:"signIn"`
	MenuFound   bool           `json:"menuFound"`
	SendFound   bool           `json:"sendFound"`
	Options     int            `json:"options"`
	Responses   int            `json:"responses"`
	StopVisible bool           `json:"stopVisible"`
	ErrorText   string         `json:"errorText"`
	Counts      map[string]int `json:"counts"`
	Copy        bool           `json:"copy"`
	StableFor   int64          `json:"stableFor"`
}

type convTab struct {
	target, page string
	model        string
	lastUsed     time.Time
}

type browser struct {
	dir, path string

	// release frees the dedicated profile from any browser still holding it;
	// nil means browsercontrol.ReleaseProfile.
	release func(ctx context.Context, profile string) error

	// opMu serializes operations that share the dedicated control page.
	opMu sync.Mutex

	// mu guards the browser session and conversation tab bookkeeping. It is
	// never held across a long generation poll.
	mu        sync.Mutex
	session   *browsercontrol.Session
	target    string
	page      string
	selectors selectors
	convs     map[string]*convTab
	busy      map[string]int
}

func (b *browser) loadSelectors() (selectors, error) {
	s := defaultSelectors
	raw, err := os.ReadFile(filepath.Join(b.dir, "selectors.json"))
	if err == nil {
		if err := json.Unmarshal(raw, &s); err != nil {
			return s, fmt.Errorf("selectors.json: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return s, err
	}
	return s, nil
}

// ensure opens the dedicated browser/profile only when a caller explicitly
// needs it (login, generation, or logout cleanup).
func (b *browser) ensure(ctx context.Context) error {
	sels, err := b.loadSelectors()
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.selectors = sels
	if b.session != nil && b.session.Alive() {
		if b.page != "" {
			var alive bool
			if err := b.session.Evaluate(ctx, b.page, "true", &alive); err == nil && alive {
				_ = b.session.Call(ctx, "", "Target.activateTarget", map[string]any{"targetId": b.target}, nil)
				return nil
			}
		} else {
			return nil
		}
	}
	b.closeLocked()
	b.convs = make(map[string]*convTab)
	session, err := browsercontrol.OpenSession(ctx, browsercontrol.Config{
		ProfileDir: filepath.Join(b.dir, "browser-profile"), BrowserPath: b.path,
		Headless:  true,
		ExtraArgs: []string{"--remote-debugging-address=127.0.0.1"},
	})
	if err != nil {
		return err
	}
	b.session = session
	b.target, b.page, err = session.NewPage(ctx, "https://gemini.google.com/app")
	if err != nil {
		session.Close()
		b.session = nil
		b.target, b.page = "", ""
		return err
	}
	return nil
}

func (b *browser) open(ctx context.Context) error {
	b.opMu.Lock()
	defer b.opMu.Unlock()
	return b.ensure(ctx)
}

// launchLogin opens the dedicated profile in a normal browser window without
// remote debugging. Google rejects its account sign-in flow when automation /
// CDP flags are present, so controlled mode is only attached afterwards.
func (b *browser) launchLogin(ctx context.Context) error {
	b.opMu.Lock()
	defer b.opMu.Unlock()
	b.mu.Lock()
	b.closeLocked()
	b.mu.Unlock()
	profile := filepath.Join(b.dir, "browser-profile")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return err
	}
	// A browser left over from an earlier run would take the new window's launch
	// over silently and show nothing.
	if err := b.releaseProfile(ctx, profile); err != nil {
		if errors.Is(err, browsercontrol.ErrProfileHeld) {
			return errLoginWindowOpen
		}
		return fmt.Errorf("无法释放 Gemini 专用浏览器资料目录: %w", err)
	}
	path, ok := browsercontrol.FindBrowser(b.path)
	if !ok {
		return errors.New("未找到 Chrome 或 Edge 可执行文件")
	}
	cmd := exec.Command(path,
		"--user-data-dir="+profile,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-mode",
		"https://gemini.google.com/app",
	)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("无法打开 Google 登录窗口: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (b *browser) control() (*browsercontrol.Session, selectors, string, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.session, b.selectors, b.page, b.target
}

func (b *browser) closeLocked() {
	if b.session != nil {
		b.session.Close()
		b.session = nil
	}
	b.target, b.page = "", ""
	b.convs = map[string]*convTab{}
}

// close ends the control session and the dedicated headless browser behind it,
// including one left running by an earlier process. A sign-in window the person
// still has open is not ours to close and is left alone.
func (b *browser) close() {
	b.opMu.Lock()
	defer b.opMu.Unlock()
	b.mu.Lock()
	b.closeLocked()
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	_ = b.releaseProfile(ctx, filepath.Join(b.dir, "browser-profile"))
}

func (b *browser) releaseProfile(ctx context.Context, profile string) error {
	if b.release != nil {
		return b.release(ctx, profile)
	}
	return browsercontrol.ReleaseProfile(ctx, profile)
}

func evalOn(ctx context.Context, session *browsercontrol.Session, page string, sels selectors, action string, arg any, out *pageResult) error {
	if session == nil || !session.Alive() || page == "" {
		return errors.New("请先打开 Gemini 登录窗口")
	}
	a, _ := json.Marshal(action)
	p, _ := json.Marshal(arg)
	s, _ := json.Marshal(sels)
	if err := session.Evaluate(ctx, page, fmt.Sprintf("%s(%s,%s,%s)", pageScript, a, p, s), out); err != nil {
		return errors.New("无法读取 Gemini 网页，请重新打开登录窗口")
	}
	if out.Error != "" {
		return errors.New(out.Error)
	}
	return nil
}

func waitSendReady(ctx context.Context, session *browsercontrol.Session, page string, sels selectors) error {
	for {
		var r pageResult
		if err := evalOn(ctx, session, page, sels, "sendReady", nil, &r); err != nil {
			return err
		}
		if r.OK {
			return nil
		}
		if err := pause(ctx, 120*time.Millisecond); err != nil {
			return errors.New("Gemini 发送按钮不可用；请检查登录、额度或网页提示。")
		}
	}
}

func (b *browser) readyOn(ctx context.Context, session *browsercontrol.Session, page string, sels selectors) error {
	var r pageResult
	if err := evalOn(ctx, session, page, sels, "status", nil, &r); err != nil {
		return err
	}
	var cookies struct {
		Cookies []struct{ Name, Value string }
	}
	if err := session.Call(ctx, page, "Network.getCookies", map[string]any{
		"urls": []string{"https://gemini.google.com/"},
	}, &cookies); err != nil {
		return err
	}
	authenticated := false
	for _, c := range cookies.Cookies {
		if c.Name == "__Secure-1PSID" && c.Value != "" {
			authenticated = true
		}
	}
	if !r.Ready || !authenticated {
		return errors.New("请在独立窗口登录 Google，并确认 Gemini 网页可以正常对话")
	}
	return nil
}

// ready reports whether the dedicated browser is already logged in. It never
// launches a browser on its own so status checks stay side-effect free.
func (b *browser) ready(ctx context.Context) error {
	b.opMu.Lock()
	defer b.opMu.Unlock()
	return b.readyLocked(ctx)
}

func (b *browser) readyLocked(ctx context.Context) error {
	session, sels, page, _ := b.control()
	if session == nil || !session.Alive() || page == "" {
		return errors.New("请先打开 Gemini 登录窗口")
	}
	return b.readyOn(ctx, session, page, sels)
}

func pause(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (b *browser) models(ctx context.Context) ([]Model, error) {
	b.opMu.Lock()
	defer b.opMu.Unlock()
	if err := b.readyLocked(ctx); err != nil {
		return nil, err
	}
	session, sels, page, _ := b.control()
	return b.modelsOn(ctx, session, page, sels)
}

func openMenuOn(ctx context.Context, session *browsercontrol.Session, page string, sels selectors) error {
	var err error
	// The model selector renders later than the composer on a fresh tab.
	for i := 0; i < 60; i++ {
		err = evalOn(ctx, session, page, sels, "menu", nil, &pageResult{})
		if err == nil {
			return nil
		}
		if !strings.Contains(err.Error(), "未找到 Gemini 模型菜单") {
			return err
		}
		if pauseErr := pause(ctx, 150*time.Millisecond); pauseErr != nil {
			return err
		}
	}
	return err
}

func (b *browser) modelsOn(ctx context.Context, session *browsercontrol.Session, page string, sels selectors) ([]Model, error) {
	var r pageResult
	if err := openMenuOn(ctx, session, page, sels); err != nil {
		return nil, err
	}
	defer func() {
		dismissCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = evalOn(dismissCtx, session, page, sels, "dismiss", nil, &pageResult{})
	}()
	// Menu items can render progressively; wait until the list is stable so
	// slower options are not silently missing from the returned model list.
	if err := pause(ctx, 900*time.Millisecond); err != nil {
		return nil, err
	}
	lastSig := ""
	for i := 0; i < 12; i++ {
		r = pageResult{}
		if err := evalOn(ctx, session, page, sels, "models", nil, &r); err != nil {
			return nil, err
		}
		sig := modelsSignature(r.Models)
		if len(r.Models) > 0 && sig == lastSig {
			return r.Models, nil
		}
		lastSig = sig
		if err := pause(ctx, 200*time.Millisecond); err != nil {
			return nil, err
		}
	}
	if len(r.Models) > 0 {
		return r.Models, nil
	}
	return nil, errors.New("网页模型菜单未返回选项；请检查网页或配置 selectors.json")
}

func modelsSignature(models []Model) string {
	parts := make([]string, 0, len(models))
	for _, m := range models {
		parts = append(parts, m.ID+"|"+m.Label)
	}
	return strings.Join(parts, "\n")
}

func (b *browser) selectModelOn(ctx context.Context, session *browsercontrol.Session, page string, sels selectors, model string) error {
	if err := openMenuOn(ctx, session, page, sels); err != nil {
		return err
	}
	var err error
	for i := 0; i < 20; i++ {
		if i > 0 {
			if pauseErr := pause(ctx, 150*time.Millisecond); pauseErr != nil {
				return err
			}
		}
		err = evalOn(ctx, session, page, sels, "select", map[string]string{"model": model}, &pageResult{})
		if err == nil {
			return nil
		}
		if !strings.Contains(err.Error(), "该模型不在当前账号的网页菜单中") {
			break
		}
	}
	dismissCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = evalOn(dismissCtx, session, page, sels, "dismiss", nil, &pageResult{})
	return err
}

func (b *browser) waitReady(ctx context.Context, session *browsercontrol.Session, page string, sels selectors) error {
	for {
		if err := b.readyOn(ctx, session, page, sels); err == nil {
			return nil
		}
		if err := pause(ctx, 250*time.Millisecond); err != nil {
			return errors.New("Gemini 网页加载或登录超时")
		}
	}
}

func (b *browser) tab(key string) (convTab, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.convs == nil {
		return convTab{}, false
	}
	tab, ok := b.convs[key]
	if !ok {
		return convTab{}, false
	}
	tab.lastUsed = time.Now()
	return *tab, true
}

func (b *browser) touchTab(key string) {
	if key == "" {
		return
	}
	b.mu.Lock()
	if tab, ok := b.convs[key]; ok {
		tab.lastUsed = time.Now()
	}
	b.mu.Unlock()
}

func (b *browser) setTabModel(key, model string) {
	if key == "" {
		return
	}
	b.mu.Lock()
	if tab, ok := b.convs[key]; ok {
		tab.model = model
	}
	b.mu.Unlock()
}

func (b *browser) bindTab(key string, tab convTab) []*convTab {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.convs == nil {
		b.convs = make(map[string]*convTab)
	}
	var replaced []*convTab
	if old, ok := b.convs[key]; ok {
		replaced = append(replaced, old)
	}
	copyTab := tab
	b.convs[key] = &copyTab
	for len(b.convs) > maxConversationTabs {
		var oldestKey string
		var oldest *convTab
		for k, v := range b.convs {
			if k == key || b.busy[k] > 0 {
				continue
			}
			if oldest == nil || v.lastUsed.Before(oldest.lastUsed) {
				oldestKey, oldest = k, v
			}
		}
		if oldest == nil {
			break
		}
		delete(b.convs, oldestKey)
		replaced = append(replaced, oldest)
	}
	return replaced
}

func closeTarget(session *browsercontrol.Session, target string) {
	if session == nil || target == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	session.ClosePage(ctx, target)
}

func (b *browser) drop(_ context.Context, key string) {
	if key == "" {
		return
	}
	b.mu.Lock()
	var tab *convTab
	if b.convs != nil {
		tab = b.convs[key]
		delete(b.convs, key)
	}
	session := b.session
	b.mu.Unlock()
	if tab != nil {
		closeTarget(session, tab.target)
	}
}

func (b *browser) markBusy(key string) {
	if key == "" {
		return
	}
	b.mu.Lock()
	if b.busy == nil {
		b.busy = make(map[string]int)
	}
	b.busy[key]++
	b.mu.Unlock()
}

func (b *browser) unmarkBusy(key string) {
	if key == "" {
		return
	}
	b.mu.Lock()
	if b.busy[key] <= 1 {
		delete(b.busy, key)
	} else {
		b.busy[key]--
	}
	b.mu.Unlock()
}

func (b *browser) generate(ctx context.Context, req generateRequest) (string, error) {
	if req.Conversation != "" {
		b.markBusy(req.Conversation)
		defer b.unmarkBusy(req.Conversation)
	}
	if err := b.ensure(ctx); err != nil {
		return "", err
	}
	session, sels, _, _ := b.control()
	if session == nil || !session.Alive() {
		return "", errors.New("请先打开 Gemini 登录窗口")
	}
	var target, page, tabModel string
	reused := false
	ephemeral := req.Conversation == ""
	if req.Conversation != "" && !req.Fresh {
		tab, ok := b.tab(req.Conversation)
		if !ok {
			return "", errConversationLost
		}
		var alive bool
		if err := session.Evaluate(ctx, tab.page, "true", &alive); err != nil || !alive {
			b.drop(ctx, req.Conversation)
			return "", errConversationLost
		}
		target, page, tabModel, reused = tab.target, tab.page, tab.model, true
	} else {
		createdTarget, createdPage, err := session.NewPage(ctx, "https://gemini.google.com/app")
		if err != nil {
			return "", err
		}
		target, page = createdTarget, createdPage
		if req.Conversation != "" {
			evicted := b.bindTab(req.Conversation, convTab{
				target: target, page: page, model: defaultModel, lastUsed: time.Now(),
			})
			for _, old := range evicted {
				if old.target != target {
					closeTarget(session, old.target)
				}
			}
		}
		loadCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		err = b.waitReady(loadCtx, session, page, sels)
		cancel()
		if err != nil {
			b.discard(ctx, req.Conversation, session, target)
			return "", err
		}
	}
	cleanup := func() {
		if reused {
			// A failed/canceled reused conversation may contain a partial turn.
			b.drop(ctx, req.Conversation)
		} else {
			b.discard(ctx, req.Conversation, session, target)
		}
	}
	if req.Model != defaultModel && (!reused || tabModel != req.Model) {
		if err := b.selectModelOn(ctx, session, page, sels, req.Model); err != nil {
			cleanup()
			return "", err
		}
		if req.Conversation != "" {
			b.setTabModel(req.Conversation, req.Model)
		}
	}
	// A background tab is not painted: Gemini stops revealing its reply there and
	// never finishes it, so the tab in use has to be the visible one.
	_ = session.Call(ctx, "", "Target.activateTarget", map[string]any{"targetId": target}, nil)
	var sendErr error
	sent := false
	for attempt := 0; attempt < 2; attempt++ {
		if err := evalOn(ctx, session, page, sels, "focus", nil, &pageResult{}); err != nil {
			sendErr = err
			break
		}
		if err := session.Call(ctx, page, "Input.insertText", map[string]any{"text": req.Prompt}, nil); err != nil {
			sendErr = err
			break
		}
		// Gemini renders the send button asynchronously after the editor receives
		// text, so wait briefly for it instead of failing on the first poll.
		readyCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := waitSendReady(readyCtx, session, page, sels)
		cancel()
		if err != nil {
			sendErr = err
			break
		}
		err = evalOn(ctx, session, page, sels, "send", map[string]string{"prompt": req.Prompt}, &pageResult{})
		if err == nil {
			sent = true
			break
		}
		sendErr = err
		// Whitespace normalization in a contenteditable editor is handled in
		// page.js; only a genuinely unverified insertion is retried.
		if !strings.Contains(err.Error(), "校验失败") || attempt == 1 {
			break
		}
		if err := pause(ctx, 150*time.Millisecond); err != nil {
			sendErr = err
			break
		}
	}
	if !sent {
		cleanup()
		if sendErr == nil {
			sendErr = errors.New("Gemini 输入框内容未能通过校验")
		}
		return "", sendErr
	}
	completed := false
	defer func() {
		if !completed && ctx.Err() != nil {
			stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = evalOn(stopCtx, session, page, sels, "stop", nil, &pageResult{})
			cleanup()
		}
	}()
	var previous string
	var stableAt time.Time
	for {
		var r pageResult
		if err := evalOn(ctx, session, page, sels, "result", nil, &r); err != nil {
			cleanup()
			return "", err
		}
		if r.Text != previous {
			previous, stableAt = r.Text, time.Now()
		}
		if r.Done && r.Text != "" && time.Since(stableAt) >= 500*time.Millisecond && replyFinished(req, r, time.Since(stableAt)) {
			if ephemeral {
				closeTarget(session, target)
			} else {
				b.touchTab(req.Conversation)
			}
			completed = true
			return r.Text, nil
		}
		if err := pause(ctx, 250*time.Millisecond); err != nil {
			cleanup()
			return "", fmt.Errorf("等待 Gemini 完整回答失败（未返回部分文本）: %w", err)
		}
	}
}

// replyFinished accepts the page's "done" unless the caller can tell the reply
// is cut off and Gemini may still be about to continue it.
func replyFinished(req generateRequest, r pageResult, unchangedFor time.Duration) bool {
	if req.Complete == nil || req.Complete(r.Text) {
		return true
	}
	grace := idleIncompleteGrace
	if r.Busy {
		grace = busyIncompleteGrace
	}
	return unchangedFor >= grace
}

// discard closes an ephemeral or freshly-created conversation tab and forgets
// its mapping so the next turn falls back to a fresh full replay.
func (b *browser) discard(ctx context.Context, conversation string, session *browsercontrol.Session, target string) {
	if conversation != "" {
		b.drop(ctx, conversation)
		return
	}
	closeTarget(session, target)
}

func (b *browser) diagnose(ctx context.Context) (pageResult, error) {
	b.opMu.Lock()
	defer b.opMu.Unlock()
	// Do not launch the browser just to diagnose; require login/browser first.
	if err := b.readyLocked(ctx); err != nil {
		session, sels, page, _ := b.control()
		if session == nil || !session.Alive() || page == "" {
			return pageResult{}, err
		}
		var r pageResult
		if evalErr := evalOn(ctx, session, page, sels, "diagnose", nil, &r); evalErr == nil {
			return r, nil
		}
		return pageResult{}, err
	}
	session, sels, page, _ := b.control()
	var r pageResult
	if err := evalOn(ctx, session, page, sels, "diagnose", nil, &r); err != nil {
		return pageResult{}, err
	}
	return r, nil
}

func (b *browser) clear(ctx context.Context) error {
	b.opMu.Lock()
	defer b.opMu.Unlock()
	if err := b.ensure(ctx); err != nil {
		return err
	}
	session, _, _, _ := b.control()
	b.mu.Lock()
	targets := make([]string, 0, len(b.convs))
	for _, tab := range b.convs {
		targets = append(targets, tab.target)
	}
	b.convs = make(map[string]*convTab)
	b.mu.Unlock()
	for _, target := range targets {
		session.ClosePage(ctx, target)
	}
	if err := session.Call(ctx, "", "Storage.clearCookies", nil, nil); err != nil {
		return errors.New("无法清除独立浏览器登录态，尚未退出")
	}
	for _, origin := range []string{"https://gemini.google.com", "https://accounts.google.com"} {
		if err := session.Call(ctx, "", "Storage.clearDataForOrigin", map[string]any{
			"origin": origin, "storageTypes": "all",
		}, nil); err != nil {
			return errors.New("登录 Cookie 已清除，但清理网页存储失败；请在独立窗口核对")
		}
	}
	return nil
}
