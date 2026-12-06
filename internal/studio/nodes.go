package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agentgo/internal/workflow"
)

// Node type names contributed to the workflow engine.
const (
	NodePreflight = "studio_preflight"
	NodeVideo     = "studio_video"
	NodeFrames    = "studio_frames"
	NodeQC        = "studio_qc"
	NodeReview    = "studio_review"
	NodeIngest    = "studio_ingest"
)

// Deps is what the nodes need from the outside. Tests replace the provider and the vision model.
type Deps struct {
	Cfg      Config
	Provider VideoProvider
	Vision   VisionAsker
	Logf     func(string, ...any)
}

func (d Deps) logf(f string, a ...any) {
	if d.Logf != nil {
		d.Logf(f, a...)
	}
}

// nodeFunc adapts a function to workflow.NodeExecutor.
type nodeFunc func(ctx context.Context, input, last string) (string, error)

func (f nodeFunc) Execute(ctx context.Context, _ workflow.Node, input, last string, _ workflow.RunContext) (string, error) {
	return f(ctx, input, last)
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// jobFor finds the finished job of a ticket on disk: the nodes after the video step rely on the disk, not on
// what the previous node returned, so they work the same after a restart.
func (d Deps) jobFor(t Ticket) (Job, error) {
	ffID, err := fileID(t.FirstFrame)
	if err != nil {
		return Job{}, fmt.Errorf("first frame: %w", err)
	}
	job, ok := d.Cfg.loadJob(t.Project, JobKey(t, ffID))
	if !ok || job.Status != "done" {
		return Job{}, fmt.Errorf("no finished clip for shot %s", t.ShotID)
	}
	return job, nil
}

// Executors builds the node executors by type name.
func (d Deps) Executors() map[string]workflow.NodeExecutor {
	return map[string]workflow.NodeExecutor{
		NodePreflight: nodeFunc(d.preflight),
		NodeVideo:     nodeFunc(d.video),
		NodeFrames:    nodeFunc(d.frames),
		NodeQC:        nodeFunc(d.qc),
		NodeReview:    nodeFunc(d.review),
		NodeIngest:    nodeFunc(d.ingest),
		NodeHalt:      nodeFunc(d.halt),
	}
}

func (d Deps) preflight(_ context.Context, input, _ string) (string, error) {
	t, err := ParseTicket(input)
	if err != nil {
		return "", err
	}
	ps := Preflight(t, d.Cfg)
	if HasErrors(ps) {
		var msgs []string
		for _, p := range ps {
			if p.Severity == "error" {
				msgs = append(msgs, p.Code+": "+p.Detail)
			}
		}
		return "", fmt.Errorf("预检未通过，未提交任何付费/额度请求: %s", strings.Join(msgs, "; "))
	}
	return toJSON(map[string]any{"ok": true, "shot_id": t.ShotID, "problems": ps}), nil
}

func (d Deps) video(ctx context.Context, input, _ string) (string, error) {
	t, err := ParseTicket(input)
	if err != nil {
		return "", err
	}
	job, err := EnsureClip(ctx, d.Cfg, d.Provider, t, d.logf)
	if err != nil {
		return "", err
	}
	return toJSON(map[string]any{"job_key": job.Key, "clip_id": job.ClipID, "clip_path": job.ClipPath,
		"duration_s": job.DurationS, "width": job.Width, "height": job.Height, "has_audio": job.HasAudio}), nil
}

func (d Deps) frames(ctx context.Context, input, _ string) (string, error) {
	t, err := ParseTicket(input)
	if err != nil {
		return "", err
	}
	job, err := d.jobFor(t)
	if err != nil {
		return "", err
	}
	dir := d.Cfg.qcDir(t.Project, job.Key)
	sheet, err := MakeContactSheet(ctx, d.Cfg.FFmpeg, job.ClipPath, dir)
	if err != nil {
		return "", err
	}
	mi, err := ProbeMedia(ctx, d.Cfg.FFmpeg, job.ClipPath)
	if err != nil {
		return "", err
	}
	f := Frames{JobKey: job.Key, ClipID: job.ClipID, ClipPath: job.ClipPath, SheetPath: sheet, Media: mi, Checks: deterministicChecks(t, mi)}
	if err := writeJSONAtomic(filepath.Join(dir, "frames.json"), f); err != nil {
		return "", err
	}
	return toJSON(f), nil
}

func (d Deps) qc(ctx context.Context, input, _ string) (string, error) {
	t, err := ParseTicket(input)
	if err != nil {
		return "", err
	}
	job, err := d.jobFor(t)
	if err != nil {
		return "", err
	}
	var f Frames
	if err := readJSON(filepath.Join(d.Cfg.qcDir(t.Project, job.Key), "frames.json"), &f); err != nil {
		return "", fmt.Errorf("frames.json missing, run studio_frames first: %w", err)
	}
	rep := RunQC(ctx, d.Cfg, d.Vision, t, f)
	if err := writeJSONAtomic(filepath.Join(d.Cfg.qcDir(t.Project, job.Key), "report.json"), rep); err != nil {
		return "", err
	}
	return toJSON(rep), nil
}

// review turns the QC report into the text a person reads at the approval step.
func (d Deps) review(_ context.Context, input, last string) (string, error) {
	t, err := ParseTicket(input)
	if err != nil {
		return "", err
	}
	job, err := d.jobFor(t)
	if err != nil {
		return "", err
	}
	var rep QCReport
	_ = json.Unmarshal([]byte(last), &rep)
	var f Frames
	_ = readJSON(filepath.Join(d.Cfg.qcDir(t.Project, job.Key), "frames.json"), &f)
	var b strings.Builder
	fmt.Fprintf(&b, "镜头 %s/%s 待审批\n", t.Project, t.ShotID)
	fmt.Fprintf(&b, "视频: %s\n联系表: %s\n", job.ClipPath, f.SheetPath)
	fmt.Fprintf(&b, "自动质检: %s", rep.Verdict)
	if rep.Verdict == "unknown" {
		b.WriteString("（未经自动质检，请看片）")
	}
	b.WriteString("\n")
	for _, c := range f.Checks {
		fmt.Fprintf(&b, "  - %s [%s] %s\n", c.Name, c.Status, c.Detail)
	}
	if rep.Notes != "" {
		fmt.Fprintf(&b, "  - 画面: %s\n", rep.Notes)
	}
	b.WriteString("嘴巴是否在开合、狗像不像参考图，自动质检看不出来，请人看。\n")
	b.WriteString("回复 approve 通过入库，或 reject:原因 退回（纯文本记为 unattributed；要记名字回 JSON：{\"decision\":\"approve\",\"by\":\"姓名\"}）。")
	return b.String(), nil
}

func (d Deps) ingest(_ context.Context, input, last string) (string, error) {
	t, err := ParseTicket(input)
	if err != nil {
		return "", err
	}
	dec, by := ParseAnswer(last)
	res, err := Ingest(d.Cfg, t, dec, by)
	if err != nil {
		return "", err
	}
	return toJSON(res), nil
}

// Register adds the studio node types to the workflow engine and returns a function that withdraws them.
// Built-in types cannot be shadowed, so a clash is reported instead of silently replacing behaviour.
func Register(d Deps) (dispose func(), err error) {
	if d.Cfg.Root == "" {
		return nil, fmt.Errorf("studio: config root is empty")
	}
	if err := os.MkdirAll(d.Cfg.Root, 0o755); err != nil {
		return nil, err
	}
	var disposers []func()
	undo := func() {
		for _, f := range disposers {
			f()
		}
	}
	for typ, e := range d.Executors() {
		f, err := workflow.RegisterNodeExecutor(typ, e)
		if err != nil {
			undo()
			return nil, err
		}
		disposers = append(disposers, f)
	}
	return undo, nil
}
