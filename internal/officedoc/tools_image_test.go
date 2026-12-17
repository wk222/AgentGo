package officedoc

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/tool"

	"agentgo/internal/governance"
	"agentgo/internal/officedoc/imagegen"
)

// imageFixture is a workspace with the tools wired to a fake images endpoint that counts what reaches it.
type imageFixture struct {
	root    string
	env     Env
	ts      []tool.BaseTool
	hits    atomic.Int32
	prompts []string
}

func newImageFixture(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) *imageFixture {
	t.Helper()
	f := &imageFixture{root: t.TempDir()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		var body struct{ Prompt string }
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		f.prompts = append(f.prompts, body.Prompt)
		if handler != nil {
			handler(w, r)
			return
		}
		img := image.NewRGBA(image.Rect(0, 0, 32, 18))
		img.Pix[0], img.Pix[3] = byte(len(f.prompts)), 255 // each answer is a different picture
		var b bytes.Buffer
		_ = png.Encode(&b, img)
		out, _ := json.Marshal(map[string]any{"data": []map[string]any{{"b64_json": base64.StdEncoding.EncodeToString(b.Bytes()), "revised_prompt": "revised: " + body.Prompt}}})
		_, _ = w.Write(out)
	}))
	t.Cleanup(srv.Close)
	f.env = Env{
		Resolve: jailTo(f.root),
		Images: &imagegen.Client{
			Endpoint: func() (string, string) { return srv.URL + "/v1", "sk-test" },
			Model:    func() string { return "dall-e-3" },
		},
	}
	ts, err := Tools(f.env)
	if err != nil {
		t.Fatal(err)
	}
	f.ts = ts
	return f
}

func (f *imageFixture) generate(t *testing.T, args map[string]any) generateImageOutput {
	t.Helper()
	raw, err := run(t, ToolGenerateImage, f.ts, args)
	if err != nil {
		t.Fatal(err)
	}
	var out generateImageOutput
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestGenerateImageSavesThePictureAndAsksOnlyOnce(t *testing.T) {
	f := newImageFixture(t, nil)
	first := f.generate(t, map[string]any{"prompt": "A quiet harbour at dawn, no text", "size": "1024x1024"})
	if first.Cached || first.Width != 32 || first.Height != 18 || first.Model != "dall-e-3" || !strings.HasPrefix(first.Provider, "127.0.0.1") {
		t.Errorf("first call = %+v", first)
	}
	if !strings.HasPrefix(first.Path, "assets/") || !strings.HasSuffix(first.Path, "-a-quiet-harbour-at-dawn.png") {
		t.Errorf("path = %q", first.Path)
	}
	if st, err := os.Stat(filepath.Join(f.root, filepath.FromSlash(first.Path))); err != nil || st.Size() == 0 {
		t.Fatalf("the picture is not in the workspace: %v", err)
	}
	var note imagegen.Meta
	raw, err := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(first.Note)))
	if err != nil {
		t.Fatalf("no note file: %v", err)
	}
	if err := json.Unmarshal(raw, &note); err != nil {
		t.Fatal(err)
	}
	if note.Source != "generated" || note.Model != "dall-e-3" || note.Size != "1024x1024" || note.Prompt != "A quiet harbour at dawn, no text" ||
		note.RevisedPrompt != "revised: A quiet harbour at dawn, no text" || note.File != filepath.Base(first.Path) {
		t.Errorf("note = %+v", note)
	}
	if !strings.Contains(first.Next, "AI-generated") || !strings.Contains(first.Next, "image") {
		t.Errorf("next = %q", first.Next)
	}

	again := f.generate(t, map[string]any{"prompt": "  A quiet harbour at dawn, no text ", "size": "1024X1024"})
	if !again.Cached || again.Path != first.Path || f.hits.Load() != 1 {
		t.Errorf("same prompt, model and size: cached=%v path=%q hits=%d", again.Cached, again.Path, f.hits.Load())
	}
	if !strings.Contains(again.Next, "nothing was sent or paid") {
		t.Errorf("next = %q", again.Next)
	}

	other := f.generate(t, map[string]any{"prompt": "A quiet harbour at dawn, no text", "size": "1792x1024"})
	if other.Cached || other.Path == first.Path || f.hits.Load() != 2 {
		t.Errorf("another size must be asked for again: cached=%v hits=%d", other.Cached, f.hits.Load())
	}
}

