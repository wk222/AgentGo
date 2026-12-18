package browsercontrol

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// Session is a dedicated browser connection for trusted, in-process adapters.
// Unlike Controller, it is not exposed as an agent tool and shares no tabs with it.
type Session struct {
	conn    *cdpConn
	owned   bool
	once    sync.Once
	mu      sync.Mutex
	targets map[string]bool
	cmd     *exec.Cmd
	profile string
}

func OpenSession(ctx context.Context, cfg Config) (*Session, error) {
	conn, cmd, _, err := connectBrowser(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &Session{conn: conn, owned: cmd != nil, targets: make(map[string]bool),
		cmd: cmd, profile: cfg.ProfileDir}, nil
}

func (s *Session) Call(ctx context.Context, session, method string, params, out any) error {
	return s.conn.call(ctx, session, method, params, out)
}

func (s *Session) NewPage(ctx context.Context, pageURL string) (string, string, error) {
	var target struct{ TargetID string }
	if err := s.Call(ctx, "", "Target.createTarget", map[string]any{"url": pageURL}, &target); err != nil {
		return "", "", err
	}
	var attached struct{ SessionID string }
	err := s.Call(ctx, "", "Target.attachToTarget", map[string]any{
		"targetId": target.TargetID, "flatten": true,
	}, &attached)
	if err != nil {
		_ = s.Call(ctx, "", "Target.closeTarget", map[string]any{"targetId": target.TargetID}, nil)
	} else {
		s.mu.Lock()
		s.targets[target.TargetID] = true
		s.mu.Unlock()
	}
	return target.TargetID, attached.SessionID, err
}

func (s *Session) ClosePage(ctx context.Context, target string) {
	if err := s.Call(ctx, "", "Target.closeTarget", map[string]any{"targetId": target}, nil); err != nil {
		return
	}
	s.mu.Lock()
	delete(s.targets, target)
	s.mu.Unlock()
}

func (s *Session) Evaluate(ctx context.Context, session, expression string, out any) error {
	var result struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails json.RawMessage `json:"exceptionDetails"`
	}
	if err := s.Call(ctx, session, "Runtime.evaluate", map[string]any{
		"expression": expression, "returnByValue": true, "awaitPromise": true,
	}, &result); err != nil {
		return err
	}
	if len(result.ExceptionDetails) > 0 {
		// Script exceptions can contain page data or credentials.
		return errors.New("browser adapter script failed")
	}
	if out != nil {
		return json.Unmarshal(result.Result.Value, out)
	}
	return nil
}

func (s *Session) Alive() bool {
	select {
	case <-s.conn.Done():
		return false
	default:
		return true
	}
}

func (s *Session) Close() {
	s.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if s.owned {
			_ = s.Call(ctx, "", "Browser.close", nil, nil)
			select {
			case <-s.conn.Done():
			case <-ctx.Done():
				if s.cmd.Process != nil {
					_ = s.cmd.Process.Kill()
				}
			}
			_ = os.Remove(filepath.Join(s.profile, "DevToolsActivePort"))
		} else {
			s.mu.Lock()
			targets := s.targets
			s.targets = make(map[string]bool)
			s.mu.Unlock()
			for target := range targets {
				s.ClosePage(ctx, target)
			}
		}
		s.conn.close()
	})
}
