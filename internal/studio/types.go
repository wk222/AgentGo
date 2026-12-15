// Package studio is the short-drama production line on top of the workflow engine.
//
// It contributes workflow node types (studio_*), keeps its data on disk under one root directory, and talks to
// video providers through a small interface. Everything a node needs after a restart is derivable from the
// ticket (the workflow input) plus the files on disk: the workflow engine only restores the original input and
// the last output across a checkpoint, not the shared Vars map.
//
// Design: docs/GO短剧生产线_系统设计_2026-11-29.md in the AI短剧 workspace.
package studio

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// Version stamps derived data so a change in what the key means invalidates old entries.
const (
	SpecVersion = 2 // 2: muse gets pixel sizes (see museSize); clips made with a bare "9:16" came out 896x1024
	QCVersion   = 1
)

// Ticket is one shot's work order: the workflow input. It is small on purpose, big things live on disk.
type Ticket struct {
	Project    string `json:"project"`
	ShotID     string `json:"shot_id"`
	FirstFrame string `json:"first_frame"` // path to the first-frame image (source data)
	Prompt     string `json:"prompt"`
	DurationS  int    `json:"duration_s"`
	Ratio      string `json:"ratio,omitempty"`    // default 9:16
	Provider   string `json:"provider,omitempty"` // default muse
	Model      string `json:"model,omitempty"`    // default muse-video
	ExpectDogs int    `json:"expect_dogs,omitempty"`
}

// ParseTicket reads a ticket from a node's input and fills defaults. It rejects what cannot be a shot early.
func ParseTicket(s string) (Ticket, error) {
	var t Ticket
	if err := json.Unmarshal([]byte(strings.TrimSpace(s)), &t); err != nil {
		return t, fmt.Errorf("studio: ticket is not JSON: %w", err)
	}
	if t.Project == "" {
		t.Project = "default"
	}
	if t.ShotID == "" {
		return t, fmt.Errorf("studio: ticket has no shot_id")
	}
	if t.Ratio == "" {
		t.Ratio = "9:16"
	}
	if t.Provider == "" {
		t.Provider = "muse"
	}
	if t.Model == "" {
		t.Model = "muse-video"
	}
	return t, nil
}

// fileID is the content identity of a file: first 16 hex chars of its sha256.
func fileID(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return bytesID(b), nil
}

func bytesID(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:16]
}

// JobKey is the idempotency key of a video request. Same key means same request: the clip already made is reused
// and nothing is submitted again. The first frame enters by content, never by path.
func JobKey(t Ticket, firstFrameID string) string {
	raw := fmt.Sprintf("v%d|%s|%s|%s|%s|%d|%s", SpecVersion, t.Provider, t.Model, t.Prompt, firstFrameID, t.DurationS, t.Ratio)
	return bytesID([]byte(raw))
}

// Job is the persisted state of one provider task, written before polling starts so a restart can resume it.
type Job struct {
	Key            string  `json:"key"`
	Provider       string  `json:"provider"`
	Model          string  `json:"model"`
	ProviderTaskID string  `json:"provider_task_id"`
	Status         string  `json:"status"` // submitted | done | failed
	Error          string  `json:"error,omitempty"`
	FirstFrameID   string  `json:"first_frame_id"`
	ClipPath       string  `json:"clip_path,omitempty"`
	ClipID         string  `json:"clip_id,omitempty"`
	DurationS      float64 `json:"duration_s,omitempty"`
	Width          int     `json:"width,omitempty"`
	Height         int     `json:"height,omitempty"`
	HasAudio       bool    `json:"has_audio,omitempty"`
	SubmittedAt    string  `json:"submitted_at,omitempty"`
	FinishedAt     string  `json:"finished_at,omitempty"`
}

// Problem is one preflight finding. Severity "error" stops the run before anything is spent.
type Problem struct {
	Code     string `json:"code"`
	Severity string `json:"severity"` // error | warning
	Detail   string `json:"detail"`
}

// QCReport is the visual check of a clip. Verdict is pass | warn | fail | unknown.
type QCReport struct {
	Version     int    `json:"version"`
	ClipID      string `json:"clip_id"`
	Verdict     string `json:"verdict"`
	HasSubtitle *bool  `json:"has_subtitle,omitempty"`
	SubtitleTxt string `json:"subtitle_text,omitempty"`
	DogCount    *int   `json:"dog_count,omitempty"`
	PawsOnFloor *bool  `json:"all_paws_on_ground,omitempty"`
	Notes       string `json:"notes,omitempty"`
}
