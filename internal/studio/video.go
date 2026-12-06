package studio

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (c Config) pollEvery() time.Duration {
	if c.PollMillis > 0 {
		return time.Duration(c.PollMillis) * time.Millisecond
	}
	if c.PollSeconds > 0 {
		return time.Duration(c.PollSeconds) * time.Second
	}
	return 5 * time.Second
}

// maxPollErrors is how many failed polls in a row end the wait. The job stays "submitted" on disk, so a later
// run resumes it instead of paying again: a flaky connection must not cost a second clip.
const maxPollErrors = 6

// EnsureClip returns the clip for a ticket, making it only when no earlier run already has.
//
//	done on disk        -> returned as is (no provider call at all)
//	submitted on disk   -> polled again under the same provider task id (no second submit)
//	otherwise           -> submitted, the task id written to disk before the first poll
//
// The first frame is copied into assets/ under its content id, so later steps never depend on where it came from.
func EnsureClip(ctx context.Context, c Config, p VideoProvider, t Ticket, logf func(string, ...any)) (Job, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	ffID, err := fileID(t.FirstFrame)
	if err != nil {
		return Job{}, fmt.Errorf("first frame: %w", err)
	}
	asset := c.assetPath(ffID, strings.ToLower(filepath.Ext(t.FirstFrame)))
	if _, err := os.Stat(asset); err != nil {
		b, rerr := os.ReadFile(t.FirstFrame)
		if rerr != nil {
			return Job{}, rerr
		}
		if err := writeFileAtomic(asset, b); err != nil {
			return Job{}, err
		}
	}
	key := JobKey(t, ffID)
	job, found := c.loadJob(t.Project, key)
	if found && job.Status == "done" {
		if _, err := os.Stat(job.ClipPath); err == nil {
			logf("studio: job %s already done, reusing %s (no provider call)", key, job.ClipPath)
			return job, nil
		}
		logf("studio: job %s is done but its clip is gone, making it again", key)
		found = false
	}
	if !found || job.Status == "failed" || job.ProviderTaskID == "" {
		taskID, err := p.Submit(ctx, t, asset)
		if err != nil {
			return Job{}, fmt.Errorf("submit: %w", err)
		}
		job = Job{Key: key, Provider: t.Provider, Model: t.Model, ProviderTaskID: taskID, Status: "submitted",
			FirstFrameID: ffID, SubmittedAt: time.Now().Format(time.RFC3339)}
		if err := c.saveJob(t.Project, job); err != nil {
			return Job{}, fmt.Errorf("job not saved after submit (task %s is running at the provider): %w", taskID, err)
		}
		c.recordSpend(t.Provider, t.Model, 0, "studio "+t.Project+"/"+t.ShotID, taskID, "submitted")
		logf("studio: submitted job %s as provider task %s", key, taskID)
	} else {
		logf("studio: resuming job %s, provider task %s", key, job.ProviderTaskID)
	}

	deadline := time.Now().Add(time.Duration(c.VideoTimeoutS) * time.Second)
	errs := 0
	for {
		if err := ctx.Err(); err != nil {
			return Job{}, err
		}
		if time.Now().After(deadline) {
			return Job{}, fmt.Errorf("timed out after %ds waiting for task %s (job stays submitted; run again to resume)", c.VideoTimeoutS, job.ProviderTaskID)
		}
		st, err := p.Poll(ctx, job.ProviderTaskID)
		if err != nil {
			errs++
			logf("studio: poll error %d/%d: %v", errs, maxPollErrors, err)
			if errs >= maxPollErrors {
				return Job{}, fmt.Errorf("poll failed %d times in a row, last: %w (job stays submitted; run again to resume)", errs, err)
			}
		} else {
			errs = 0
			switch st.Status {
			case "succeeded":
				return finishJob(ctx, c, p, t, job, st.URL)
			case "failed":
				job.Status, job.Error = "failed", st.Error
				_ = c.saveJob(t.Project, job)
				c.recordSpend(t.Provider, t.Model, 0, "studio "+t.Project+"/"+t.ShotID+" failed: "+truncate(st.Error, 80), job.ProviderTaskID, "failed")
				return Job{}, fmt.Errorf("provider task %s failed: %s", job.ProviderTaskID, st.Error)
			}
		}
		select {
		case <-ctx.Done():
			return Job{}, ctx.Err()
		case <-time.After(c.pollEvery()):
		}
	}
}

func finishJob(ctx context.Context, c Config, p VideoProvider, t Ticket, job Job, url string) (Job, error) {
	if url == "" {
		return Job{}, fmt.Errorf("task %s succeeded but has no result url", job.ProviderTaskID)
	}
	dest := c.clipPath(t.Project, job.Key)
	if err := p.Download(ctx, url, dest); err != nil {
		return Job{}, fmt.Errorf("download: %w (job stays submitted; run again to resume)", err)
	}
	clipID, err := fileID(dest)
	if err != nil {
		return Job{}, err
	}
	job.Status, job.ClipPath, job.ClipID = "done", dest, clipID
	job.FinishedAt = time.Now().Format(time.RFC3339)
	if mi, err := ProbeMedia(ctx, c.FFmpeg, dest); err == nil {
		job.DurationS, job.Width, job.Height, job.HasAudio = mi.DurationS, mi.Width, mi.Height, mi.HasAudio
	}
	if err := c.saveJob(t.Project, job); err != nil {
		return Job{}, err
	}
	c.recordSpend(t.Provider, t.Model, 0, "studio "+t.Project+"/"+t.ShotID, job.ProviderTaskID, "done")
	return job, nil
}
