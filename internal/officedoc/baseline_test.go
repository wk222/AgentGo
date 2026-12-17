package officedoc

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/tool"

	"agentgo/internal/officedoc/render"
)

// The M0 baseline of the PPT toolchain: three fixed briefs (text only, pictures
// and a free-form page, charts and a table), a scoring sheet and the last
// accepted measurement. See testdata/baselines/scoring.json for the checks.
//
//	OFFICEDOC_UPDATE_BASELINES=1 go test -run TestPptxBaselines ./internal/officedoc   accept the current result
//	OFFICEDOC_RENDER_LIVE=1 go test -run TestPptxBaselines ./internal/officedoc        also render with WPS/PowerPoint

const baselineDir = "testdata/baselines"

type baselineSheet struct {
	Version int             `json:"version"`
	About   string          `json:"about"`
	Decks   []baselineDeck  `json:"decks"`
	Checks  []baselineCheck `json:"checks"`
}

type baselineDeck struct {
	ID     string `json:"id"`
	Scene  string `json:"scene"`
	Brief  string `json:"brief"`
	Expect struct {
		SlidesMin     int     `json:"slides_min"`
		SlidesMax     int     `json:"slides_max"`
		PicturesMin   int     `json:"pictures_min"`
		ChartsMin     int     `json:"charts_min"`
		NotesMinRatio float64 `json:"notes_min_ratio"`
	} `json:"expect"`
}

type baselineCheck struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Weight     int    `json:"weight"`
	Automation string `json:"automation"`
	Pass       string `json:"pass"`
}

// checkResult.Pass is nil when the check was not measured (needs a renderer, a vision model or a person).
type checkResult struct {
	Pass   *bool  `json:"pass"`
	Detail string `json:"detail,omitempty"`
}

type deckResult struct {
	Slides         int                    `json:"slides"`
	CreateWarnings int                    `json:"create_warnings"`
	InspectWarn    int                    `json:"inspect_warn"`
	InspectInfo    int                    `json:"inspect_info"`
	AutoScore      float64                `json:"auto_score"`
	Checks         map[string]checkResult `json:"checks"`
	Manual         map[string]*float64    `json:"manual"`
	// Playback says whether a real presentation program was seen playing the transitions and the reveal steps of the deck:
	// null until somebody did, and true only with an evidence file in testdata/baselines/evidence.
	Playback map[string]*bool `json:"playback"`
}

type deckRun struct {
	spec    baselineDeck
	brief   map[string]any
	created createPptxOutput
	data    []byte
	inspect inspectPptxOutput
	render  *renderPptxOutput
	root    string
	quality *qDeck
}

