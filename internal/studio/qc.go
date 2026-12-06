package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// FrameCheck is one deterministic (no model) finding about a clip.
type FrameCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok | warn
	Detail string `json:"detail"`
}

// Frames is what the studio_frames node hands on: the clip, its contact sheet, and the checks that need no model.
type Frames struct {
	JobKey    string       `json:"job_key"`
	ClipID    string       `json:"clip_id"`
	ClipPath  string       `json:"clip_path"`
	SheetPath string       `json:"sheet_path"`
	Media     MediaInfo    `json:"media"`
	Checks    []FrameCheck `json:"checks"`
}

// deterministicChecks compares what came back with what was asked for.
func deterministicChecks(t Ticket, mi MediaInfo) []FrameCheck {
	var cs []FrameCheck
	add := func(name string, ok bool, detail string) {
		st := "ok"
		if !ok {
			st = "warn"
		}
		cs = append(cs, FrameCheck{Name: name, Status: st, Detail: detail})
	}
	add("duration", math.Abs(mi.DurationS-float64(t.DurationS)) <= 1.5,
		fmt.Sprintf("要 %d 秒，实际 %.1f 秒", t.DurationS, mi.DurationS))
	want := ratioValue(t.Ratio)
	if mi.Width > 0 && want > 0 {
		got := float64(mi.Width) / float64(mi.Height)
		add("aspect_ratio", math.Abs(got-want)/want <= 0.03,
			fmt.Sprintf("要 %s，实际 %dx%d", t.Ratio, mi.Width, mi.Height))
	}
	cs = append(cs, FrameCheck{Name: "audio_track", Status: "ok", Detail: map[bool]string{true: "有音轨（后期丢弃，用自己的配音）", false: "无音轨"}[mi.HasAudio]})
	return cs
}

// ratioValue turns "9:16" into 0.5625; 0 when it cannot be read.
func ratioValue(r string) float64 {
	var a, b float64
	if _, err := fmt.Sscanf(r, "%f:%f", &a, &b); err != nil || b == 0 {
		return 0
	}
	return a / b
}

// qcQuestion is the fixed visual question. Its wording is part of QCVersion: change it, bump the version.
const qcQuestion = "这是一段竖屏短视频每秒抽一帧拼成的联系表（从左到右、从上到下按时间顺序）。" +
	"只输出一个JSON对象，不要任何解释：" +
	`{"has_subtitle": 任何一帧里是否有叠加的字幕或底部白字(true/false), "subtitle_text": 字幕文字或空串, ` +
	`"dog_count": 画面里最多同时出现几只狗(整数), "all_paws_on_ground": 狗是否都四脚着地没有悬空或扒在栏杆上(true/false), ` +
	`"notes": 一句话说明画面内容}`

// ParseQC pulls the JSON object out of a model reply, which may be wrapped in prose or a code fence.
func ParseQC(reply string) (QCReport, error) {
	var r QCReport
	i, j := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if i < 0 || j <= i {
		return r, fmt.Errorf("no JSON object in reply: %s", truncate(reply, 120))
	}
	if err := json.Unmarshal([]byte(reply[i:j+1]), &r); err != nil {
		return r, fmt.Errorf("reply JSON did not parse: %w", err)
	}
	return r, nil
}

// Judge turns a model report and the deterministic checks into one verdict.
//
//	has_subtitle true                      -> fail   (hard rule: no model-made subtitles)
//	wrong dog count, paws off ground, warn -> warn
//	otherwise                              -> pass
//
// Mouth movement is deliberately not judged: single-frame models cannot see it, a person must.
func Judge(t Ticket, r QCReport, checks []FrameCheck) QCReport {
	r.Version = QCVersion
	r.Verdict = "pass"
	warn := func(why string) {
		r.Verdict = "warn"
		r.Notes = strings.TrimSpace(r.Notes + " | " + why)
	}
	for _, c := range checks {
		if c.Status == "warn" {
			warn(c.Name + ": " + c.Detail)
		}
	}
	if r.PawsOnFloor != nil && !*r.PawsOnFloor {
		warn("狗可能没有四脚着地")
	}
	if t.ExpectDogs > 0 && r.DogCount != nil && *r.DogCount != t.ExpectDogs {
		warn(fmt.Sprintf("狗数量 %d，期望 %d", *r.DogCount, t.ExpectDogs))
	}
	if r.HasSubtitle != nil && *r.HasSubtitle {
		r.Verdict = "fail"
	}
	return r
}

// VisionAsker is the one capability QC needs from a model, so tests do not need a gateway.
type VisionAsker interface {
	ChatWithImage(ctx context.Context, model, question, imagePath string) (string, error)
}

// RunQC asks the vision model about the contact sheet. If the model cannot be reached or answers nonsense the
// verdict is "unknown", never "pass": the run still reaches the human, but marked as not machine-checked.
func RunQC(ctx context.Context, c Config, v VisionAsker, t Ticket, f Frames) QCReport {
	rep := QCReport{Version: QCVersion, ClipID: f.ClipID}
	reply, err := v.ChatWithImage(ctx, c.QCModel, qcQuestion, f.SheetPath)
	if err != nil {
		rep.Verdict, rep.Notes = "unknown", "视觉质检不可用: "+truncate(err.Error(), 160)
		return rep
	}
	parsed, err := ParseQC(reply)
	if err != nil {
		rep.Verdict, rep.Notes = "unknown", "视觉质检答非所问: "+truncate(err.Error(), 160)
		return rep
	}
	parsed.ClipID = f.ClipID
	return Judge(t, parsed, f.Checks)
}
