package studio

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Config is what a person may change without touching code: where things live and how long to wait.
// It is read from <root>/config.json; a missing file means defaults.
type Config struct {
	Root          string `json:"root"`
	MuseBaseURL   string `json:"muse_base_url"`
	MuseKeyFile   string `json:"muse_key_file"`
	FFmpeg        string `json:"ffmpeg"`
	SpendLedger   string `json:"spend_ledger"`
	PollSeconds   int    `json:"poll_seconds"`
	PollMillis    int    `json:"poll_millis,omitempty"` // finer than PollSeconds, for tests
	VideoTimeoutS int    `json:"video_timeout_s"`
	MaxClipS      int    `json:"max_clip_s"`
	QCModel       string `json:"qc_model"`
}

// DefaultRoot is where the studio keeps its data.
const DefaultRoot = `D:\AI短剧\studio`

// LoadConfig reads <root>/config.json over defaults. A file that exists but is broken is an error: silently
// using defaults would send money-spending requests to a place nobody chose.
func LoadConfig(root string) (Config, error) {
	if root == "" {
		root = DefaultRoot
	}
	c := Config{
		Root:          root,
		MuseBaseURL:   "http://127.0.0.1:18610",
		MuseKeyFile:   `D:\AI短剧\_candidates\muse2api\data\api_key`,
		FFmpeg:        "ffmpeg",
		SpendLedger:   `D:\AI短剧\ledger\spend.jsonl`,
		PollSeconds:   5,
		VideoTimeoutS: 600,
		MaxClipS:      10,
		QCModel:       "muse-chat",
	}
	b, err := os.ReadFile(filepath.Join(root, "config.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return c, nil
		}
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("studio config: %w", err)
	}
	if c.Root == "" {
		c.Root = root
	}
	return c, nil
}

func (c Config) projectDir(project string) string { return filepath.Join(c.Root, "projects", project) }
func (c Config) jobPath(project, key string) string {
	return filepath.Join(c.projectDir(project), "jobs", key+".json")
}
func (c Config) clipPath(project, key string) string {
	return filepath.Join(c.projectDir(project), "clips", key+".mp4")
}
func (c Config) qcDir(project, key string) string {
	return filepath.Join(c.projectDir(project), "qc", key)
}
func (c Config) assetPath(id, ext string) string { return filepath.Join(c.Root, "assets", id+ext) }

// writeFileAtomic writes to a temp file next to the target and renames, so a crash leaves the old file or the new one.
func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func writeJSONAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(b, '\n'))
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

var appendMu sync.Mutex

// appendJSONL appends one JSON object as a line. Append-only data (approvals, spend) never gets rewritten.
func appendJSONL(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	appendMu.Lock()
	defer appendMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(b, '\n'))
	return err
}

func (c Config) loadJob(project, key string) (Job, bool) {
	var j Job
	if err := readJSON(c.jobPath(project, key), &j); err != nil {
		return Job{}, false
	}
	return j, true
}

func (c Config) saveJob(project string, j Job) error {
	return writeJSONAtomic(c.jobPath(project, j.Key), j)
}

// recordSpend appends to the same ledger file the Python tools use, same fields.
func (c Config) recordSpend(channel, model string, yuan float64, note, taskID, status string) {
	if c.SpendLedger == "" {
		return
	}
	_ = appendJSONL(c.SpendLedger, map[string]any{
		"t": time.Now().Format("2006-01-02 15:04:05"), "channel": channel, "model": model,
		"yuan": yuan, "note": note, "task_id": taskID, "status": status,
	})
}
