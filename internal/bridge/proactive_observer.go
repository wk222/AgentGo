package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image"
	"image/png"
	"log"
	"os/exec"
	"strings"
	"time"

	"agentgo/internal/computeruse"
	"agentgo/internal/config"
	"agentgo/internal/proactive"
	"agentgo/internal/processutil"
	"agentgo/internal/visionocr"
)

const (
	observerFgInterval = 5 * time.Second
	observerWsInterval = 30 * time.Second
	observerOCRMinGap  = 60 * time.Second
)

func (rt *Runtime) world() *proactive.WorldEngine {
	if rt == nil {
		return nil
	}
	rt.worldOnce.Do(func() {
		rt.worldEngine = proactive.NewWorldEngine(rt.dataDir)
	})
	return rt.worldEngine
}

func (rt *Runtime) userModelStore() *proactive.UserModelStore {
	if rt == nil {
		return nil
	}
	rt.userModelOnce.Do(func() {
		rt.userModel = proactive.NewUserModelStore(rt.dataDir)
	})
	return rt.userModel
}

// IsPrivacyBlocked checks whether appName or windowTitle is AgentGo's own window
// or matches any privacy blocklist token.
func IsPrivacyBlocked(appName, windowTitle string, custom []string) bool {
	appLow := strings.ToLower(strings.TrimSpace(appName))
	titleLow := strings.ToLower(strings.TrimSpace(windowTitle))
	if appLow == "agentgo.exe" || appLow == "agentgo" || titleLow == "agentgo" ||
		appLow == "mate.exe" || appLow == "mate" || titleLow == "work partner" {
		return true
	}
	haystack := strings.TrimSpace(appLow + " " + titleLow)
	if haystack == "" {
		return false
	}
	list := custom
	if len(list) == 0 {
		list = defaultPrivacyBlocklist()
	}
	for _, raw := range list {
		tok := strings.ToLower(strings.TrimSpace(raw))
		if tok != "" && strings.Contains(haystack, tok) {
			return true
		}
	}
	return false
}

// ObserverRunning reports whether the continuous observer loop is active.
func (rt *Runtime) ObserverRunning() bool {
	if rt == nil {
		return false
	}
	return rt.observerRunning.Load()
}

func (rt *Runtime) syncProactiveObserver() {
	if rt == nil {
		return
	}
	s := rt.ProactiveSettings()
	want := s.Enabled && !s.Paused && s.StateDiscoveryEnabled && (s.ScreenObserverEnabled || s.WorkspaceSignals)
	if want {
		rt.StartProactiveObserver()
	} else {
		rt.StopProactiveObserver()
	}
}

// StartProactiveObserver starts the background multi-source observer loop idempotently.
func (rt *Runtime) StartProactiveObserver() {
	if rt == nil {
		return
	}
	rt.observerMu.Lock()
	defer rt.observerMu.Unlock()
	if rt.observerStop != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	rt.observerStop = cancel
	rt.observerRunning.Store(true)
	go rt.runObserverLoop(ctx)
}

// StopProactiveObserver stops the continuous observer daemon cleanly.
func (rt *Runtime) StopProactiveObserver() {
	if rt == nil {
		return
	}
	rt.observerMu.Lock()
	stop := rt.observerStop
	rt.observerStop = nil
	rt.observerMu.Unlock()
	rt.observerRunning.Store(false)
	if stop != nil {
		stop()
	}
}

func (rt *Runtime) runObserverLoop(ctx context.Context) {
	defer func() {
		rt.observerRunning.Store(false)
		if r := recover(); r != nil {
			log.Printf("[proactive-observer] recovered from panic: %v", r)
		}
	}()

	fgTicker := time.NewTicker(observerFgInterval)
	wsTicker := time.NewTicker(observerWsInterval)
	defer fgTicker.Stop()
	defer wsTicker.Stop()

	var lastOCRAt time.Time
	var lastScreenHash string

	for {
		select {
		case <-ctx.Done():
			return
		case <-fgTicker.C:
			settings := rt.ProactiveSettings()
			now := time.Now()
			if settings.PausedUntil > 0 && now.Unix() >= settings.PausedUntil {
				settings.PausedUntil = 0
				if saved, err := rt.SaveProactiveSettings(settings); err == nil {
					settings = saved
				}
			}
			if !settings.Enabled || settings.IsPaused(now) || !settings.StateDiscoveryEnabled || !settings.ScreenObserverEnabled {
				continue
			}
			rt.sampleForegroundStep(ctx, settings, &lastOCRAt, &lastScreenHash)
		case <-wsTicker.C:
			settings := rt.ProactiveSettings()
			now := time.Now()
			if settings.PausedUntil > 0 && now.Unix() >= settings.PausedUntil {
				settings.PausedUntil = 0
				if saved, err := rt.SaveProactiveSettings(settings); err == nil {
					settings = saved
				}
			}
			if !settings.Enabled || settings.IsPaused(now) || !settings.StateDiscoveryEnabled || !settings.WorkspaceSignals {
				continue
			}
			if branch, dirty, ok := rt.readWorkspaceGitSnapshot(); ok {
				diff := rt.world().ApplyWorkspace(branch, dirty, now)
				if diff.Significant {
					rt.runStateDiscoveryPass(diff)
				}
			}
		}
	}
}

