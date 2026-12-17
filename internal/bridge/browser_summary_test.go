package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"agentgo/internal/browsercontrol"
	"agentgo/internal/coderuntime"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// stubBrowserTool answers with a fixed string.
type stubBrowserTool struct {
	out string
	err error
}

func (s *stubBrowserTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "stub"}, nil
}

func (s *stubBrowserTool) InvokableRun(_ context.Context, _ string, _ ...einotool.Option) (string, error) {
	return s.out, s.err
}

// The one line each browser call leaves. It comes from the answer's own fields, never from the page text, and
// nothing the agent typed into a field appears in it.
func TestBrowserToolSummary(t *testing.T) {
	page := func(title, u string) string {
		b, _ := json.Marshal(browsercontrol.PageResult{Status: "ok", Title: title, URL: u, HTTPStatus: 200})
		return string(b)
	}
	cases := []struct {
		name      string
		args, out string
		want      string
	}{
		{name: browsercontrol.ToolOpen, out: page("Boston Celtics 2026-27 Stats", "https://www.espn.com/nba/team/stats"),
			want: "打开了「Boston Celtics 2026-27 Stats」"},
		{name: browsercontrol.ToolOpen, out: page("", "https://oa.internal:8080/login"),
			want: "打开了「oa.internal:8080」"},
		{name: browsercontrol.ToolSnapshot, out: page("登录 - OA", "https://oa.internal:8080/"),
			want: "读取了页面「登录 - OA」"},
		{name: browsercontrol.ToolSnapshot, out: `{"status":"ok","url":"about:blank"}`,
			want: "读取了当前页面"},
		{name: browsercontrol.ToolClick, args: `{"ref":3,"name":"赛季战绩"}`, out: page("战绩", "https://x.com/w"),
			want: "点击了「赛季战绩」"},
		{name: browsercontrol.ToolClick, args: `{"ref":3,"name":"提交"}`, out: `{"status":"ok","url":"https://x.com/w","effect":"no_visible_change"}`,
			want: "点击了「提交」（页面没有变化）"},
		{name: browsercontrol.ToolClick, args: `{"ref":3,"name":"提交"}`, out: `{"status":"ok","url":"https://x.com/w","effect":"page_changed"}`,
			want: "点击了「提交」"},
		{name: browsercontrol.ToolScroll, args: `{"direction":"top"}`, out: `{"status":"ok","effect":"no_visible_change"}`,
			want: "回到了页面顶部（页面没有变化）"},
		{name: browsercontrol.ToolFill, args: `{"ref":2,"name":"搜索框","text":"凯尔特人"}`, out: page("结果", "https://x.com/q"),
			want: "在「搜索框」里填了内容"},
		{name: browsercontrol.ToolPress, args: `{"key":"Enter"}`, out: page("结果", "https://x.com/q"),
			want: "按了 Enter 键"},
		{name: browsercontrol.ToolScroll, args: `{"direction":"down"}`, out: `{"status":"ok"}`,
			want: "向下滚动了一屏"},
		{name: browsercontrol.ToolScroll, args: `{"direction":"top"}`, out: `{"status":"ok"}`,
			want: "回到了页面顶部"},
		{name: browsercontrol.ToolBack, out: page("上一页", "https://x.com/a"),
			want: "回到了「上一页」"},
		{name: browsercontrol.ToolScreenshot, out: `{"status":"ok","screenshot_path":"E:\\shots\\browser-1.png"}`,
			want: "保存了页面截图"},
		{name: browsercontrol.ToolClose, out: `{"status":"ok"}`,
			want: "关闭了浏览器窗口"},
		{name: browsercontrol.ToolNetwork, out: `{"status":"ok","recorded":12,"requests":[{},{},{},{},{},{},{},{}]}`,
			want: "列出了 8 条网络请求，还有 4 条更早的"},
		{name: browsercontrol.ToolNetwork, out: `{"status":"ok","recorded":0}`,
			want: "没有看到网络请求"},
		{name: browsercontrol.ToolNetwork, out: `{"status":"ok","detail":{"id":3}}`,
			want: "查看了其中一条请求的详情"},
		{name: browsercontrol.ToolInspect, out: `{"status":"ok","what":"outline","total_chars":12400}`,
			want: "读取了页面结构，共 12400 字符"},
		{name: browsercontrol.ToolInspect, out: `{"status":"ok","what":"styles","matches":7}`,
			want: "查看了 7 个元素的样式"},
	}
	for _, c := range cases {
		if got := browserToolSummary(c.name, c.args, c.out); got != c.want {
			t.Errorf("%s summary = %q, want %q", c.name, got, c.want)
		}
	}
}

