package officedoc

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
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

// postCounter lets one paid request through and refuses any further POST, so a live run cannot bill twice.
type postCounter struct {
	posts atomic.Int32
	next  http.RoundTripper
}

func (c *postCounter) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodPost && c.posts.Add(1) > 1 {
		return nil, fmt.Errorf("a second paid request was refused by the live test")
	}
	return c.next.RoundTrip(r)
}

// TestGenerateImageLive makes ONE real picture through the real endpoint and checks the whole path: governance holds the
// call and shows the note, the picture and its note land in the workspace, and the same request again is answered
// without approval and without any request. It costs money, so it only runs on request:
//
//	OFFICEDOC_IMAGE_LIVE=1 IMAGE_LIVE_BASE=https://host/v1 IMAGE_LIVE_KEY=sk-... [IMAGE_LIVE_MODEL=dall-e-3]
//	[IMAGE_LIVE_SIZE=1024x1024] [IMAGE_LIVE_OUT=E:\tmp\imagelive] go test ./internal/officedoc -run TestGenerateImageLive -v
func TestGenerateImageLive(t *testing.T) {
	if os.Getenv("OFFICEDOC_IMAGE_LIVE") == "" {
		t.Skip("set OFFICEDOC_IMAGE_LIVE=1 (this one is paid for)")
	}
	base, key := os.Getenv("IMAGE_LIVE_BASE"), os.Getenv("IMAGE_LIVE_KEY")
	if base == "" || key == "" {
		t.Fatal("IMAGE_LIVE_BASE and IMAGE_LIVE_KEY are required")
	}
	model, size := os.Getenv("IMAGE_LIVE_MODEL"), os.Getenv("IMAGE_LIVE_SIZE")
	if model == "" {
		model = "dall-e-3"
	}
	if size == "" {
		size = "1024x1024"
	}
	root := os.Getenv("IMAGE_LIVE_OUT")
	if root == "" {
		root = t.TempDir()
	} else if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}

	counter := &postCounter{next: http.DefaultTransport}
	env := Env{
		Resolve:      jailTo(root),
		ImageTimeout: 3 * time.Minute,
		Images: &imagegen.Client{
			Endpoint: func() (string, string) { return base, key },
			Model:    func() string { return model },
			HTTP:     &http.Client{Transport: counter},
		},
	}
	ts, err := Tools(env)
	if err != nil {
		t.Fatal(err)
	}
	// The declaration the app makes for the tool (bridge/officedoc_plugin.go): file-writing, high risk (billed).
	defer governance.RegisterToolTraits(ToolGenerateImage, governance.ToolTraits{Source: Source, Mutating: true, Risk: governance.RiskHigh})()
	defer governance.RegisterApprovalAid(ToolGenerateImage, governance.ApprovalAid{
		Note:  env.ImageApprovalNote,
		Waive: func(_ context.Context, a string) (bool, string) { return env.ImageAlreadyMade(a) },
	})()
	q, err := governance.NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	mw := governance.NewGovernanceMiddleware(q, governance.Policy{WorkspaceRoot: root, Control: governance.ControlPolicyFromMode("open")})
	ctx := governance.WithCallID(governance.WithSessionID(context.Background(), "s-live"), "c-live")
	var inner tool.InvokableTool
	for _, bt := range ts {
		if info, _ := bt.Info(ctx); info.Name == ToolGenerateImage {
			inner = bt.(tool.InvokableTool)
		}
	}
	call := func(args string) (string, error) {
		return mw.InvokeWithPolicy(ctx, ToolGenerateImage, args, func(c context.Context, a string) (string, error) {
			return inner.InvokableRun(c, a)
		})
	}
	args, _ := json.Marshal(map[string]any{"prompt": "A flat illustration of a small lighthouse on a cliff at dawn, soft blue and orange colours, no text", "size": size})

	// 1. A new picture: held for approval, nothing sent.
	_, _ = call(string(args))
	pending, err := q.ListPending(ctx, nil)
	if err != nil || len(pending) != 1 {
		t.Fatalf("want one pending approval, got %d (%v)", len(pending), err)
	}
	if counter.posts.Load() != 0 {
		t.Fatal("a request was sent before approval")
	}
	prompt := pending[0].Prompt
	if i := strings.Index(prompt, "Review required."); i >= 0 { // what the app's approval card shows (Runtime.approvalReason)
		t.Logf("APPROVAL CARD TEXT:\n%s", strings.TrimSpace(prompt[i+len("Review required."):]))
	}
	for _, want := range []string{"Paid image generation", "Provider: ", "Model: " + model, "Size: " + size, "Prompt: A flat illustration"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the approval prompt lacks %q", want)
		}
	}

	// 2. What the approved call does: the one paid request.
	out, err := inner.InvokableRun(ctx, string(args))
	if err != nil {
		t.Fatalf("the real call failed: %v", err)
	}
	var first generateImageOutput
	if err := json.Unmarshal([]byte(out), &first); err != nil {
		t.Fatal(err)
	}
	t.Logf("FIRST CALL: %s", out)
	if first.Cached || counter.posts.Load() != 1 {
		t.Errorf("cached=%v, paid requests=%d", first.Cached, counter.posts.Load())
	}
	note, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(first.Note)))
	if err != nil {
		t.Fatalf("no note file: %v", err)
	}
	t.Logf("NOTE FILE %s:\n%s", first.Note, note)

	// 3. The same request again: no approval, no request.
	again, err := call(string(args))
	if err != nil {
		t.Fatalf("the repeat: %v", err)
	}
	var second generateImageOutput
	if err := json.Unmarshal([]byte(again), &second); err != nil || !second.Cached || second.Path != first.Path {
		t.Fatalf("the repeat should come from the folder: %v %s", err, again)
	}
	if n := counter.posts.Load(); n != 1 {
		t.Errorf("paid requests = %d after the repeat, want 1", n)
	}
	if left, _ := q.ListPending(ctx, nil); len(left) != 1 {
		t.Errorf("pending approvals = %d after the repeat, want the one from step 1", len(left))
	}
	t.Logf("SECOND CALL (cached, no approval, no request): %s", again)
	t.Logf("paid requests in total: %d", counter.posts.Load())
}
