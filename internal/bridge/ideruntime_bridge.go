package bridge

import (
	"context"
	"errors"
	"strings"
	"time"

	"agentgo/internal/ideruntime"
)

// --- Terminal Operations ---

// TerminalCreate spawns a new interactive PTY terminal.
func (s *AppService) TerminalCreate(id, shell, cwd string, cols, rows int) (ideruntime.TerminalInfo, error) {
	ts := s.rt.TerminalService()
	if ts == nil {
		return ideruntime.TerminalInfo{}, errors.New("terminal service not initialized")
	}
	if cwd == "" {
		cwd = s.rt.WorkspaceRoot()
	} else if strings.HasPrefix(cwd, "file:") {
		if p, err := ideruntime.URIToPath(cwd); err == nil && p != "" {
			cwd = p
		}
	}
	return ts.CreateTerminal(id, shell, cwd, cols, rows)
}

// TerminalPoll fetches pending output from the terminal's ring buffer.
func (s *AppService) TerminalPoll(id string) string {
	ts := s.rt.TerminalService()
	if ts == nil {
		return ""
	}
	return ts.PollTerminal(id)
}

// TerminalWrite sends user keystrokes / commands to the PTY.
func (s *AppService) TerminalWrite(id, data string) error {
	ts := s.rt.TerminalService()
	if ts == nil {
		return errors.New("terminal service not initialized")
	}
	return ts.WriteTerminal(id, data)
}

// TerminalResize resizes terminal dimensions.
func (s *AppService) TerminalResize(id string, cols, rows int) error {
	ts := s.rt.TerminalService()
	if ts == nil {
		return errors.New("terminal service not initialized")
	}
	return ts.ResizeTerminal(id, cols, rows)
}

// TerminalClose terminates the terminal process.
func (s *AppService) TerminalClose(id string) error {
	ts := s.rt.TerminalService()
	if ts == nil {
		return nil
	}
	return ts.CloseTerminal(id)
}

// TerminalList lists active terminals.
func (s *AppService) TerminalList() []ideruntime.TerminalInfo {
	ts := s.rt.TerminalService()
	if ts == nil {
		return []ideruntime.TerminalInfo{}
	}
	return ts.ListTerminals()
}

// --- Search Operations ---

// SearchFiles searches for matching file paths across the workspace.
func (s *AppService) SearchFiles(pattern string, maxResults int) ([]string, error) {
	ss := s.rt.SearchService()
	if ss == nil {
		return nil, errors.New("search service not initialized")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return ss.SearchFiles(ctx, pattern, maxResults)
}
