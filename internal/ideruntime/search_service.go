package ideruntime

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

//go:embed tools/rg.exe
var embeddedRg []byte

// SearchService lists workspace files through ripgrep, run by the ProcessSupervisor.
type SearchService struct {
	supervisor *ProcessSupervisor
	root       func() string // the workspace as it is now, not as it was at start-up
	rgPath     string
	initOnce   sync.Once
	initErr    error
}

// NewSearchService creates a file search over whatever workspace root() names.
func NewSearchService(supervisor *ProcessSupervisor, root func() string) *SearchService {
	return &SearchService{supervisor: supervisor, root: root}
}

func (s *SearchService) resolveRgBinary() (string, error) {
	s.initOnce.Do(func() {
		// 1. If embedded ripgrep is available on Windows, extract to local appdata cache
		if len(embeddedRg) > 0 && runtime.GOOS == "windows" {
			cacheDir := filepath.Join(os.Getenv("LOCALAPPDATA"), "AgentGo", "bin")
			_ = os.MkdirAll(cacheDir, 0755)
			target := filepath.Join(cacheDir, "rg.exe")

			// Write if missing or size differs
			needExtract := true
			if fi, err := os.Stat(target); err == nil && fi.Size() == int64(len(embeddedRg)) {
				needExtract = false
			}

			if needExtract {
				if err := os.WriteFile(target, embeddedRg, 0755); err == nil {
					s.rgPath = target
					return
				}
			} else {
				s.rgPath = target
				return
			}
		}

		// 2. Check if on system PATH
		if p, err := exec.LookPath("rg"); err == nil {
			s.rgPath = p
			return
		}
		if p, err := exec.LookPath("rg.exe"); err == nil {
			s.rgPath = p
			return
		}

		s.initErr = errors.New("ripgrep binary (rg) not found on PATH or embedded")
	})

	return s.rgPath, s.initErr
}

// SearchFiles returns the file URIs in the workspace whose names contain pattern (like Ctrl+P).
func (s *SearchService) SearchFiles(ctx context.Context, pattern string, maxResults int) ([]string, error) {
	rg, err := s.resolveRgBinary()
	if err != nil {
		return nil, err
	}

	root := s.root()
	args := []string{"--files"}
	if pattern != "" {
		args = append(args, "--glob", "*"+pattern+"*")
	}
	args = append(args, ".")

	spec := ProcessSpec{
		ID:      fmt.Sprintf("search-files-%d", time.Now().UnixNano()),
		Kind:    KindSearch,
		Command: rg,
		Args:    args,
		Cwd:     root,
	}

	var buf bytes.Buffer
	var mu sync.Mutex

	h, err := s.supervisor.Spawn(ctx, spec)
	if err != nil {
		return nil, fmt.Errorf("spawn rg --files: %w", err)
	}

	h.OnOutput(func(data []byte) {
		mu.Lock()
		defer mu.Unlock()
		buf.Write(data)
	})

	_ = h.Wait()

	mu.Lock()
	raw := buf.String()
	mu.Unlock()

	scanner := bufio.NewScanner(strings.NewReader(raw))
	results := make([]string, 0, 50)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		results = append(results, PathToURI(filepath.Join(root, line)))
		if maxResults > 0 && len(results) >= maxResults {
			break
		}
	}
	return results, nil
}
