package bridge

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/config"
	"agentgo/internal/proactive"
)

// ProactiveSettings controls proactive observation, delivery ladder ceiling,
// open-loop extraction, sandboxed pre-work, screen observer, autonomous cap, and away IM relay.
type ProactiveSettings struct {
	Enabled               bool     `json:"enabled"`
	Paused                bool     `json:"paused"`
	PausedUntil           int64    `json:"paused_until"`
	LLMEnabled            bool     `json:"llm_enabled"`
	MaxStage              string   `json:"max_stage"`
	OpenLoopsEnabled      bool     `json:"open_loops_enabled"`
	WorkspaceSignals      bool     `json:"workspace_signals"`
	PrepareEnabled        bool     `json:"prepare_enabled"`
	ScreenObserverEnabled bool     `json:"screen_observer_enabled"`
	ScreenOCREnabled      bool     `json:"screen_ocr_enabled"`
	StateDiscoveryEnabled bool     `json:"state_discovery_enabled"`
	AutonomousEnabled     bool     `json:"autonomous_enabled"`
	MaxAutonomousPerDay   int      `json:"max_autonomous_per_day"`
	PrivacyBlocklist      []string `json:"privacy_blocklist,omitempty"`
	AwayMinutes           int      `json:"away_minutes"`
	IMRelayEnabled        bool     `json:"im_relay_enabled"`
	IMTargetSession       string   `json:"im_target_session"`
	TrayResident          bool     `json:"tray_resident"`
}

func defaultPrivacyBlocklist() []string {
	return []string{
		"1password", "bitwarden", "keepass", "inprivate", "incognito",
		"无痕", "密码", "登录", "网银", "支付宝", "wechatpay",
	}
}

func defaultProactiveSettings() ProactiveSettings {
	return ProactiveSettings{
		Enabled:               false,
		LLMEnabled:            false,
		MaxStage:              string(proactive.StageInbox),
		OpenLoopsEnabled:      true,
		WorkspaceSignals:      true,
		PrepareEnabled:        true,
		ScreenObserverEnabled: false,
		ScreenOCREnabled:      false,
		StateDiscoveryEnabled: true,
		AutonomousEnabled:     false,
		MaxAutonomousPerDay:   5,
		PrivacyBlocklist:      defaultPrivacyBlocklist(),
		AwayMinutes:           10,
		IMRelayEnabled:        false,
		IMTargetSession:       "",
		TrayResident:          false,
	}
}

func proactiveSettingsPath(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		return ""
	}
	return filepath.Join(dataDir, "proactive", "settings.json")
}

func (h *proactiveHost) readSavedProactiveSettings() (ProactiveSettings, bool) {
	def := defaultProactiveSettings()
	if h == nil {
		return def, false
	}
	p := proactiveSettingsPath(h.dep().DataDir())
	if p == "" {
		return def, false
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return def, false
	}
	s := def
	if json.Unmarshal(data, &s) != nil {
		return def, false
	}
	if s.AwayMinutes <= 0 {
		s.AwayMinutes = 10
	}
	if s.MaxAutonomousPerDay <= 0 {
		s.MaxAutonomousPerDay = 5
	}
	if s.PrivacyBlocklist == nil {
		s.PrivacyBlocklist = defaultPrivacyBlocklist()
	}
	s.MaxStage = string(proactive.ParseStage(s.MaxStage))
	return s, true
}

// ProactiveSettings returns the effective proactive configuration (persisted settings
// merged with AGENTGO_PROACTIVE / AGENTGO_PROACTIVE_LLM env flags).
func (h *proactiveHost) ProactiveSettings() ProactiveSettings {
	s, ok := h.readSavedProactiveSettings()
	if !ok {
		// When activated purely via env var without a saved settings file, stay in shadow StageRecord
		// so CLI/test shadow expectations remain unchanged.
		if config.Proactive.On() {
			s.Enabled = true
			s.MaxStage = string(proactive.StageRecord)
		}
		if config.ProactiveLLM.On() {
			s.LLMEnabled = true
		}
		return s
	}
	if config.Proactive.On() {
		s.Enabled = true
	}
	if config.ProactiveLLM.On() {
		s.LLMEnabled = true
	}
	return s
}

// IsPaused reports whether proactive observation and nudges are temporarily or manually paused.
func (s ProactiveSettings) IsPaused(now time.Time) bool {
	return s.Paused || (s.PausedUntil > 0 && now.Unix() < s.PausedUntil)
}

// IsProactivePaused reports whether proactive mode is currently paused (manual or timed snooze).
func (h *proactiveHost) IsProactivePaused(now time.Time) bool {
	return h != nil && h.ProactiveSettings().IsPaused(now)
}