func (rt *Runtime) sampleForegroundStep(ctx context.Context, settings ProactiveSettings, lastOCRAt *time.Time, lastScreenHash *string) {
	fg, err := computeruse.SnapshotForeground()
	if err != nil {
		return
	}
	now := time.Now()
	if IsPrivacyBlocked(fg.AppName, fg.WindowTitle, settings.PrivacyBlocklist) {
		return
	}

	diff := rt.world().ApplyForeground(proactive.ForegroundSample{
		AppName:      fg.AppName,
		WindowTitle:  fg.WindowTitle,
		IdleSecs:     fg.IdleSecs,
		IsFullscreen: fg.IsFullscreen,
	}, now)

	if diff.AppChanged || diff.DwellMilestone {
		if uiaText := captureUIADigest(); uiaText != "" {
			d2 := rt.world().ApplyScreenDigest(uiaText, "", now)
			diff = mergeStateDiff(diff, d2)
		}
	}

	if settings.ScreenOCREnabled && (lastOCRAt.IsZero() || now.Sub(*lastOCRAt) >= observerOCRMinGap) && (diff.AppChanged || diff.DwellMilestone) {
		*lastOCRAt = now
		if ocrText, frameHash := rt.captureChangedScreenOCR(ctx, lastScreenHash); ocrText != "" {
			d3 := rt.world().ApplyScreenDigest(ocrText, frameHash, now)
			diff = mergeStateDiff(diff, d3)
		}
	}

	if diff.Significant {
		rt.runStateDiscoveryPass(diff)
	}
}

func captureUIADigest() string {
	acc := computeruse.NewAccessibility()
	if acc == nil {
		return ""
	}
	title, nodes, err := acc.Tree(computeruse.UITarget{}, 4)
	if err != nil || len(nodes) == 0 {
		return ""
	}
	var b strings.Builder
	if strings.TrimSpace(title) != "" {
		b.WriteString(title + "\n")
	}
	seen := map[string]bool{}
	for _, n := range nodes {
		name := strings.TrimSpace(n.Name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		fmt.Fprintf(&b, "[%s] %s\n", n.Role, name)
		if len([]rune(b.String())) >= 800 {
			break
		}
	}
	return b.String()
}

func (rt *Runtime) captureChangedScreenOCR(ctx context.Context, lastHash *string) (string, string) {
	if !computeruse.Supported() {
		return "", ""
	}
	sub := computeruse.NewSubstrate()
	img, err := sub.Capture()
	if err != nil || img == nil {
		return "", ""
	}
	hash := fastImageSampleHash(img)
	if hash == "" || hash == *lastHash {
		return "", hash
	}
	*lastHash = hash

	provider, err := rt.pickObserverOCRProvider(ctx)
	if err != nil || provider == nil {
		return "", hash
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return "", hash
	}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	octx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := provider.Recognize(octx, visionocr.MediaRef{DataURL: dataURL}, visionocr.Options{
		MaxPixels: 1280 * 720,
		Prompt:    "Extract concise visible text, errors, titles, and task status lines.",
	})
	if err != nil || res == nil {
		return "", hash
	}
	return res.Text, hash
}

func (rt *Runtime) pickObserverOCRProvider(ctx context.Context) (visionocr.Provider, error) {
	if p, err := visionocr.Pick(ctx, config.OCRProvider.Get()); err == nil {
		return p, nil
	}
	cfg := rt.LLMConfig()
	if strings.TrimSpace(cfg.APIKey) == "" || strings.TrimSpace(cfg.APIBase) == "" {
		return nil, fmt.Errorf("no vision API key")
	}
	model := strings.TrimSpace(config.OCRVisionModel.Get())
	if model == "" {
		model = strings.TrimSpace(config.VisionModel.Get())
	}
	if model == "" {
		model = cfg.Model
	}
	return visionocr.NewVLM(visionocr.VLMConfig{
		Endpoint: func() (string, string) {
			c := rt.LLMConfig()
			return c.APIBase, c.APIKey
		},
		Model: func() string { return model },
	}), nil
}

func fastImageSampleHash(img *image.RGBA) string {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return ""
	}
	hsh := sha256.New()
	stepX := max(1, w/16)
	stepY := max(1, h/12)
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			c := img.RGBAAt(x, y)
			_, _ = hsh.Write([]byte{c.R & 0xF0, c.G & 0xF0, c.B & 0xF0})
		}
	}
	return hex.EncodeToString(hsh.Sum(nil))[:16]
}

func (rt *Runtime) readWorkspaceGitSnapshot() (branch string, dirty []string, ok bool) {
	ws := strings.TrimSpace(rt.WorkspaceRoot())
	if ws == "" {
		return "", nil, false
	}
	bCmd := exec.Command("git", "branch", "--show-current")
	bCmd.Dir = ws
	processutil.HideWindow(bCmd)
	if out, err := bCmd.Output(); err == nil {
		branch = strings.TrimSpace(string(out))
	}

	sCmd := exec.Command("git", "status", "--porcelain")
	sCmd.Dir = ws
	processutil.HideWindow(sCmd)
	out, err := sCmd.Output()
	if err != nil {
		return branch, nil, false
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			dirty = append(dirty, fields[len(fields)-1])
		} else {
			dirty = append(dirty, line)
		}
	}
	return branch, dirty, true
}

func mergeStateDiff(a, b proactive.StateDiff) proactive.StateDiff {
	out := a
	out.Significant = a.Significant || b.Significant
	out.AppChanged = a.AppChanged || b.AppChanged
	out.JustSwitchedApp = a.JustSwitchedApp || b.JustSwitchedApp
	if b.DwellSecs > out.DwellSecs {
		out.DwellSecs = b.DwellSecs
	}
	out.DwellMilestone = a.DwellMilestone || b.DwellMilestone
	out.RapidSwitching = a.RapidSwitching || b.RapidSwitching
	if out.ErrorAppeared == "" {
		out.ErrorAppeared = b.ErrorAppeared
	}
	out.WorkspaceBurst = a.WorkspaceBurst || b.WorkspaceBurst
	out.ReturnedFromIdle = a.ReturnedFromIdle || b.ReturnedFromIdle
	out.Reasons = append(out.Reasons, b.Reasons...)
	return out
}
