// Package subagentoverlay keeps prompts that replace an extension pack's sub-agent prompt without editing the pack.
//
// An entry says which pack prompt it grew from (Base, a Digest). It applies only while the pack still ships that
// prompt, so a newer pack version is never shadowed by a stale overlay.
package subagentoverlay

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// FileName is the overlay file inside the data directory.
const FileName = "subagent_overlay.json"

// Entry is one replaced prompt.
type Entry struct {
	Base   string `json:"base"`
	Prompt string `json:"prompt"`
}

var mu sync.Mutex

// Digest is a short fingerprint of a prompt.
func Digest(prompt string) string {
	h := sha256.Sum256([]byte(prompt))
	return hex.EncodeToString(h[:6])
}

func path(dataDir string) string { return filepath.Join(dataDir, FileName) }

// Load reads the overlay; a missing file is an empty overlay.
func Load(dataDir string) (map[string]Entry, error) {
	b, err := os.ReadFile(path(dataDir))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]Entry{}, nil
	}
	if err != nil {
		return nil, err
	}
	m := map[string]Entry{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func save(dataDir string, m map[string]Entry) error {
	b, err := json.MarshalIndent(m, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	tmp := path(dataDir) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path(dataDir))
}

// Set replaces the prompt of agentID; base is the Digest of the pack prompt it grew from.
func Set(dataDir, agentID, prompt, base string) error {
	mu.Lock()
	defer mu.Unlock()
	m, err := Load(dataDir)
	if err != nil {
		return err
	}
	m[agentID] = Entry{Base: base, Prompt: prompt}
	return save(dataDir, m)
}

// Clear drops the overlay of agentID, so the pack's own prompt runs again.
func Clear(dataDir, agentID string) error {
	mu.Lock()
	defer mu.Unlock()
	m, err := Load(dataDir)
	if err != nil {
		return err
	}
	if _, ok := m[agentID]; !ok {
		return nil
	}
	delete(m, agentID)
	return save(dataDir, m)
}

// Put makes prompt the one agentID runs. base is the Digest of the pack's own prompt; a prompt that is the pack's
// own needs no overlay, so its entry is dropped instead.
func Put(dataDir, agentID, prompt, base string) error {
	if Digest(prompt) == base {
		return Clear(dataDir, agentID)
	}
	return Set(dataDir, agentID, prompt, base)
}

// Resolve is the prompt agentID should run: the overlay's when it grew from packPrompt, else packPrompt itself.
func Resolve(overlay map[string]Entry, agentID, packPrompt string) string {
	if e, ok := overlay[agentID]; ok && e.Prompt != "" && e.Base == Digest(packPrompt) {
		return e.Prompt
	}
	return packPrompt
}