// SetProactiveControl applies one-click enable, disable, timed/manual pause, resume, preset or quick toggle actions.
func (h *proactiveHost) SetProactiveControl(action string, minutes int, preset string) (ProactiveSettings, error) {
	if h == nil {
		return ProactiveSettings{}, fmt.Errorf("runtime is nil")
	}
	s := h.ProactiveSettings()
	now := time.Now()
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "enable":
		s.Enabled = true
		s.Paused = false
		s.PausedUntil = 0
		if s.MaxStage == "" || s.MaxStage == string(proactive.StageRecord) {
			s.MaxStage = string(proactive.StageInbox)
		}
	case "disable":
		s.Enabled = false
		s.Paused = false
		s.PausedUntil = 0
	case "pause":
		if minutes > 0 {
			s.Paused = false
			s.PausedUntil = now.Add(time.Duration(minutes) * time.Minute).Unix()
		} else {
			s.Paused = true
			s.PausedUntil = 0
		}
	case "pause_tomorrow":
		target := time.Date(now.Year(), now.Month(), now.Day()+1, 9, 0, 0, 0, now.Location())
		s.Paused = false
		s.PausedUntil = target.Unix()
	case "resume":
		s.Enabled = true
		s.Paused = false
		s.PausedUntil = 0
	case "preset":
		p := strings.ToLower(strings.TrimSpace(preset))
		switch p {
		case "observe":
			s.Enabled = true
			s.Paused = false
			s.PausedUntil = 0
			s.MaxStage = string(proactive.StageInbox)
			s.PrepareEnabled = false
			s.AutonomousEnabled = false
		case "prepare":
			s.Enabled = true
			s.Paused = false
			s.PausedUntil = 0
			s.MaxStage = string(proactive.StagePrepare)
			s.PrepareEnabled = true
			s.AutonomousEnabled = false
			s.OpenLoopsEnabled = true
			s.WorkspaceSignals = true
			s.StateDiscoveryEnabled = true
		case "autonomous":
			s.Enabled = true
			s.Paused = false
			s.PausedUntil = 0
			s.MaxStage = string(proactive.StagePrepare)
			s.PrepareEnabled = true
			s.AutonomousEnabled = true
			s.OpenLoopsEnabled = true
			s.WorkspaceSignals = true
			s.StateDiscoveryEnabled = true
		default:
			return s, fmt.Errorf("unknown proactive preset %q", preset)
		}
	case "toggle_screen":
		s.ScreenObserverEnabled = !s.ScreenObserverEnabled
		if !s.ScreenObserverEnabled {
			s.ScreenOCREnabled = false
		}
	case "toggle_im":
		s.IMRelayEnabled = !s.IMRelayEnabled
	case "toggle_tray":
		s.TrayResident = !s.TrayResident
	default:
		return s, fmt.Errorf("unknown proactive control action %q", action)
	}
	return h.SaveProactiveSettings(s)
}

func (h *proactiveHost) proactiveEnabled() bool {
	if h == nil {
		return false
	}
	if config.Proactive.On() {
		return true
	}
	s, ok := h.readSavedProactiveSettings()
	return ok && s.Enabled
}

func (h *proactiveHost) effectiveProactiveStage() proactive.Stage {
	if h == nil {
		return proactive.StageRecord
	}
	s, ok := h.readSavedProactiveSettings()
	if !ok {
		return proactive.StageRecord
	}
	return proactive.ParseStage(s.MaxStage)
}

// TrayResidentEnabled reports whether closing the main desktop window should hide to tray
// instead of terminating the background agent runtime.
func (h *proactiveHost) TrayResidentEnabled() bool {
	if h == nil {
		return false
	}
	s, ok := h.readSavedProactiveSettings()
	if !ok {
		return false
	}
	return s.TrayResident
}

// SaveProactiveSettings validates and persists settings atomically, then refreshes runtime hooks.
func (h *proactiveHost) SaveProactiveSettings(in ProactiveSettings) (ProactiveSettings, error) {
	if in.AwayMinutes <= 0 {
		in.AwayMinutes = 10
	}
	if in.MaxAutonomousPerDay <= 0 {
		in.MaxAutonomousPerDay = 5
	}
	if in.PrivacyBlocklist == nil {
		in.PrivacyBlocklist = defaultPrivacyBlocklist()
	}
	in.MaxStage = string(proactive.ParseStage(in.MaxStage))
	in.IMTargetSession = strings.TrimSpace(in.IMTargetSession)

	p := proactiveSettingsPath(h.dep().DataDir())
	if p != "" {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return in, err
		}
		b, err := json.MarshalIndent(in, "", "  ")
		if err != nil {
			return in, err
		}
		tmp := p + ".tmp"
		if err := os.WriteFile(tmp, b, 0o644); err != nil {
			return in, err
		}
		if err := os.Rename(tmp, p); err != nil {
			_ = os.Remove(tmp)
			return in, err
		}
	}

	eff := h.ProactiveSettings()
	if eff.Enabled {
		agent.SetGateObserver(func(sessionID, kind, evidence string) {
			h.ObserveGateHit(sessionID, kind, evidence)
		})
	} else {
		agent.SetGateObserver(nil)
	}
	if r := h.dep().AgentRunner(); r != nil && r.Heartbeat() != nil {
		hb := r.Heartbeat()
		cfg := hb.GetConfig()
		wantActive := eff.Enabled && !eff.Paused && eff.OpenLoopsEnabled
		if cfg.Active != wantActive {
			cfg.Active = wantActive
			_ = hb.UpdateConfig(cfg)
		}
		if wantActive {
			hb.Start()
		}
	}
	h.syncProactiveObserver()
	h.notifyProactiveUpdated()
	return eff, nil
}

func (h *proactiveHost) SetProactiveUpdatedHook(fn func()) {
	if h == nil {
		return
	}
	h.proactiveMu.Lock()
	h.onProactiveUpdated = fn
	h.proactiveMu.Unlock()
}

func (h *proactiveHost) notifyProactiveUpdated() {
	if h == nil {
		return
	}
	h.proactiveMu.RLock()
	fn := h.onProactiveUpdated
	h.proactiveMu.RUnlock()
	if fn != nil {
		fn()
	}
}
