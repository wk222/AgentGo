package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/computeruse"
	"agentgo/internal/config"
	"agentgo/internal/governance"
)

// computer_use: the model sees the screen and drives the mouse and keyboard.
//
// Off unless AGENTGO_COMPUTER_USE is set - enabling it is the user's consent,
// so individual clicks are not put through approval (a task is dozens of
// them). The brake is Ctrl+Alt+Esc, a real keypress the model cannot send
// (see computeruse.StartStopHotkey). The governance risk is declared HIGH for
// audit.

const computerUseDescription = `See and control the user's Windows desktop: take a screenshot, then click, type and press keys, like a person at the keyboard.
This tool is in your tool list: call it directly. Do not call tool_search for it, and never claim you cannot see the screen without having called action=screenshot first.

Loop: 1) action=screenshot  2) decide from the image  3) one action (click/type/key/scroll/drag)  4) every action returns a fresh screenshot - look at it before the next step.

Rules:
- Coordinates are pixels of the LATEST screenshot, origin top-left. Never guess coordinates from an old image.
- To read small text or hit a tiny target use action=zoom (x1,y1,x2,y2), then pass the returned zoom_id with x,y measured in the zoom image.
- action=screenshot with window (part of a title) returns just that window's picture, complete even when other windows cover it. When the window is in front you also get a zoom_id to click through; when it is covered you can only read it.
- type and key (and clicks) reach the window IN FRONT, never a covered one: a ui_ action on a window does not bring it forward. When you mean to type into a particular window, pass window on type/key so the call is refused instead of typing into some other window; the result also names the window the input went to, so check it. Ctrl+A then Delete in the wrong window destroys the user's text.
- Prefer keys over mouse when a shortcut exists (ctrl+l, alt+tab, enter).
- Prefer the accessibility actions over pixel clicks when the app exposes controls: ui_tree (window = part of the title; lists controls with ids and the center in screenshot pixels), then ui_press / ui_set_value / ui_read / ui_focus with element_id or role+name. They do not depend on layout, scaling or theme. ui_press clicks the center itself when a control has no invoke pattern. ui_focus with window brings that window to the front (the result says so, or says Windows refused; with no element it does only that); do that before type/key, which only reach the window in front. type is paced at roughly 40 characters per second so slow apps do not garble it and "Typed N characters" only says they were sent: read the field back (ui_read) or screenshot the window to confirm the text is exact, and use ui_set_value for long text. If ui_tree reports no tree (games, custom-drawn or web-content areas) fall back to screenshot + click.
- An element id belongs to the ui_tree that produced it: if the window re-rendered since, the call comes back stale_observation (naming what the id was and what it is now) and nothing was clicked. Run ui_tree again and use the new ids, or select by role+name, which survives re-renders.
- Every input action reports an "Effect" line: it compares the screen before and after. "changed" gives the region that differs; "no_visible_change" means the action may not have worked, so look at the new screenshot and change something (another target, a wait, a key) instead of repeating the same action blindly; "small_change" is likely only a caret or clock. A ui_ action that names a window is judged on that window's own picture (so it works while the window is covered); ui_press never pixel-clicks an element another window covers.
- Use batch to run several steps with one screenshot at the end, only when nothing in between needs a look. Keys that delete, cut, close or lock need allow_destructive=true.
- Errors carry an "escalation": retry = fix the arguments and call again; use_different_tool = take a screenshot first; ask_user = tell the user what is wrong; stop = the user pressed Stop, do not call this tool again this turn.
- Do not type passwords or secrets. If a UAC prompt or the lock screen appears, ask the user.`

// computerUseBackend lazily starts either an in-process Controller or a
// sidecar connection, and re-launches the sidecar if its connection dies.
type computerUseBackend struct {
	mu      sync.Mutex
	cur     computeruse.Doer
	closeFn func()
	mk      func(ctx context.Context) (computeruse.Doer, func(), error)
}

func (b *computerUseBackend) Do(ctx context.Context, req computeruse.Request) (*computeruse.Result, error) {
	b.mu.Lock()
	if b.cur == nil {
		d, closeFn, err := b.mk(ctx)
		if err != nil {
			b.mu.Unlock()
			return nil, err
		}
		b.cur, b.closeFn = d, closeFn
	}
	d := b.cur
	b.mu.Unlock()

	res, err := d.Do(ctx, req)
	if err != nil {
		if e := computeruse.AsError(err); e.Code == computeruse.CodeSidecarUnavailable || e.Code == computeruse.CodeOutcomeUnknown {
			b.mu.Lock()
			if b.cur == d && b.closeFn != nil {
				b.closeFn()
				b.cur, b.closeFn = nil, nil // the next call starts a fresh session
			}
			b.mu.Unlock()
		}
	}
	return res, err
}

var (
	cuOnce    sync.Once
	cuBackend *computerUseBackend
)