func loadSheet(t *testing.T) baselineSheet {
	t.Helper()
	var s baselineSheet
	if err := json.Unmarshal(mustRead(t, filepath.Join(baselineDir, "scoring.json")), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func boolPtr(b bool) *bool { return &b }

// bodySlides are the slides between the cover and the closing slide.
func (r *deckRun) bodySlides() []pptxSlideInfo {
	items := r.inspect.Items
	if len(items) < 2 {
		return nil
	}
	if s, _ := r.brief["closing"].(string); s != "" {
		return items[1 : len(items)-1]
	}
	return items[1:]
}

var genericTitles = map[string]bool{"概述": true, "总结": true, "其他": true, "目录": true, "背景": true, "简介": true}

var autoChecks = map[string]func(r *deckRun) (bool, string){
	"package_valid": func(r *deckRun) (bool, string) {
		_, issues := packageIssues(r.data)
		return len(issues) == 0, strings.Join(firstN(issues, 3), "; ")
	},
	"generator_clean": func(r *deckRun) (bool, string) {
		return len(r.created.Warnings) == 0, strings.Join(firstN(r.created.Warnings, 3), "; ")
	},
	"inspect_no_warn": func(r *deckRun) (bool, string) {
		var msgs []string
		for _, is := range r.inspect.Issues {
			if is.Level == "warn" {
				msgs = append(msgs, fmt.Sprintf("slide %d: %s", is.Slide, is.Message))
			}
		}
		return len(msgs) == 0, strings.Join(firstN(msgs, 3), "; ")
	},
	"inspect_info_budget": func(r *deckRun) (bool, string) {
		var msgs []string
		for _, is := range r.inspect.Issues {
			if is.Level == "info" {
				msgs = append(msgs, fmt.Sprintf("slide %d: %s", is.Slide, is.Message))
			}
		}
		return len(msgs) <= 2, fmt.Sprintf("%d info: %s", len(msgs), strings.Join(firstN(msgs, 3), "; "))
	},
	"slide_count": func(r *deckRun) (bool, string) {
		n := r.inspect.Slides
		return n >= r.spec.Expect.SlidesMin && n <= r.spec.Expect.SlidesMax, fmt.Sprintf("%d slides", n)
	},
	"title_quality": func(r *deckRun) (bool, string) {
		seen := map[string]bool{}
		var bad []string
		for i, s := range r.bodySlides() {
			if s.Layout == "Title Slide" { // a section divider
				continue
			}
			n := len([]rune(s.Title))
			switch {
			case n < 10 || n > 40:
				bad = append(bad, fmt.Sprintf("slide %d title has %d characters", i+2, n))
			case genericTitles[strings.TrimSpace(s.Title)]:
				bad = append(bad, fmt.Sprintf("slide %d title %q says nothing", i+2, s.Title))
			case seen[s.Title]:
				bad = append(bad, fmt.Sprintf("slide %d repeats a title", i+2))
			}
			seen[s.Title] = true
		}
		return len(bad) == 0, strings.Join(firstN(bad, 3), "; ")
	},
	"points_per_slide": func(r *deckRun) (bool, string) {
		var bad []string
		for i, s := range r.bodySlides() {
			bullets := 0
			for _, sh := range s.Styles {
				for _, p := range sh.Paras {
					if p.Bullet {
						bullets++
					}
				}
			}
			if bullets > 8 {
				bad = append(bad, fmt.Sprintf("slide %d has %d bullet paragraphs", i+2, bullets))
			}
		}
		return len(bad) == 0, strings.Join(firstN(bad, 3), "; ")
	},
	"min_font": func(r *deckRun) (bool, string) {
		var bad []string
		for _, s := range r.inspect.Items {
			for _, sh := range s.Styles {
				if sh.Name == "Footer" || sh.Name == "Slide Number" {
					continue
				}
				for _, p := range sh.Paras {
					for _, run := range p.Runs {
						if run.SizePt > 0 && run.SizePt < 12 {
							bad = append(bad, fmt.Sprintf("slide %d %s %.1f pt", s.N, sh.Name, run.SizePt))
						}
					}
				}
			}
		}
		return len(bad) == 0, strings.Join(firstN(dedupe(bad), 3), "; ")
	},
	"notes_coverage": func(r *deckRun) (bool, string) {
		body := r.bodySlides()
		with := 0
		for _, s := range body {
			if strings.TrimSpace(s.Notes) != "" {
				with++
			}
		}
		ratio := float64(with) / math.Max(1, float64(len(body)))
		return ratio >= r.spec.Expect.NotesMinRatio, fmt.Sprintf("%d of %d content slides have notes", with, len(body))
	},
	"content_present": func(r *deckRun) (bool, string) {
		pics, charts := 0, 0
		for _, s := range r.inspect.Items {
			pics += s.Pictures
			charts += len(s.Charts)
		}
		ok := pics >= r.spec.Expect.PicturesMin && charts >= r.spec.Expect.ChartsMin
		return ok, fmt.Sprintf("%d pictures (need %d), %d charts (need %d)", pics, r.spec.Expect.PicturesMin, charts, r.spec.Expect.ChartsMin)
	},
	"data_fidelity":    dataFidelity,
	"transition_valid": transitionValid,
	"render_all_pages": func(r *deckRun) (bool, string) {
		return r.render != nil && len(r.render.Pages) == r.inspect.Slides, fmt.Sprintf("%d pages of %d", len(r.render.Pages), r.inspect.Slides)
	},
}

func firstN(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func dedupe(s []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range s {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// transitionValid checks the transitions of the package and that every page the brief gave a transition has one.
func transitionValid(r *deckRun) (bool, string) {
	parts, _ := packageIssues(r.data)
	if issues := transitionIssues(parts); len(issues) > 0 {
		return false, strings.Join(firstN(issues, 3), "; ")
	}
	asked, steps := 0, 0
	slides, _ := r.brief["slides"].([]any)
	for _, raw := range slides {
		sl, _ := raw.(map[string]any)
		if name, _ := sl["transition"].(string); name != "" && name != "none" {
			asked++
		}
		if by, _ := sl["reveal"].(string); by == "by_click" {
			bullets, _ := sl["bullets"].([]any)
			steps += len(bullets)
		}
	}
	got, found := 0, 0
	for name, body := range parts {
		if strings.HasPrefix(name, "ppt/slides/slide") {
			if strings.Contains(body, "<p:transition") {
				got++
			}
			found += strings.Count(body, `nodeType="clickEffect"`)
		}
	}
	return got >= asked && found >= steps, fmt.Sprintf("%d pages ask for a transition, %d have one; %d reveal steps asked, %d found", asked, got, steps, found)
}

// dataFidelity reads the charts and table headers back and compares them with the brief.
func dataFidelity(r *deckRun) (bool, string) {
	var charts []pptxChartInfo
	var heads [][]string
	for _, s := range r.inspect.Items {
		charts = append(charts, s.Charts...)
		for _, tb := range s.Tables {
			heads = append(heads, tb.Head)
		}
	}
	slides, _ := r.brief["slides"].([]any)
	ci, hi, checked := 0, 0, 0
	for _, raw := range slides {
		sl, _ := raw.(map[string]any)
		switch sl["layout"] {
		case "chart":
			want := sl["chart"].(map[string]any)
			if ci >= len(charts) {
				return false, "fewer charts than the brief asks for"
			}
			got := charts[ci]
			ci++
			checked++
			if msg := compareChart(want, got); msg != "" {
				return false, fmt.Sprintf("chart %d: %s", ci, msg)
			}
		case "table":
			if hi >= len(heads) {
				return false, "fewer tables than the brief asks for"
			}
			cols := toStrings(sl["columns"])
			if strings.Join(cols, "|") != strings.Join(heads[hi], "|") {
				return false, fmt.Sprintf("table header %v != %v", heads[hi], cols)
			}
			// A long table is split over slides, each with the same header.
			for hi < len(heads) && strings.Join(heads[hi], "|") == strings.Join(cols, "|") {
				hi++
			}
			checked++
		}
	}
	if checked == 0 {
		return true, "n/a"
	}
	return true, fmt.Sprintf("%d charts/tables match", checked)
}

func compareChart(want map[string]any, got pptxChartInfo) string {
	cats := toStrings(want["categories"])
	if strings.Join(cats, "|") != strings.Join(got.Categories, "|") {
		return fmt.Sprintf("categories %v != %v", got.Categories, cats)
	}
	series, _ := want["series"].([]any)
	if len(series) != len(got.Series) {
		return fmt.Sprintf("%d series != %d", len(got.Series), len(series))
	}
	for i, raw := range series {
		ser := raw.(map[string]any)
		vals, _ := ser["values"].([]any)
		if len(vals) != len(got.Series[i].Values) {
			return fmt.Sprintf("series %d has %d values, want %d", i+1, len(got.Series[i].Values), len(vals))
		}
		for j, v := range vals {
			g, err := strconv.ParseFloat(got.Series[i].Values[j], 64)
			if err != nil || math.Abs(g-v.(float64)) > 1e-9 {
				return fmt.Sprintf("series %d value %d is %s, want %v", i+1, j+1, got.Series[i].Values[j], v)
			}
		}
	}
	return ""
}

func toStrings(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, x := range list {
		out = append(out, fmt.Sprint(x))
	}
	return out
}

// buildRun generates the deck from its brief in a scratch workspace and reads it back.
func buildRun(t *testing.T, spec baselineDeck, live bool) *deckRun {
	t.Helper()
	root := t.TempDir()
	if err := copyDir(filepath.Join(baselineDir, "assets"), filepath.Join(root, "assets")); err != nil {
		t.Fatal(err)
	}
	env := Env{Resolve: jailTo(root)}
	if live {
		m := &render.Manager{Dir: func() string { return filepath.Join(root, ".agentgo", "render") }, Backends: render.DefaultBackends()}
		if m.Available() {
			env.Render, env.RenderTimeout = m, 3*time.Minute
		}
	}
	ts, err := Tools(env)
	if err != nil {
		t.Fatal(err)
	}
	r := &deckRun{spec: spec}
	if err := json.Unmarshal(mustRead(t, filepath.Join(baselineDir, filepath.FromSlash(spec.Brief))), &r.brief); err != nil {
		t.Fatal(err)
	}
	return buildRunFrom(t, r, root, ts, env)
}

func buildRunFrom(t *testing.T, r *deckRun, root string, ts []tool.BaseTool, env Env) *deckRun {
	t.Helper()
	spec := r.spec
	r.root = root
	raw, err := run(t, ToolCreatePptx, ts, r.brief)
	if err != nil {
		t.Fatalf("%s: %v", spec.ID, err)
	}
	if err := json.Unmarshal([]byte(raw), &r.created); err != nil {
		t.Fatal(err)
	}
	r.data = mustRead(t, filepath.Join(root, filepath.FromSlash(r.brief["relative_path"].(string))))
	r.inspect = inspectDeck(t, ts, r.brief["relative_path"].(string))
	if env.Render != nil {
		raw, err := run(t, ToolRenderPptx, ts, map[string]any{"relative_path": r.brief["relative_path"]})
		if err != nil {
			t.Fatalf("%s: render: %v", spec.ID, err)
		}
		r.render = &renderPptxOutput{}
		if err := json.Unmarshal([]byte(raw), r.render); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func inspectDeck(t *testing.T, ts []tool.BaseTool, rel string) inspectPptxOutput {
	t.Helper()
	raw, err := run(t, ToolInspectPptx, ts, map[string]any{"relative_path": rel, "styles": true})
	if err != nil {
		t.Fatal(err)
	}
	var out inspectPptxOutput
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func copyDir(from, to string) error {
	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(from, e.Name()))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(to, e.Name()), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func scoreRun(sheet baselineSheet, r *deckRun) deckResult {
	res := deckResult{Slides: r.inspect.Slides, CreateWarnings: len(r.created.Warnings), Checks: map[string]checkResult{}, Manual: map[string]*float64{}, Playback: map[string]*bool{"transition": nil, "reveal": nil}}
	for _, is := range r.inspect.Issues {
		switch is.Level {
		case "warn":
			res.InspectWarn++
		case "info":
			res.InspectInfo++
		}
	}
	passed, total := 0, 0
	for _, c := range sheet.Checks {
		switch c.Automation {
		case "auto":
			ok, detail := autoChecks[c.ID](r)
			res.Checks[c.ID] = checkResult{Pass: boolPtr(ok), Detail: detail}
			total += c.Weight
			if ok {
				passed += c.Weight
			}
		case "auto_when_render_available":
			if r.render == nil {
				res.Checks[c.ID] = checkResult{Detail: "not measured: no renderer asked for or available"}
				continue
			}
			ok, detail := autoChecks[c.ID](r)
			res.Checks[c.ID] = checkResult{Pass: boolPtr(ok), Detail: detail}
		default:
			res.Checks[c.ID] = checkResult{Detail: "not measured: " + c.Automation}
			res.Manual[c.ID] = nil
		}
	}
	res.AutoScore = math.Round(float64(passed)*1000/float64(total)) / 10
	return res
}

func TestPptxBaselines(t *testing.T) {
	sheet := loadSheet(t)
	update := os.Getenv("OFFICEDOC_UPDATE_BASELINES") != ""
	live := os.Getenv("OFFICEDOC_RENDER_LIVE") != ""

	// Every automatic check of the sheet has code, and no code lacks a check.
	known := map[string]bool{}
	weights := 0
	for _, c := range sheet.Checks {
		known[c.ID] = true
		weights += c.Weight
		if _, ok := autoChecks[c.ID]; (c.Automation == "auto" || c.Automation == "auto_when_render_available") != ok {
			t.Errorf("check %s: automation %q does not match the code", c.ID, c.Automation)
		}
	}
	for id := range autoChecks {
		if !known[id] {
			t.Errorf("code for check %s is not in scoring.json", id)
		}
	}
	if weights != 100 {
		t.Errorf("weights add up to %d, want 100", weights)
	}

	if update {
		writeBaselineAssets(t)
	}
	results := map[string]deckResult{}
	for _, spec := range sheet.Decks {
		r := buildRun(t, spec, live)
		results[spec.ID] = scoreRun(sheet, r)
		if update {
			if err := os.MkdirAll(filepath.Join(baselineDir, "decks"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(baselineDir, "decks", spec.ID+".pptx"), r.data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if update {
		keepPlayback(t, results)
		b, _ := json.MarshalIndent(results, "", "  ")
		if err := os.WriteFile(filepath.Join(baselineDir, "baseline.json"), append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, id := range sortedKeys(results) {
			t.Logf("%s: %d slides, auto_score %.1f, %d create warnings, %d warn, %d info", id, results[id].Slides, results[id].AutoScore, results[id].CreateWarnings, results[id].InspectWarn, results[id].InspectInfo)
		}
		return
	}

	var accepted map[string]deckResult
	if err := json.Unmarshal(mustRead(t, filepath.Join(baselineDir, "baseline.json")), &accepted); err != nil {
		t.Fatal(err)
	}
	for _, spec := range sheet.Decks {
		want, got := accepted[spec.ID], results[spec.ID]
		if got.AutoScore < want.AutoScore {
			t.Errorf("%s: auto_score fell from %.1f to %.1f", spec.ID, want.AutoScore, got.AutoScore)
		}
		for id, w := range want.Checks {
			g := got.Checks[id]
			if w.Pass != nil && *w.Pass && (g.Pass == nil || !*g.Pass) && (live || sheetAutomation(sheet, id) == "auto") {
				t.Errorf("%s: check %s passed in the baseline and fails now: %s", spec.ID, id, g.Detail)
			}
		}
		if got.Slides != want.Slides {
			t.Errorf("%s: %d slides, the baseline has %d", spec.ID, got.Slides, want.Slides)
		}
	}
}

// The checks must be able to fail: a deliberately bad deck loses exactly the checks it breaks.
func TestPptxBaselineChecksCanFail(t *testing.T) {
	root := t.TempDir()
	env := Env{Resolve: jailTo(root)}
	ts, err := Tools(env)
	if err != nil {
		t.Fatal(err)
	}
	ten := []string{"一", "二", "三", "四", "五", "六", "七", "八", "九", "十"}
	r := &deckRun{
		spec: baselineDeck{ID: "bad"},
		brief: map[string]any{
			"relative_path": "bad.pptx", "title": "坏样稿", "closing": "结束",
			"slides": []any{
				map[string]any{"layout": "bullets", "title": "概述", "bullets": ten},
				map[string]any{"layout": "bullets", "title": "概述", "bullets": ten[:2]},
			},
		},
	}
	r.spec.Expect.SlidesMin, r.spec.Expect.SlidesMax, r.spec.Expect.PicturesMin, r.spec.Expect.NotesMinRatio = 8, 9, 2, 0.8
	r = buildRunFrom(t, r, root, ts, env)
	res := scoreRun(loadSheet(t), r)
	for _, id := range []string{"title_quality", "points_per_slide", "notes_coverage", "content_present", "slide_count"} {
		if c := res.Checks[id]; c.Pass == nil || *c.Pass {
			t.Errorf("check %s should fail on the bad deck: %+v", id, c)
		}
	}
	for _, id := range []string{"package_valid", "min_font"} {
		if c := res.Checks[id]; c.Pass == nil || !*c.Pass {
			t.Errorf("check %s should still pass on the bad deck: %+v", id, c)
		}
	}
	if res.AutoScore >= 100 {
		t.Errorf("auto_score %.1f for a bad deck", res.AutoScore)
	}

	want := map[string]any{"categories": []any{"a", "b"}, "series": []any{map[string]any{"values": []any{1.0, 2.0}}}}
	got := pptxChartInfo{Categories: []string{"a", "b"}, Series: []pptxChartSeries{{Values: []string{"1", "3"}}}}
	if compareChart(want, got) == "" {
		t.Error("compareChart accepted a changed value")
	}
}

// The checks that need a picture of the slides or a person are in the sheet with their weight and have no result yet:
// null, not a made-up pass.
func TestPptxBaselineKeepsTheVisualChecksUnmeasured(t *testing.T) {
	sheet := loadSheet(t)
	var accepted map[string]deckResult
	if err := json.Unmarshal(mustRead(t, filepath.Join(baselineDir, "baseline.json")), &accepted); err != nil {
		t.Fatal(err)
	}
	autoWeight := 0
	for _, c := range sheet.Checks {
		switch c.Automation {
		case "auto":
			autoWeight += c.Weight
		case "semi", "manual":
			for id, res := range accepted {
				if got, ok := res.Checks[c.ID]; !ok || got.Pass != nil {
					t.Errorf("%s: check %s should be listed and unmeasured, got %+v", id, c.ID, got)
				}
				if v, ok := res.Manual[c.ID]; !ok || v != nil {
					t.Errorf("%s: manual score of %s should be null, got %v", id, c.ID, v)
				}
			}
		}
	}
	if autoWeight != 80 { // 60 of the first sheet (transition_valid's five points came out of five others) and 20 of M4's four visual checks
		t.Errorf("the automatic checks weigh %d, the sheet says 80", autoWeight)
	}
	for _, id := range []string{"image_text_relevance", "narrative_arc"} {
		if sheetAutomation(sheet, id) != "semi" {
			t.Errorf("%s should be a semi check", id)
		}
	}
}

// keepPlayback carries the playback verdicts of the accepted baseline over to a regenerated one: regenerating the
// numbers must not wipe out what a person watched.
func keepPlayback(t *testing.T, results map[string]deckResult) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(baselineDir, "baseline.json"))
	if err != nil {
		return
	}
	var old map[string]deckResult
	if json.Unmarshal(raw, &old) != nil {
		return
	}
	for id, res := range results {
		for kind, v := range old[id].Playback {
			if _, known := res.Playback[kind]; known {
				res.Playback[kind] = v
			}
		}
	}
}

// A playback verdict is only true when the evidence of the run is kept next to the baseline.
func TestPptxBaselinePlaybackNeedsEvidence(t *testing.T) {
	var accepted map[string]deckResult
	if err := json.Unmarshal(mustRead(t, filepath.Join(baselineDir, "baseline.json")), &accepted); err != nil {
		t.Fatal(err)
	}
	for id, res := range accepted {
		if len(res.Playback) == 0 {
			t.Errorf("%s: no playback entry: the field is null until measured, not absent", id)
		}
		for kind, v := range res.Playback {
			if v == nil {
				continue
			}
			ev := filepath.Join(baselineDir, "evidence", id+"-"+kind+".txt")
			if st, err := os.Stat(ev); err != nil || st.Size() == 0 {
				t.Errorf("%s: playback %s is %v but %s is missing", id, kind, *v, ev)
			}
		}
	}
}

// The deck files kept next to the briefs are what the baseline was measured on.
func TestPptxBaselineSamplesMatchTheMeasurement(t *testing.T) {
	sheet := loadSheet(t)
	var accepted map[string]deckResult
	if err := json.Unmarshal(mustRead(t, filepath.Join(baselineDir, "baseline.json")), &accepted); err != nil {
		t.Fatal(err)
	}
	for _, spec := range sheet.Decks {
		root := t.TempDir()
		data := mustRead(t, filepath.Join(baselineDir, "decks", spec.ID+".pptx"))
		if err := os.MkdirAll(filepath.Join(root, "decks"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "decks", spec.ID+".pptx"), data, 0o644); err != nil {
			t.Fatal(err)
		}
		ts, err := Tools(Env{Resolve: jailTo(root)})
		if err != nil {
			t.Fatal(err)
		}
		in := inspectDeck(t, ts, "decks/"+spec.ID+".pptx")
		warn, info := 0, 0
		for _, is := range in.Issues {
			if is.Level == "warn" {
				warn++
			} else if is.Level == "info" {
				info++
			}
		}
		want := accepted[spec.ID]
		if in.Slides != want.Slides || warn != want.InspectWarn || info != want.InspectInfo {
			t.Errorf("%s: sample has %d slides, %d warn, %d info; baseline.json says %d, %d, %d (regenerate with OFFICEDOC_UPDATE_BASELINES=1)",
				spec.ID, in.Slides, warn, info, want.Slides, want.InspectWarn, want.InspectInfo)
		}
		if _, issues := packageIssues(data); len(issues) > 0 {
			t.Errorf("%s: %v", spec.ID, issues)
		}
	}
}

func sheetAutomation(s baselineSheet, id string) string {
	for _, c := range s.Checks {
		if c.ID == id {
			return c.Automation
		}
	}
	return ""
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// writeBaselineAssets draws the two pictures the mixed brief uses.
func writeBaselineAssets(t *testing.T) {
	t.Helper()
	dir := filepath.Join(baselineDir, "assets")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name string, img image.Image) {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	fill := func(img *image.RGBA, r image.Rectangle, c color.RGBA) {
		draw.Draw(img, r, &image.Uniform{c}, image.Point{}, draw.Src)
	}

	arch := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	fill(arch, arch.Bounds(), color.RGBA{245, 248, 252, 255})
	layers := []color.RGBA{{0, 112, 192, 255}, {0, 150, 136, 255}, {255, 143, 0, 255}}
	for i, c := range layers {
		y := 90 + i*190
		fill(arch, image.Rect(120, y, 1160, y+150), c)
		for k := 0; k < 3; k++ {
			x := 170 + k*330
			fill(arch, image.Rect(x, y+30, x+280, y+120), color.RGBA{255, 255, 255, 255})
		}
	}
	write("arch.png", arch)

	site := image.NewRGBA(image.Rect(0, 0, 960, 720))
	for y := 0; y < 720; y++ {
		for x := 0; x < 960; x++ {
			site.Set(x, y, color.RGBA{uint8(40 + y/8), uint8(90 + x/12), uint8(60 + (x+y)/20), 255})
		}
	}
	for i := 0; i < 5; i++ {
		x := 120 + i*160
		fill(site, image.Rect(x, 360-i*40, x+40, 640), color.RGBA{250, 250, 250, 255})
	}
	write("site.png", site)
}
