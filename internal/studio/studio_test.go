package studio

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const goodPrompt = "参考首帧里的垂耳金黄的狗，四脚站在地面，嘴巴持续明显开合。画面里不要出现任何字幕或文字。"

func testCfg(t *testing.T) Config {
	t.Helper()
	c, err := LoadConfig(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c.SpendLedger = filepath.Join(c.Root, "spend.jsonl")
	c.PollMillis = 5
	c.VideoTimeoutS = 10
	return c
}

func writeFrame(t *testing.T, dir, name string, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestJobKeyUsesContentNotPath(t *testing.T) {
	dir := t.TempDir()
	a := writeFrame(t, dir, "a.jpg", "same bytes")
	b := writeFrame(t, dir, "b.jpg", "same bytes")
	ta := Ticket{Project: "p", ShotID: "s1", FirstFrame: a, Prompt: goodPrompt, DurationS: 10, Ratio: "9:16", Provider: "muse", Model: "muse-video"}
	tb := ta
	tb.FirstFrame = b
	ida, _ := fileID(a)
	idb, _ := fileID(b)
	if JobKey(ta, ida) != JobKey(tb, idb) {
		t.Fatal("same content under a different path must give the same key")
	}
	tc := ta
	tc.Prompt += "多一句"
	if JobKey(ta, ida) == JobKey(tc, ida) {
		t.Fatal("a different prompt must change the key")
	}
	td := ta
	td.DurationS = 5
	if JobKey(ta, ida) == JobKey(td, ida) {
		t.Fatal("a different duration must change the key")
	}
}

func TestPreflight(t *testing.T) {
	c := testCfg(t)
	frame := writeFrame(t, t.TempDir(), "f.jpg", "x")
	ok := Ticket{Project: "p", ShotID: "s1", FirstFrame: frame, Prompt: goodPrompt, DurationS: 10}
	if ps := Preflight(ok, c); HasErrors(ps) {
		t.Fatalf("a good ticket must pass: %+v", ps)
	}
	cases := []struct {
		name string
		mut  func(*Ticket)
		code string
	}{
		{"no subtitle rule", func(x *Ticket) { x.Prompt = "狗在说话" }, "no_subtitle_rule_missing"},
		{"too long", func(x *Ticket) { x.DurationS = 30 }, "duration_out_of_range"},
		{"no frame", func(x *Ticket) { x.FirstFrame = filepath.Join(t.TempDir(), "nope.jpg") }, "first_frame_unreadable"},
		{"empty prompt", func(x *Ticket) { x.Prompt = "" }, "prompt_empty"},
	}
	for _, tc := range cases {
		x := ok
		tc.mut(&x)
		found := false
		for _, p := range Preflight(x, c) {
			if p.Code == tc.code && p.Severity == "error" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: expected error %s", tc.name, tc.code)
		}
	}
	// negation is judged inside the clause: a prohibition does not flag, a bare description does
	neg := ok
	neg.Prompt = goodPrompt + "禁止狗探头扒栏。"
	for _, p := range Preflight(neg, c) {
		if p.Code == "hang_pose_risk" {
			t.Errorf("negated hang word must not be flagged: %+v", p)
		}
	}
	pos := ok
	pos.Prompt = goodPrompt + "战神探头看镜头。"
	has := false
	for _, p := range Preflight(pos, c) {
		has = has || p.Code == "hang_pose_risk"
	}
	if !has {
		t.Error("a bare hang word must be flagged as a warning")
	}
	q := ok
	q.Prompt = goodPrompt + "他说“我是大黄蜂”。"
	has = false
	for _, p := range Preflight(q, c) {
		has = has || p.Code == "dialogue_in_quotes"
	}
	if !has {
		t.Error("quoted dialogue must be flagged")
	}
}

func TestParseMediaInfo(t *testing.T) {
	out := `Input #0, mov,mp4, from 'r.mp4':
  Duration: 00:00:10.00, start: 0.000000, bitrate: 10688 kb/s
  Stream #0:0[0x1](und): Video: h264 (High) (avc1 / 0x31637661), yuv420p(progressive), 720x1280, 10565 kb/s, 24 fps, 24 tbr
  Stream #0:1[0x2](und): Audio: aac (LC) (mp4a / 0x6134706D), 24000 Hz, mono, fltp, 100 kb/s (default)`
	mi, err := parseMediaInfo(out)
	if err != nil {
		t.Fatal(err)
	}
	if mi.DurationS != 10 || mi.Width != 720 || mi.Height != 1280 || !mi.HasAudio {
		t.Fatalf("got %+v", mi)
	}
	if _, err := parseMediaInfo("garbage"); err == nil {
		t.Fatal("output without a duration must be an error")
	}
	args := strings.Join(contactSheetArgs("c.mp4", "s.jpg"), " ")
	if !strings.Contains(args, "tile=5x2") || !strings.HasSuffix(args, "s.jpg") {
		t.Fatalf("contact sheet args: %s", args)
	}
}

func TestChecksAndJudge(t *testing.T) {
	tk := Ticket{DurationS: 10, Ratio: "9:16", ExpectDogs: 1}
	good := deterministicChecks(tk, MediaInfo{DurationS: 10, Width: 720, Height: 1280, HasAudio: true})
	for _, c := range good {
		if c.Status != "ok" {
			t.Fatalf("unexpected warn: %+v", c)
		}
	}
	// the square 896x1024 clip seen from muse must warn on ratio
	sq := deterministicChecks(tk, MediaInfo{DurationS: 5, Width: 896, Height: 1024})
	warns := 0
	for _, c := range sq {
		if c.Status == "warn" {
			warns++
		}
	}
	if warns != 2 {
		t.Fatalf("duration and ratio should both warn, got %d: %+v", warns, sq)
	}
	r, err := ParseQC("好的：\n```json\n{\"has_subtitle\": true, \"subtitle_text\":\"我是大黄蜂\", \"dog_count\": 1, \"all_paws_on_ground\": true}\n```")
	if err != nil {
		t.Fatal(err)
	}
	if got := Judge(tk, r, good); got.Verdict != "fail" {
		t.Fatalf("subtitle must fail, got %s", got.Verdict)
	}
	f, tr := false, true
	two := 2
	r2 := QCReport{HasSubtitle: &f, DogCount: &two, PawsOnFloor: &tr}
	if got := Judge(tk, r2, good); got.Verdict != "warn" {
		t.Fatalf("wrong dog count must warn, got %s", got.Verdict)
	}
	one := 1
	r3 := QCReport{HasSubtitle: &f, DogCount: &one, PawsOnFloor: &tr}
	if got := Judge(tk, r3, good); got.Verdict != "pass" {
		t.Fatalf("clean report must pass, got %s", got.Verdict)
	}
	if _, err := ParseQC("没有 json"); err == nil {
		t.Fatal("reply without JSON must be an error")
	}
}

type fakeVision struct {
	reply string
	err   error
}

func (f fakeVision) ChatWithImage(context.Context, string, string, string) (string, error) {
	return f.reply, f.err
}

func TestRunQCUnknownWhenModelFails(t *testing.T) {
	c := testCfg(t)
	rep := RunQC(context.Background(), c, fakeVision{err: errors.New("gateway down")}, Ticket{}, Frames{ClipID: "x"})
	if rep.Verdict != "unknown" {
		t.Fatalf("an unreachable model must give unknown, not pass: %+v", rep)
	}
	rep = RunQC(context.Background(), c, fakeVision{reply: "我不知道"}, Ticket{}, Frames{ClipID: "x"})
	if rep.Verdict != "unknown" {
		t.Fatalf("a reply without JSON must give unknown: %+v", rep)
	}
}

func TestParseDecisionFailsClosed(t *testing.T) {
	cases := map[string]bool{
		"approve": true, "Approve，看着行": true, "通过": true,
		"reject:嘴没动": false, "退回 字幕": false, "": false, "再看看": false, "not approve": false,
	}
	for in, want := range cases {
		if got := ParseDecision(in).Approve; got != want {
			t.Errorf("%q: approve=%v want %v", in, got, want)
		}
	}
	if r := ParseDecision("reject:嘴没动").Reason; r != "嘴没动" {
		t.Errorf("reason = %q", r)
	}
}

func TestParseAnswerRecordsWhoOrAdmitsItDoesNot(t *testing.T) {
	d, by := ParseAnswer(`{"decision":"approve","by":"wgk"}`)
	if !d.Approve || by != "wgk" {
		t.Errorf("json approve: %+v by %q", d, by)
	}
	d, by = ParseAnswer(`{"decision":"reject","by":"wgk","reason":"嘴没动"}`)
	if d.Approve || d.Reason != "嘴没动" || by != "wgk" {
		t.Errorf("json reject: %+v by %q", d, by)
	}
	d, by = ParseAnswer("approve")
	if !d.Approve || by != Unattributed {
		t.Errorf("plain approve must be unattributed: %+v by %q", d, by)
	}
	if d, by = ParseAnswer(`{"decision":"approve"}`); !d.Approve || by != Unattributed {
		t.Errorf("json without a name must be unattributed: %+v by %q", d, by)
	}
	if d, _ = ParseAnswer(`{"decision":"maybe","by":"wgk"}`); d.Approve {
		t.Error("an unclear decision must reject even when a name is given")
	}
}

// fakeProvider counts submits so the tests can prove nothing is paid for twice.
type fakeProvider struct {
	submits   atomic.Int32
	polls     atomic.Int32
	failPolls int32 // the first N polls return an error
	clip      string
	lastTask  string
}

func (f *fakeProvider) Submit(_ context.Context, _ Ticket, _ string) (string, error) {
	n := f.submits.Add(1)
	f.lastTask = "task-" + string(rune('0'+n))
	return f.lastTask, nil
}

func (f *fakeProvider) Poll(_ context.Context, id string) (VideoStatus, error) {
	n := f.polls.Add(1)
	if n <= f.failPolls {
		return VideoStatus{}, errors.New("connection reset")
	}
	if n < f.failPolls+3 {
		return VideoStatus{Status: "running"}, nil
	}
	return VideoStatus{Status: "succeeded", URL: "fake://" + id}, nil
}

func (f *fakeProvider) Download(_ context.Context, _, dest string) error {
	b, err := os.ReadFile(f.clip)
	if err != nil {
		return err
	}
	return writeFileAtomic(dest, b)
}

func newTicket(t *testing.T) Ticket {
	t.Helper()
	return Ticket{Project: "p", ShotID: "s01", FirstFrame: writeFrame(t, t.TempDir(), "w2.jpg", "frame-bytes"),
		Prompt: goodPrompt, DurationS: 10, Ratio: "9:16", Provider: "muse", Model: "muse-video"}
}

func fakeClip(t *testing.T) string {
	return writeFrame(t, t.TempDir(), "fake.mp4", "not really a video")
}

func TestEnsureClipIsIdempotent(t *testing.T) {
	c := testCfg(t)
	c.FFmpeg = "ffmpeg-does-not-exist" // probe failure must not break the run
	p := &fakeProvider{clip: fakeClip(t)}
	tk := newTicket(t)
	j1, err := EnsureClip(context.Background(), c, p, tk, nil)
	if err != nil {
		t.Fatal(err)
	}
	if j1.Status != "done" || j1.ClipID == "" {
		t.Fatalf("job: %+v", j1)
	}
	j2, err := EnsureClip(context.Background(), c, p, tk, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.submits.Load() != 1 {
		t.Fatalf("second run must not submit again, submits=%d", p.submits.Load())
	}
	if j2.ClipID != j1.ClipID {
		t.Fatal("same clip expected")
	}
	// the ledger has exactly one "submitted" line
	b, _ := os.ReadFile(c.SpendLedger)
	if n := strings.Count(string(b), `"status":"submitted"`); n != 1 {
		t.Fatalf("ledger submitted lines = %d\n%s", n, b)
	}
}

func TestEnsureClipResumesSubmittedJob(t *testing.T) {
	c := testCfg(t)
	c.FFmpeg = "ffmpeg-does-not-exist"
	p := &fakeProvider{clip: fakeClip(t)}
	tk := newTicket(t)
	ffID, _ := fileID(tk.FirstFrame)
	key := JobKey(tk, ffID)
	// a previous process submitted and died before the clip arrived
	if err := c.saveJob(tk.Project, Job{Key: key, Provider: "muse", Model: "muse-video", ProviderTaskID: "task-from-before", Status: "submitted", FirstFrameID: ffID}); err != nil {
		t.Fatal(err)
	}
	j, err := EnsureClip(context.Background(), c, p, tk, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.submits.Load() != 0 {
		t.Fatalf("a submitted job must be resumed, not resubmitted (submits=%d)", p.submits.Load())
	}
	if j.ProviderTaskID != "task-from-before" || j.Status != "done" {
		t.Fatalf("job: %+v", j)
	}
}

func TestEnsureClipSurvivesFlakyPolls(t *testing.T) {
	c := testCfg(t)
	c.FFmpeg = "ffmpeg-does-not-exist"
	p := &fakeProvider{clip: fakeClip(t), failPolls: 3}
	if _, err := EnsureClip(context.Background(), c, p, newTicket(t), nil); err != nil {
		t.Fatalf("3 transient poll errors must be survived: %v", err)
	}
	p2 := &fakeProvider{clip: fakeClip(t), failPolls: 100}
	tk := newTicket(t)
	tk.Prompt += "（第二个镜头，换一个键）"
	if _, err := EnsureClip(context.Background(), c, p2, tk, nil); err == nil {
		t.Fatal("endless poll errors must end the wait")
	}
	ffID, _ := fileID(tk.FirstFrame)
	if j, ok := c.loadJob(tk.Project, JobKey(tk, ffID)); !ok || j.Status != "submitted" {
		t.Fatalf("after giving up the job must stay submitted so it can resume: %+v", j)
	}
	if p2.submits.Load() != 1 {
		t.Fatalf("submits=%d", p2.submits.Load())
	}
}

func TestIngestIsIdempotentAndRejectLeavesManifestAlone(t *testing.T) {
	c := testCfg(t)
	c.FFmpeg = "ffmpeg-does-not-exist"
	p := &fakeProvider{clip: fakeClip(t)}
	tk := newTicket(t)
	if _, err := EnsureClip(context.Background(), c, p, tk, nil); err != nil {
		t.Fatal(err)
	}
	res, err := Ingest(c, tk, Decision{Reason: "嘴没动"}, "human")
	if err != nil || res["decision"] != "reject" {
		t.Fatalf("%v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(c.projectDir(tk.Project), "manifest.json")); err == nil {
		t.Fatal("a rejection must not create or change the manifest")
	}
	res, err = Ingest(c, tk, Decision{Approve: true}, "human")
	if err != nil || res["status"] != "ingested" {
		t.Fatalf("%v %v", res, err)
	}
	res, err = Ingest(c, tk, Decision{Approve: true}, "human")
	if err != nil || res["status"] != "unchanged" {
		t.Fatalf("second approval of the same clip must be a no-op: %v %v", res, err)
	}
	b, _ := os.ReadFile(filepath.Join(c.projectDir(tk.Project), "approvals.jsonl"))
	if n := strings.Count(string(b), "\n"); n != 3 {
		t.Fatalf("approvals are append-only, expected 3 lines, got %d", n)
	}
}
