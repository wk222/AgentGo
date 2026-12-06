package extpack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	RegistryFileName         = "registry.json"
	DefaultPublicRegistryURL = "https://raw.githubusercontent.com/wk222/agentgo-extensions/main/registry.json"
	DefaultPublicRepoURL     = "https://github.com/wk222/agentgo-extensions"
)

// RegistryEntry describes an installable pack in an extension catalog (registry.json).
type RegistryEntry struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Version      string   `json:"version,omitempty"`
	Description  string   `json:"description,omitempty"`
	Path         string   `json:"path,omitempty"`
	Category     string   `json:"category,omitempty"`
	Icon         string   `json:"icon,omitempty"`
	Author       string   `json:"author,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Installed    bool     `json:"installed"`
	Enabled      bool     `json:"enabled"`
}

// RegistryCatalog is the loaded marketplace index enriched with local install states.
type RegistryCatalog struct {
	Source     string          `json:"source"`
	RepoSource string          `json:"repo_source"`
	UpdatedAt  string          `json:"updated_at,omitempty"`
	Entries    []RegistryEntry `json:"entries"`
}

type rawRegistryDoc struct {
	SchemaVersion int             `json:"schema_version,omitempty"`
	UpdatedAt     string          `json:"updated_at,omitempty"`
	RepoURL       string          `json:"repo_url,omitempty"`
	Extensions    []RegistryEntry `json:"extensions"`
}

// DiscoverDefaultRegistrySource probes common sibling/repo locations for a local agentgo-extensions catalog.
func DiscoverDefaultRegistrySource() string {
	var bases []string
	if wd, err := os.Getwd(); err == nil && wd != "" {
		bases = append(bases, wd)
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		bases = append(bases, filepath.Dir(exe))
	}

	seen := map[string]bool{}
	var candidates []string
	for _, b := range bases {
		cur := filepath.Clean(b)
		for i := 0; i < 4; i++ {
			cand := filepath.Join(cur, "agentgo-extensions")
			if !seen[cand] {
				seen[cand] = true
				candidates = append(candidates, cand)
			}
			candSibling := filepath.Join(filepath.Dir(cur), "agentgo-extensions")
			if !seen[candSibling] {
				seen[candSibling] = true
				candidates = append(candidates, candSibling)
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}
	for _, dir := range candidates {
		if fi, err := os.Stat(filepath.Join(dir, RegistryFileName)); err == nil && !fi.IsDir() {
			return dir
		}
	}
	return DefaultPublicRegistryURL
}

// LoadRegistry reads registry.json from a local path or HTTP(S) URL and annotates each
// entry with local Installed / Enabled status.
func (s *Store) LoadRegistry(ctx context.Context, source string) (RegistryCatalog, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		source = DiscoverDefaultRegistrySource()
	}
	if source == "" {
		return RegistryCatalog{Entries: []RegistryEntry{}}, nil
	}

	var raw []byte
	var err error
	var repoSource string

	low := strings.ToLower(source)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
		raw, err = fetchRegistryURL(ctx, source)
		repoSource = strings.TrimSuffix(source, "/"+RegistryFileName)
	} else {
		regFile := source
		if fi, stErr := os.Stat(source); stErr == nil && fi.IsDir() {
			regFile = filepath.Join(source, RegistryFileName)
			repoSource = source
		} else {
			repoSource = filepath.Dir(source)
		}
		raw, err = os.ReadFile(regFile)
	}
	if err != nil {
		return RegistryCatalog{}, fmt.Errorf("读取扩展市场清单失败: %w", err)
	}

	var doc rawRegistryDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return RegistryCatalog{}, fmt.Errorf("解析扩展市场清单失败: %w", err)
	}
	if doc.RepoURL != "" && strings.HasPrefix(low, "http") {
		repoSource = doc.RepoURL
	} else if strings.HasPrefix(low, "https://raw.githubusercontent.com/wk222/agentgo-extensions/") {
		repoSource = DefaultPublicRepoURL
	}

	installedMap := map[string]InstalledExtension{}
	if list, listErr := s.List(); listErr == nil {
		for _, item := range list {
			installedMap[item.ID] = item
		}
	}

	entries := make([]RegistryEntry, 0, len(doc.Extensions))
	for _, e := range doc.Extensions {
		if cur, ok := installedMap[e.ID]; ok {
			e.Installed = true
			e.Enabled = cur.Enabled
		}
		entries = append(entries, e)
	}
	return RegistryCatalog{
		Source:     source,
		RepoSource: repoSource,
		UpdatedAt:  doc.UpdatedAt,
		Entries:    entries,
	}, nil
}

func fetchRegistryURL(ctx context.Context, url string) ([]byte, error) {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errors.New(resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}