func TestGenerateImageUsesTheConfiguredDefaultSize(t *testing.T) {
	f := newImageFixture(t, nil)
	f.generate(t, map[string]any{"prompt": "x"})
	f.env.ImageSize = func() string { return "1024x1792" }
	ts, _ := Tools(f.env)
	f.ts = ts
	out := f.generate(t, map[string]any{"prompt": "x"})
	if out.Cached {
		t.Error("a new default size is a new request")
	}
	raw, _ := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(out.Note)))
	if !strings.Contains(string(raw), `"size": "1024x1792"`) {
		t.Errorf("note = %s", raw)
	}
	first, _ := os.ReadDir(filepath.Join(f.root, "assets"))
	if len(first) != 4 { // two pictures, two notes
		t.Errorf("assets holds %d files", len(first))
	}
}

func TestGenerateImageRefusalsSendNothingAndWriteNothing(t *testing.T) {
	f := newImageFixture(t, nil)
	for name, args := range map[string]map[string]any{
		"empty prompt":    {"prompt": "  "},
		"size not a size": {"prompt": "x", "size": "big"},
		"size with units": {"prompt": "x", "size": "1024px"},
		"prompt too long": {"prompt": strings.Repeat("长", maxImagePromptRunes+1)},
	} {
		if _, err := run(t, ToolGenerateImage, f.ts, args); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	off, _ := Tools(Env{Resolve: jailTo(f.root)})
	if _, err := run(t, ToolGenerateImage, off, map[string]any{"prompt": "x"}); err == nil || !strings.Contains(err.Error(), "AGENTGO_IMAGE_GEN") {
		t.Errorf("a switched-off tool must say how to turn it on: %v", err)
	}
	if f.hits.Load() != 0 {
		t.Errorf("%d requests were sent", f.hits.Load())
	}
	if _, err := os.Stat(filepath.Join(f.root, "assets")); err == nil {
		t.Error("an assets folder was created for nothing")
	}
}

func TestGenerateImageEndpointErrorsReachTheModelAndLeaveNoFile(t *testing.T) {
	f := newImageFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"You exceeded your current quota","code":"insufficient_quota"}}`))
	})
	_, err := run(t, ToolGenerateImage, f.ts, map[string]any{"prompt": "x"})
	if err == nil || !strings.Contains(err.Error(), "HTTP 429") || !strings.Contains(err.Error(), "insufficient_quota") {
		t.Fatalf("err = %v", err)
	}
	if f.hits.Load() != 1 {
		t.Errorf("hits = %d: no retry", f.hits.Load())
	}
	if entries, _ := os.ReadDir(filepath.Join(f.root, "assets")); len(entries) != 0 {
		t.Errorf("a failed call left %d files", len(entries))
	}
}

func TestGenerateImageGivesUpAtItsTimeLimit(t *testing.T) {
	f := newImageFixture(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	})
	f.env.ImageTimeout = 100 * time.Millisecond
	f.ts, _ = Tools(f.env)
	start := time.Now()
	_, err := run(t, ToolGenerateImage, f.ts, map[string]any{"prompt": "x"})
	if err == nil || !strings.Contains(err.Error(), "deadline") {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("the call ignored its time limit")
	}
}

func TestImageApprovalNoteNamesWhoIsPaidAndCutsTheLongPrompt(t *testing.T) {
	f := newImageFixture(t, nil)
	prompt := strings.Repeat("甲", approvalPromptRunes) + strings.Repeat("乙", 120)
	args, _ := json.Marshal(map[string]any{"prompt": prompt, "size": "1024x1024"})
	note := f.env.ImageApprovalNote(string(args))
	for _, want := range []string{"Paid image generation", "Provider: 127.0.0.1", "Model: dall-e-3", "Size: 1024x1024",
		strings.Repeat("甲", approvalPromptRunes), "(120 more characters)"} {
		if !strings.Contains(note, want) {
			t.Errorf("the note lacks %q:\n%s", want, note)
		}
	}
	if strings.Contains(note, "乙") {
		t.Error("the note shows more of the prompt than it should")
	}

	short := f.env.ImageApprovalNote(`{"prompt":"a cat"}`)
	if !strings.Contains(short, "Prompt: a cat") || strings.Contains(short, "more characters") || !strings.Contains(short, "Size: 1792x1024") {
		t.Errorf("a short prompt with the default size: %s", short)
	}
	for _, bad := range []string{`not json`, `{"prompt":""}`, `{"prompt":"x","size":"huge"}`} {
		if n := f.env.ImageApprovalNote(bad); n != "" {
			t.Errorf("%s: a call that cannot run gets no note, got %q", bad, n)
		}
	}
}

func TestImageAlreadyMadeIsTrueOnlyForTheSameRequest(t *testing.T) {
	f := newImageFixture(t, nil)
	args := `{"prompt":"a lighthouse","size":"1792x1024"}`
	if made, _ := f.env.ImageAlreadyMade(args); made {
		t.Fatal("nothing was made yet")
	}
	f.generate(t, map[string]any{"prompt": "a lighthouse", "size": "1792x1024"})
	made, why := f.env.ImageAlreadyMade(args)
	if !made || !strings.Contains(why, "assets/") {
		t.Errorf("made=%v why=%q", made, why)
	}
	for _, other := range []string{`{"prompt":"a lighthouse","size":"1024x1024"}`, `{"prompt":"a lighthouse at night","size":"1792x1024"}`, `{bad`} {
		if made, _ := f.env.ImageAlreadyMade(other); made {
			t.Errorf("%s: must still be asked about", other)
		}
	}
	if err := os.RemoveAll(filepath.Join(f.root, "assets")); err != nil {
		t.Fatal(err)
	}
	if made, _ := f.env.ImageAlreadyMade(args); made {
		t.Error("a deleted picture is not made any more")
	}
}

// The whole path a call takes in the app: governance holds a new picture for approval, shows the person the note, and
// lets the same request through without asking once the picture exists.
func TestGovernanceAsksForANewPictureAndNotForAnExistingOne(t *testing.T) {
	// Declared as the app declares it (bridge.officedocSpec): a billed, file-writing tool. HIGH is what keeps open mode asking.
	defer governance.RegisterToolTraits(ToolGenerateImage, governance.ToolTraits{Source: Source, Mutating: true, Risk: governance.RiskHigh})()
	for _, mode := range []string{"strict", "balanced", "open"} {
		t.Run(mode, func(t *testing.T) { askForANewPictureNotAnExistingOne(t, mode) })
	}
}

func askForANewPictureNotAnExistingOne(t *testing.T, mode string) {
	f := newImageFixture(t, nil)
	defer governance.RegisterApprovalAid(ToolGenerateImage, governance.ApprovalAid{
		Note:  f.env.ImageApprovalNote,
		Waive: func(_ context.Context, a string) (bool, string) { return f.env.ImageAlreadyMade(a) },
	})()
	q, err := governance.NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	mw := governance.NewGovernanceMiddleware(q, governance.Policy{WorkspaceRoot: f.root, Control: governance.ControlPolicyFromMode(mode)})
	ctx := governance.WithCallID(governance.WithSessionID(context.Background(), "s-img"), "c-img")
	var inner tool.InvokableTool
	for _, bt := range f.ts {
		if info, _ := bt.Info(ctx); info.Name == ToolGenerateImage {
			inner = bt.(tool.InvokableTool)
		}
	}
	call := func(args string) (string, error) {
		return mw.InvokeWithPolicy(ctx, ToolGenerateImage, args, func(c context.Context, a string) (string, error) {
			return inner.InvokableRun(c, a)
		})
	}

	args := `{"prompt":"a lighthouse","size":"1024x1024"}`
	_, _ = call(args)
	if f.hits.Load() != 0 {
		t.Fatal("a new picture was requested before anybody approved it")
	}
	pending, err := q.ListPending(ctx, nil)
	if err != nil || len(pending) != 1 {
		t.Fatalf("want one pending approval: %v %d", err, len(pending))
	}
	for _, want := range []string{"Provider: 127.0.0.1", "Model: dall-e-3", "Size: 1024x1024", "Prompt: a lighthouse"} {
		if !strings.Contains(pending[0].Prompt, want) {
			t.Errorf("the approval prompt lacks %q:\n%s", want, pending[0].Prompt)
		}
	}

	f.generate(t, map[string]any{"prompt": "a lighthouse", "size": "1024x1024"}) // what the approved call would have done
	out, err := call(args)
	if err != nil {
		t.Fatal(err)
	}
	var got generateImageOutput
	if err := json.Unmarshal([]byte(out), &got); err != nil || !got.Cached {
		t.Fatalf("the repeated call should be answered from the folder: %v %s", err, out)
	}
	if f.hits.Load() != 1 {
		t.Errorf("hits = %d, want 1: the repeat sent nothing", f.hits.Load())
	}
	if after, _ := q.ListPending(ctx, nil); len(after) != 1 {
		t.Errorf("the repeat must not raise a second approval, pending = %d", len(after))
	}
}
