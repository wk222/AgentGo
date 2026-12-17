package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"agentgo/internal/browsercontrol"
	"agentgo/internal/coderuntime"

	einotool "github.com/cloudwego/eino/components/tool"
)

// The browser tools tell the person watching what the agent did out there, the same one-line way the reading
// tools do ("打开了「球队战绩」"). The summary is made from the numbers and names the tool's answer already
// carries, not parsed out of the page text, and never includes what the agent typed into a field.

// withBrowserSummary wraps a browser tool so that, on a successful call, it leaves a one-line summary for the
// tool-event middleware's slot in the call's context. Tools that are not invokable, and answers that do not
// decode, pass through unchanged with no summary, the same as the reading tools' failures.
func withBrowserSummary(name string, t einotool.BaseTool) einotool.BaseTool {
	it, ok := t.(einotool.InvokableTool)
	if !ok {
		return t
	}
	return &summarizingBrowserTool{InvokableTool: it, name: name}
}

type summarizingBrowserTool struct {
	einotool.InvokableTool
	name string
}

func (t *summarizingBrowserTool) InvokableRun(ctx context.Context, args string, opts ...einotool.Option) (string, error) {
	out, err := t.InvokableTool.InvokableRun(ctx, args, opts...)
	if err == nil {
		coderuntime.ReportSummary(ctx, browserToolSummary(t.name, args, out))
	}
	return out, err
}

// browserToolSummary is the one line for a finished browser call, or "" when the answer does not say anything
// worth a line (an unknown tool, an answer that does not decode, a summary that would be empty).
func browserToolSummary(name, args, out string) string {
	s := browserActionSummary(name, args, out)
	if s == "" || !browsercontrol.Acting(name) && name != browsercontrol.ToolScroll {
		return s
	}
	var r browsercontrol.PageResult
	if json.Unmarshal([]byte(out), &r) == nil && r.Effect == browsercontrol.EffectNoVisibleDiff {
		return s + "（页面没有变化）"
	}
	return s
}

func browserActionSummary(name, args, out string) string {
	if out == "" {
		return ""
	}
	switch name {
	case browsercontrol.ToolOpen:
		var r browsercontrol.PageResult
		if json.Unmarshal([]byte(out), &r) != nil {
			return ""
		}
		page := pageLabel(r.Title, r.URL)
		if page == "" {
			return "打开了网页"
		}
		return "打开了「" + page + "」"
	case browsercontrol.ToolSnapshot:
		var r browsercontrol.PageResult
		if json.Unmarshal([]byte(out), &r) != nil {
			return ""
		}
		if page := pageLabel(r.Title, r.URL); page != "" {
			return "读取了页面「" + page + "」"
		}
		return "读取了当前页面"
	case browsercontrol.ToolClick:
		var in struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal([]byte(args), &in)
		if n := clip(in.Name); n != "" {
			return "点击了「" + n + "」"
		}
		return "点击了页面上的一个元素"
	case browsercontrol.ToolFill:
		var in struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal([]byte(args), &in)
		if n := clip(in.Name); n != "" {
			return "在「" + n + "」里填了内容"
		}
		return "在页面里填了内容"
	case browsercontrol.ToolPress:
		var in struct {
			Key string `json:"key"`
		}
		_ = json.Unmarshal([]byte(args), &in)
		if k := clip(in.Key); k != "" {
			return "按了 " + k + " 键"
		}
		return "在页面上按了键"
	case browsercontrol.ToolScroll:
		var in struct {
			Direction string `json:"direction"`
		}
		_ = json.Unmarshal([]byte(args), &in)
		switch strings.ToLower(strings.TrimSpace(in.Direction)) {
		case "up":
			return "向上滚动了一屏"
		case "top":
			return "回到了页面顶部"
		case "bottom":
			return "翻到了页面底部"
		default:
			return "向下滚动了一屏"
		}
	case browsercontrol.ToolBack:
		var r browsercontrol.PageResult
		if json.Unmarshal([]byte(out), &r) != nil {
			return ""
		}
		if page := pageLabel(r.Title, r.URL); page != "" {
			return "回到了「" + page + "」"
		}
		return "返回了上一页"
	case browsercontrol.ToolScreenshot:
		return "保存了页面截图"
	case browsercontrol.ToolNetwork:
		var r browsercontrol.NetworkOutput
		if json.Unmarshal([]byte(out), &r) != nil {
			return ""
		}
		if r.Detail != nil {
			return "查看了其中一条请求的详情"
		}
		switch n := len(r.Requests); {
		case n == 0:
			return "没有看到网络请求"
		case r.Recorded > n:
			return fmt.Sprintf("列出了 %d 条网络请求，还有 %d 条更早的", n, r.Recorded-n)
		default:
			return fmt.Sprintf("列出了 %d 条网络请求", n)
		}
	case browsercontrol.ToolInspect:
		var r browsercontrol.InspectOutput
		if json.Unmarshal([]byte(out), &r) != nil {
			return ""
		}
		if r.What == "styles" {
			return fmt.Sprintf("查看了 %d 个元素的样式", r.Matches)
		}
		if r.Total > 0 {
			return fmt.Sprintf("读取了页面结构，共 %d 字符", r.Total)
		}
		return "读取了页面结构"
	case browsercontrol.ToolClose:
		return "关闭了浏览器窗口"
	}
	return ""
}

// pageLabel names the page for a summary: its title, or the address without the path when there is no title.
func pageLabel(title, rawURL string) string {
	if t := clip(title); t != "" {
		return t
	}
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		return u.Host
	}
	return ""
}

// clip trims a string to the length summaries are shown at (the same 40 the read-step titles use), so a long
// page title cannot take the line over.
func clip(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 40 {
		return string(r[:40]) + "…"
	}
	return s
}