func sharedComputerUseBackend() *computerUseBackend {
	cuOnce.Do(func() {
		cuBackend = &computerUseBackend{mk: func(ctx context.Context) (computeruse.Doer, func(), error) {
			if exe := config.ComputerUseSidecar.Get(); exe != "" {
				return startSidecar(ctx, exe)
			}
			ctl := computeruse.New(computeruse.NewSubstrate(), computeruse.WithAccessibility(computeruse.NewAccessibility()))
			stopKey, err := computeruse.StartStopHotkey(ctl)
			if err != nil {
				// Not fatal, but the user must know there is no brake.
				fmt.Fprintf(os.Stderr, "computer_use: stop hotkey unavailable: %v\n", err)
			}
			return ctl, stopKey, nil
		}}
	})
	return cuBackend
}

func startSidecar(ctx context.Context, exe string) (computeruse.Doer, func(), error) {
	if c, err := computeruse.Connect(ctx); err == nil { // one is already running (maybe elevated)
		return c, func() { _ = c.Close() }, nil
	}
	c, cmd, err := computeruse.LaunchSidecar(ctx, exe)
	if err != nil {
		return nil, nil, err
	}
	return c, func() {
		_ = c.Close()
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}, nil
}

// RegisterComputerUseTool registers `computer_use` when AGENTGO_COMPUTER_USE
// is on and this build has a desktop substrate. It is safe to call repeatedly.
func RegisterComputerUseTool(r *Registry) error {
	if !config.ComputerUse.On() || !computeruse.Supported() {
		return nil
	}
	backend := sharedComputerUseBackend()
	// Enhanced, so the screenshot itself can reach the model. That needs the fork of Eino in eino-runtime: upstream
	// built the tool message as ToolMessage("", callID) with the parts only in UserInputMultiContent, and a text-only
	// result therefore went out as {"role":"tool","content":""} (measured 2026-11-18: the model claimed the screenshot
	// was empty while the file sat on disk). The fork puts a text-only result into Content as well, and keeps Content
	// empty when an image is present so go-openai does not refuse the message.
	t, err := utils.InferEnhancedTool("computer_use", computerUseDescription,
		func(ctx context.Context, in computeruse.Request) (*schema.ToolResult, error) {
			ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
			defer cancel()
			return computerUseToolResult(backend.Do(ctx, in)), nil
		})
	if err != nil {
		return err
	}
	// Static: this tool is the only way to touch the desktop, and behind tool_search the model has to search for it and
	// then call it in the same turn. Measured with moma/qwen3.7-max and moma/auto (2026-11-18): both called
	// tool_search("select:computer_use"), got the schema, and then answered "the tool is not authorised" / invented a
	// window title without ever calling it. It is only registered when the user turned it on, so it is not paying for
	// its schema on the machines that do not want it. High risk stays: every call is audited.
	r.Declare(Spec{Name: "computer_use", Source: "computeruse", Static: true, Mutating: true, Risk: governance.RiskHigh})
	r.AddTool(t)
	return nil
}

// computerUseToolResult turns an action outcome into a tool result. Failures are returned as data, not as a Go error:
// the model has to read the escalation, and a tool error would abort the run instead.
//
// The screenshot rides along as an image part so the model can look at it, and its path is named in the text as well
// (some models answer better from the file, and vision_advisor can read it). This reaches the wire only with the Eino
// fork in eino-runtime; the reason is in the comment on RegisterComputerUseTool.
func computerUseToolResult(res *computeruse.Result, err error) *schema.ToolResult {
	if err != nil {
		b, _ := json.Marshal(map[string]any{"error": computeruse.AsError(err)})
		return &schema.ToolResult{Parts: []schema.ToolOutputPart{{Type: schema.ToolPartTypeText, Text: string(b)}}}
	}
	text := res.Text
	var b64 string
	if len(res.PNG) > 0 {
		if p := saveScreenshot(res.PNG); p != "" {
			text += "\nScreenshot file: " + p
		}
		b64 = base64.StdEncoding.EncodeToString(res.PNG)
	}
	parts := []schema.ToolOutputPart{{Type: schema.ToolPartTypeText, Text: text}}
	if b64 != "" {
		parts = append(parts, schema.ToolOutputPart{
			Type: schema.ToolPartTypeImage,
			Image: &schema.ToolOutputImage{MessagePartCommon: schema.MessagePartCommon{
				Base64Data: &b64, MIMEType: "image/png",
			}},
		})
	}
	return &schema.ToolResult{Parts: parts}
}

var (
	shotMu  sync.Mutex
	shotSeq int
)

// saveScreenshot keeps the last few screenshots on disk (a small ring, so it
// never grows). Set AGENTGO_COMPUTER_USE_DIR to put them off the system drive.
func saveScreenshot(png []byte) string {
	dir := config.ComputerUseDir.Get()
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "agentgo-computeruse")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	shotMu.Lock()
	shotSeq = (shotSeq + 1) % 6
	p := filepath.Join(dir, fmt.Sprintf("shot-%d.png", shotSeq))
	shotMu.Unlock()
	if err := os.WriteFile(p, png, 0o600); err != nil {
		return ""
	}
	return p
}