// A title longer than the line is cut, and an answer that is not the tool's shape gives no line rather than a
// wrong one. An unknown tool gives no line either.
func TestBrowserToolSummaryEdges(t *testing.T) {
	long := "一个特别长的页面标题，长得超出了摘要一行的限制，必须被截断掉才能放进那一行里面去了"
	got := browserToolSummary(browsercontrol.ToolOpen, `{}`, `{"status":"ok","title":"`+long+`","url":"https://x.com/"}`)
	want := "打开了「" + string([]rune(long)[:40]) + "…」"
	if got != want {
		t.Errorf("long title: got %q, want %q", got, want)
	}
	if s := browserToolSummary("some_other_tool", `{}`, `{"status":"ok"}`); s != "" {
		t.Errorf("unknown tool gave %q, want none", s)
	}
	if s := browserToolSummary(browsercontrol.ToolOpen, `{}`, `not json`); s != "" {
		t.Errorf("bad answer gave %q, want none", s)
	}
	if s := browserToolSummary(browsercontrol.ToolOpen, `{}`, ``); s != "" {
		t.Errorf("empty answer gave %q, want none", s)
	}
}

// The wrapper leaves the line in the call's own slot, so the middleware reads it with the result; the answer the
// model sees is unchanged, a failing call leaves no line, and a call outside the middleware (no slot) still works.
func TestSummarizingBrowserToolReportsThroughTheSlot(t *testing.T) {
	stub := &stubBrowserTool{out: `{"status":"ok","title":"战绩页","url":"https://x.com/w"}`}
	wrapped := withBrowserSummary(browsercontrol.ToolOpen, stub)
	rt, ok := wrapped.(einotool.InvokableTool)
	if !ok {
		t.Fatalf("wrapped tool is not invokable: %T", wrapped)
	}
	ctx, slot := coderuntime.WithSummarySlot(context.Background())
	out, err := rt.InvokableRun(ctx, `{}`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if out != stub.out {
		t.Errorf("answer changed: %q", out)
	}
	if s := slot.Text(); s != "打开了「战绩页」" {
		t.Errorf("slot = %q", s)
	}
	if _, err := rt.InvokableRun(context.Background(), `{}`); err != nil {
		t.Fatalf("run without slot: %v", err)
	}
	fail := &stubBrowserTool{err: errors.New("refused")}
	frt, ok := withBrowserSummary(browsercontrol.ToolOpen, fail).(einotool.InvokableTool)
	if !ok {
		t.Fatalf("failing stub not invokable")
	}
	ctx2, slot2 := coderuntime.WithSummarySlot(context.Background())
	if _, err := frt.InvokableRun(ctx2, `{}`); err == nil {
		t.Fatal("stub should have failed")
	}
	if s := slot2.Text(); s != "" {
		t.Errorf("failing call left %q", s)
	}
}

// A tool that is not invokable (only Info, never run) passes through untouched.
type infoOnlyTool struct{}

func (infoOnlyTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "info-only"}, nil
}

func TestWithBrowserSummaryLeavesNonInvokableTools(t *testing.T) {
	original := infoOnlyTool{}
	if got := withBrowserSummary(browsercontrol.ToolOpen, original); got != any(original) {
		t.Errorf("non-invokable tool was wrapped: %T", got)
	}
}
