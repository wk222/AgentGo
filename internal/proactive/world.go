package proactive

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ForegroundSample is one OS foreground observation fed into WorldEngine.
type ForegroundSample struct {
	AppName      string
	WindowTitle  string
	IdleSecs     int
	IsFullscreen bool
	BrowserURL   string
}

// StateEvent records one salient change in the environment context timeline.
type StateEvent struct {
	At     int64  `json:"at"`
	Kind   string `json:"kind"` // app_switch | screen_digest | workspace_change | agent_event | error_detected | idle_return
	App    string `json:"app,omitempty"`
	Title  string `json:"title,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// WorldState is the continuous Context Engine snapshot of what is happening around the user.
type WorldState struct {
	UpdatedAt           int64        `json:"updated_at"`
	ActiveApp           string       `json:"active_app,omitempty"`
	ActiveWindow        string       `json:"active_window,omitempty"`
	ActiveSince         int64        `json:"active_since,omitempty"`
	LastDwellNotedAt    int64        `json:"last_dwell_noted_at,omitempty"`
	IsFullscreen        bool         `json:"is_fullscreen,omitempty"`
	OSIdleSecs          int          `json:"os_idle_secs,omitempty"`
	PreviousApp         string       `json:"previous_app,omitempty"`
	PreviousWindow      string       `json:"previous_window,omitempty"`
	BrowserTitle        string       `json:"browser_title,omitempty"`
	BrowserURL          string       `json:"browser_url,omitempty"`
	ScreenDigest        string       `json:"screen_digest,omitempty"`
	ScreenHash          string       `json:"screen_hash,omitempty"`
	ScreenCapturedAt    int64        `json:"screen_captured_at,omitempty"`
	WorkspaceBranch     string       `json:"workspace_branch,omitempty"`
	WorkspaceDirtyCount int          `json:"workspace_dirty_count,omitempty"`
	WorkspaceDirtyFiles []string     `json:"workspace_dirty_files,omitempty"`
	RecentErrors        []string     `json:"recent_errors,omitempty"`
	AppSwitches5m       int          `json:"app_switches_5m,omitempty"`
	Timeline            []StateEvent `json:"timeline,omitempty"`
}

// StateDiff summarizes what materially changed after applying a sample or event.
type StateDiff struct {
	Significant      bool     `json:"significant"`
	AppChanged       bool     `json:"app_changed"`
	JustSwitchedApp  bool     `json:"just_switched_app"`
	DwellSecs        int      `json:"dwell_secs"`
	DwellMilestone   bool     `json:"dwell_milestone"`
	RapidSwitching   bool     `json:"rapid_switching"`
	ErrorAppeared    string   `json:"error_appeared,omitempty"`
	WorkspaceBurst   bool     `json:"workspace_burst"`
	ReturnedFromIdle bool     `json:"returned_from_idle"`
	Reasons          []string `json:"reasons,omitempty"`
}

// WorldEngine maintains persisted WorldState and computes StateDiffs across streams.
type WorldEngine struct {
	mu      sync.Mutex
	path    string
	state   WorldState
	lastErr string
}

// NewWorldEngine opens or initializes dataDir/proactive/world_state.json.
func NewWorldEngine(dataDir string) *WorldEngine {
	w := &WorldEngine{}
	if strings.TrimSpace(dataDir) != "" {
		w.path = filepath.Join(dataDir, "proactive", "world_state.json")
		if data, err := os.ReadFile(w.path); err == nil {
			_ = json.Unmarshal(data, &w.state)
		}
	}
	return w
}

// State returns a snapshot of the current WorldState.
func (w *WorldEngine) State() WorldState {
	w.mu.Lock()
	defer w.mu.Unlock()
	cp := w.state
	cp.RecentErrors = append([]string(nil), w.state.RecentErrors...)
	cp.WorkspaceDirtyFiles = append([]string(nil), w.state.WorkspaceDirtyFiles...)
	cp.Timeline = append([]StateEvent(nil), w.state.Timeline...)
	return cp
}

func (w *WorldEngine) persistLocked() {
	if w.path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(w.path), 0o755); err != nil {
		return
	}
	b, err := json.MarshalIndent(w.state, "", "  ")
	if err != nil {
		return
	}
	tmp := w.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return
	}
	if err := os.Rename(tmp, w.path); err != nil {
		_ = os.Remove(tmp)
	}
}

func (w *WorldEngine) appendEventLocked(ev StateEvent) {
	w.state.Timeline = append(w.state.Timeline, ev)
	if len(w.state.Timeline) > 40 {
		w.state.Timeline = append([]StateEvent(nil), w.state.Timeline[len(w.state.Timeline)-40:]...)
	}
}

func (w *WorldEngine) countRecentSwitchesLocked(now int64) int {
	cutoff := now - 300
	n := 0
	for _, ev := range w.state.Timeline {
		if ev.Kind == "app_switch" && ev.At >= cutoff {
			n++
		}
	}
	return n
}

// ApplyForeground updates active window/app/idle state and emits any StateDiff.
func (w *WorldEngine) ApplyForeground(s ForegroundSample, now time.Time) StateDiff {
	w.mu.Lock()
	defer w.mu.Unlock()

	ts := now.Unix()
	prevIdle := w.state.OSIdleSecs
	prevApp := w.state.ActiveApp
	prevWin := w.state.ActiveWindow

	var diff StateDiff
	app := strings.TrimSpace(s.AppName)
	win := strings.TrimSpace(s.WindowTitle)

	if prevIdle >= 300 && s.IdleSecs < 15 {
		diff.ReturnedFromIdle = true
		diff.Significant = true
		diff.Reasons = append(diff.Reasons, fmt.Sprintf("离开 %d 分钟后重新回到电脑", prevIdle/60))
		w.appendEventLocked(StateEvent{At: ts, Kind: "idle_return", App: app, Title: truncate(win, 100)})
	}

	windowOrAppChanged := (app != "" && !strings.EqualFold(app, prevApp)) ||
		(win != "" && win != prevWin)

	if windowOrAppChanged {
		diff.AppChanged = true
		diff.JustSwitchedApp = true
		if prevApp != "" || prevWin != "" {
			w.state.PreviousApp = prevApp
			w.state.PreviousWindow = prevWin
			diff.Reasons = append(diff.Reasons, fmt.Sprintf("窗口切换：%s → %s", nonEmpty(prevApp, prevWin), nonEmpty(app, truncate(win, 40))))
		}
		w.state.ActiveApp = app
		w.state.ActiveWindow = truncate(win, 200)
		w.state.ActiveSince = ts
		w.state.LastDwellNotedAt = 0
		w.appendEventLocked(StateEvent{At: ts, Kind: "app_switch", App: app, Title: truncate(win, 120)})
	} else {
		if w.state.ActiveSince == 0 {
			w.state.ActiveSince = ts
		}
		dwell := int(ts - w.state.ActiveSince)
		diff.DwellSecs = dwell
		if dwell >= 180 && (w.state.LastDwellNotedAt == 0 || ts-w.state.LastDwellNotedAt >= 300) {
			diff.DwellMilestone = true
			diff.Significant = true
			w.state.LastDwellNotedAt = ts
			diff.Reasons = append(diff.Reasons, fmt.Sprintf("在同一窗口持续停留 %d 秒", dwell))
		}
	}

	w.state.IsFullscreen = s.IsFullscreen
	w.state.OSIdleSecs = s.IdleSecs
	if isBrowserApp(app) {
		w.state.BrowserTitle = truncate(win, 200)
		if strings.TrimSpace(s.BrowserURL) != "" {
			w.state.BrowserURL = truncate(strings.TrimSpace(s.BrowserURL), 240)
		}
	}

	switches := w.countRecentSwitchesLocked(ts)
	w.state.AppSwitches5m = switches
	if diff.AppChanged && switches >= 6 {
		diff.RapidSwitching = true
		diff.Significant = true
		diff.Reasons = append(diff.Reasons, fmt.Sprintf("5 分钟内频繁切换窗口 %d 次", switches))
	}

	// Capture screen digest / evaluate context on clear transitions if none happened recently.
	if diff.AppChanged && switches >= 2 {
		diff.Significant = true
	}

	w.state.UpdatedAt = ts
	w.persistLocked()
	return diff
}

// ApplyScreenDigest ingests UIA/OCR text digest and surfaces newly detected error lines.
func (w *WorldEngine) ApplyScreenDigest(digest, hash string, now time.Time) StateDiff {
	w.mu.Lock()
	defer w.mu.Unlock()

	ts := now.Unix()
	digest = strings.TrimSpace(digest)
	if hash == "" && digest != "" {
		sum := sha256.Sum256([]byte(digest))
		hash = hex.EncodeToString(sum[:])[:12]
	}

	var diff StateDiff
	if digest == "" || hash == w.state.ScreenHash {
		return diff
	}

	w.state.ScreenDigest = truncate(digest, 1600)
	w.state.ScreenHash = hash
	w.state.ScreenCapturedAt = ts
	w.appendEventLocked(StateEvent{At: ts, Kind: "screen_digest", App: w.state.ActiveApp, Title: truncate(w.state.ActiveWindow, 80)})

	if errLine := extractErrorCue(digest); errLine != "" && errLine != w.lastErr {
		w.lastErr = errLine
		diff.ErrorAppeared = errLine
		diff.Significant = true
		diff.Reasons = append(diff.Reasons, "屏幕内容中检测到异常信号: "+truncate(errLine, 80))
		w.pushErrorLocked(errLine)
		w.appendEventLocked(StateEvent{At: ts, Kind: "error_detected", App: w.state.ActiveApp, Detail: truncate(errLine, 160)})
	}

	w.state.UpdatedAt = ts
	w.persistLocked()
	return diff
}

// ApplyWorkspace updates git branch and dirty file list, flagging bursts of uncommitted work.
func (w *WorldEngine) ApplyWorkspace(branch string, dirtyFiles []string, now time.Time) StateDiff {
	w.mu.Lock()
	defer w.mu.Unlock()

	ts := now.Unix()
	prevCount := w.state.WorkspaceDirtyCount
	prevBranch := w.state.WorkspaceBranch
	nextCount := len(dirtyFiles)

	capped := dirtyFiles
	if len(capped) > 20 {
		capped = capped[:20]
	}
	w.state.WorkspaceBranch = strings.TrimSpace(branch)
	w.state.WorkspaceDirtyCount = nextCount
	w.state.WorkspaceDirtyFiles = append([]string(nil), capped...)

	var diff StateDiff
	if nextCount != prevCount || w.state.WorkspaceBranch != prevBranch {
		w.appendEventLocked(StateEvent{
			At:     ts,
			Kind:   "workspace_change",
			Title:  w.state.WorkspaceBranch,
			Detail: fmt.Sprintf("%d 个未提交文件", nextCount),
		})
	}
	if nextCount >= 6 && nextCount > prevCount {
		diff.WorkspaceBurst = true
		diff.Significant = true
		diff.Reasons = append(diff.Reasons, fmt.Sprintf("工作区积累了 %d 个未提交修改", nextCount))
	}
	w.state.UpdatedAt = ts
	w.persistLocked()
	return diff
}

// ApplyAgentEvent incorporates runtime agent failures, steers, or task outcomes into WorldState.
func (w *WorldEngine) ApplyAgentEvent(kind, subject, text string, now time.Time) StateDiff {
	w.mu.Lock()
	defer w.mu.Unlock()

	ts := now.Unix()
	var diff StateDiff
	detail := truncate(oneLine(nonEmpty(text, subject)), 160)
	w.appendEventLocked(StateEvent{At: ts, Kind: "agent_event", App: kind, Title: subject, Detail: detail})

	if strings.Contains(kind, "failed") || strings.Contains(kind, "error") {
		errLine := nonEmpty(detail, kind)
		if errLine != w.lastErr {
			w.lastErr = errLine
			diff.ErrorAppeared = errLine
			diff.Significant = true
			diff.Reasons = append(diff.Reasons, "后台任务出现失败: "+truncate(errLine, 80))
			w.pushErrorLocked(errLine)
		}
	}
	w.state.UpdatedAt = ts
	w.persistLocked()
	return diff
}

// ApplyBrowserPage records the active browser tab title and URL from the integrated browser or UI.
func (w *WorldEngine) ApplyBrowserPage(title, url string, now time.Time) StateDiff {
	w.mu.Lock()
	defer w.mu.Unlock()

	ts := now.Unix()
	title = strings.TrimSpace(title)
	url = strings.TrimSpace(url)
	prevURL := w.state.BrowserURL
	if title != "" {
		w.state.BrowserTitle = truncate(title, 200)
	}
	if url != "" {
		w.state.BrowserURL = truncate(url, 240)
	}

	var diff StateDiff
	if url != "" && url != prevURL {
		w.appendEventLocked(StateEvent{
			At:     ts,
			Kind:   "browser_page",
			App:    "browser",
			Title:  truncate(title, 100),
			Detail: truncate(url, 180),
		})
		diff.Reasons = append(diff.Reasons, "浏览器切换到: "+truncate(nonEmpty(title, url), 80))
		w.state.UpdatedAt = ts
		w.persistLocked()
	}
	return diff
}

// ApplyExternalSignal normalizes external or runtime events (IM, terminal exit, triggers, cron, workflow) into WorldState.
func (w *WorldEngine) ApplyExternalSignal(kind, source, title, detail string, isError bool, now time.Time) StateDiff {
	w.mu.Lock()
	defer w.mu.Unlock()

	ts := now.Unix()
	k := nonEmpty(strings.TrimSpace(kind), "external")
	src := truncate(strings.TrimSpace(source), 40)
	ttl := truncate(oneLine(strings.TrimSpace(title)), 100)
	det := truncate(oneLine(strings.TrimSpace(detail)), 160)

	w.appendEventLocked(StateEvent{
		At:     ts,
		Kind:   k,
		App:    src,
		Title:  ttl,
		Detail: det,
	})

	var diff StateDiff
	if isError {
		errLine := nonEmpty(det, nonEmpty(ttl, k))
		if errLine != "" && errLine != w.lastErr {
			w.lastErr = errLine
			diff.ErrorAppeared = errLine
			diff.Significant = true
			diff.Reasons = append(diff.Reasons, fmt.Sprintf("%s 出现异常: %s", nonEmpty(src, k), truncate(errLine, 80)))
			w.pushErrorLocked(errLine)
		}
	}
	w.state.UpdatedAt = ts
	w.persistLocked()
	return diff
}

func (w *WorldEngine) pushErrorLocked(line string) {
	line = truncate(oneLine(line), 200)
	for _, e := range w.state.RecentErrors {
		if e == line {
			return
		}
	}
	w.state.RecentErrors = append(w.state.RecentErrors, line)
	if len(w.state.RecentErrors) > 8 {
		w.state.RecentErrors = append([]string(nil), w.state.RecentErrors[len(w.state.RecentErrors)-8:]...)
	}
}

// Summary renders a compact context block for Task Discovery prompts.
func (w *WorldEngine) Summary(now time.Time) string {
	s := w.State()
	var b strings.Builder
	fmt.Fprintf(&b, "活跃应用: %s | 窗口: %s | 全屏: %v | OS空闲: %ds | 5分钟切窗次数: %d\n",
		nonEmpty(s.ActiveApp, "未知"), nonEmpty(s.ActiveWindow, "未知"), s.IsFullscreen, s.OSIdleSecs, s.AppSwitches5m)
	if s.PreviousApp != "" || s.PreviousWindow != "" {
		fmt.Fprintf(&b, "上一窗口: %s (%s)\n", nonEmpty(s.PreviousApp, "-"), truncate(s.PreviousWindow, 80))
	}
	if s.BrowserTitle != "" || s.BrowserURL != "" {
		fmt.Fprintf(&b, "最近浏览器: %s %s\n", truncate(s.BrowserTitle, 80), s.BrowserURL)
	}
	if s.WorkspaceBranch != "" || s.WorkspaceDirtyCount > 0 {
		fmt.Fprintf(&b, "工作区分支: %s | 未提交修改: %d (%s)\n",
			nonEmpty(s.WorkspaceBranch, "-"), s.WorkspaceDirtyCount, strings.Join(s.WorkspaceDirtyFiles, ", "))
	}
	if len(s.RecentErrors) > 0 {
		b.WriteString("近期错误信号:\n")
		for _, e := range s.RecentErrors {
			b.WriteString("- " + e + "\n")
		}
	}
	if s.ScreenDigest != "" {
		b.WriteString("屏幕摘要:\n" + truncate(s.ScreenDigest, 600) + "\n")
	}
	if len(s.Timeline) > 0 {
		start := len(s.Timeline) - 6
		if start < 0 {
			start = 0
		}
		b.WriteString("近期状态流:\n")
		for _, ev := range s.Timeline[start:] {
			fmt.Fprintf(&b, "- [%s] %s %s %s\n",
				time.Unix(ev.At, 0).Format("15:04:05"), ev.Kind, ev.App, truncate(nonEmpty(ev.Detail, ev.Title), 80))
		}
	}
	return b.String()
}

func isBrowserApp(app string) bool {
	a := strings.ToLower(strings.TrimSpace(app))
	return strings.Contains(a, "chrome") || strings.Contains(a, "msedge") ||
		strings.Contains(a, "firefox") || strings.Contains(a, "brave") || strings.Contains(a, "arc")
}

func extractErrorCue(digest string) string {
	cues := []string{"panic:", "error:", "failed", "exception", "traceback", "fatal:", "编译失败", "报错", "失败:"}
	for _, line := range strings.Split(strings.ReplaceAll(digest, "\r\n", "\n"), "\n") {
		trim := strings.TrimSpace(line)
		if len([]rune(trim)) < 6 || len([]rune(trim)) > 240 {
			continue
		}
		low := strings.ToLower(trim)
		for _, cue := range cues {
			if strings.Contains(low, cue) {
				return trim
			}
		}
	}
	return ""
}
