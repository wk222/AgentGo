package studio

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Decision is a human's answer to the review prompt.
type Decision struct {
	Approve bool
	Reason  string
}

// ParseDecision reads the reply to the review prompt. It fails closed: only a clear "approve" approves, an
// unclear answer is a rejection that says so, because a wrong approval puts a bad clip into the library.
func ParseDecision(reply string) Decision {
	s := strings.TrimSpace(reply)
	low := strings.ToLower(s)
	for _, w := range []string{"reject", "退回", "不通过", "拒绝", "no"} {
		if strings.HasPrefix(low, w) {
			return Decision{Reason: strings.TrimSpace(strings.TrimLeft(s[len(w):], ":： "))}
		}
	}
	for _, w := range []string{"approve", "通过", "同意", "yes", "ok"} {
		if strings.HasPrefix(low, w) {
			return Decision{Approve: true, Reason: strings.TrimSpace(strings.TrimLeft(s[len(w):], ":： "))}
		}
	}
	return Decision{Reason: "unclear answer, treated as reject: " + truncate(s, 80)}
}

// Unattributed is recorded when an answer does not say who gave it. It is not "human": a plain-text reply typed
// by a script or an assistant must not look like a person's sign-off in the approval log.
const Unattributed = "unattributed"

// ParseAnswer reads a reply that may carry who gave it. Two forms are accepted:
//
//	{"decision":"approve|reject","by":"name","reason":"..."}   a UI or a person with a name
//	approve | reject:reason                                     plain text, recorded as Unattributed
//
// Anything unclear is a rejection (see ParseDecision).
func ParseAnswer(reply string) (Decision, string) {
	s := strings.TrimSpace(reply)
	if strings.HasPrefix(s, "{") {
		var a struct {
			Decision string `json:"decision"`
			By       string `json:"by"`
			Reason   string `json:"reason"`
		}
		if err := json.Unmarshal([]byte(s), &a); err == nil {
			d := ParseDecision(a.Decision)
			if strings.TrimSpace(a.Reason) != "" {
				d.Reason = strings.TrimSpace(a.Reason)
			}
			by := strings.TrimSpace(a.By)
			if by == "" {
				by = Unattributed
			}
			return d, by
		}
	}
	return ParseDecision(s), Unattributed
}

// Approval is one line of approvals.jsonl, the human data that cannot be recomputed.
type Approval struct {
	T        string `json:"t"`
	Project  string `json:"project"`
	ShotID   string `json:"shot_id"`
	ClipID   string `json:"clip_id"`
	JobKey   string `json:"job_key"`
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
	By       string `json:"by"`
}

// ManifestShot is a shot's accepted clip in the project manifest.
type ManifestShot struct {
	JobKey     string `json:"job_key"`
	ClipID     string `json:"clip_id"`
	LibraryRel string `json:"library"`
	ApprovedAt string `json:"approved_at"`
}

// Manifest indexes what the project has accepted. It is rewritten atomically, never edited in place.
type Manifest struct {
	Project string                  `json:"project"`
	Shots   map[string]ManifestShot `json:"shots"`
}

var manifestMu sync.Mutex

// Ingest records the decision and, on approval, puts the clip in the library and the manifest.
// It is idempotent: ingesting the same clip for the same shot again changes nothing.
func Ingest(c Config, t Ticket, d Decision, by string) (map[string]any, error) {
	ffID, err := fileID(t.FirstFrame)
	if err != nil {
		// the first frame may have moved after the run started; fall back to the stored asset by scanning jobs is
		// not worth it, a missing source is reported instead of guessed
		return nil, fmt.Errorf("first frame: %w", err)
	}
	key := JobKey(t, ffID)
	job, ok := c.loadJob(t.Project, key)
	if !ok || job.Status != "done" {
		return nil, fmt.Errorf("no finished clip for shot %s (job %s)", t.ShotID, key)
	}
	dir := c.projectDir(t.Project)
	decision := "reject"
	if d.Approve {
		decision = "approve"
	}
	if err := appendJSONL(filepath.Join(dir, "approvals.jsonl"), Approval{
		T: time.Now().Format(time.RFC3339), Project: t.Project, ShotID: t.ShotID,
		ClipID: job.ClipID, JobKey: key, Decision: decision, Reason: d.Reason, By: by,
	}); err != nil {
		return nil, err
	}
	res := map[string]any{"shot_id": t.ShotID, "decision": decision, "clip_id": job.ClipID, "reason": d.Reason}
	if !d.Approve {
		return res, nil
	}

	manifestMu.Lock()
	defer manifestMu.Unlock()
	mpath := filepath.Join(dir, "manifest.json")
	m := Manifest{Project: t.Project, Shots: map[string]ManifestShot{}}
	_ = readJSON(mpath, &m)
	if m.Shots == nil {
		m.Shots = map[string]ManifestShot{}
	}
	if cur, ok := m.Shots[t.ShotID]; ok && cur.ClipID == job.ClipID {
		res["status"] = "unchanged"
		res["library"] = cur.LibraryRel
		return res, nil
	}
	rel := filepath.Join("library", t.ShotID+"__"+job.ClipID+".mp4")
	data, err := os.ReadFile(job.ClipPath)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(dir, rel), data); err != nil {
		return nil, err
	}
	m.Shots[t.ShotID] = ManifestShot{JobKey: key, ClipID: job.ClipID, LibraryRel: rel, ApprovedAt: time.Now().Format(time.RFC3339)}
	if err := writeJSONAtomic(mpath, m); err != nil {
		return nil, err
	}
	res["status"] = "ingested"
	res["library"] = rel
	return res, nil
}
