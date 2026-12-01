package codetools

// The one line each search tool leaves for the person watching ("3 处匹配，分布在 2 个文件"). It comes from the
// numbers the tool counted, not from the text it wrote for the model, and it keeps the distinction the model's text
// keeps: a search that stopped early gives a lower bound ("至少"), never a figure that reads as the total.

import (
	"fmt"

	"agentgo/internal/coderuntime"
)

// withSummary returns r with its one-line summary set.
func withSummary(r coderuntime.ToolResult, summary string) coderuntime.ToolResult {
	r.Summary = summary
	return r
}

// grepSummary describes what a grep found. res holds every match gathered, not just the page shown.
func grepSummary(res searchResult) string {
	n := len(res.matches)
	if n == 0 {
		return "没有找到匹配"
	}
	if res.capped {
		return fmt.Sprintf("至少 %d 处匹配，搜索没有走完", n)
	}
	return fmt.Sprintf("%d 处匹配，分布在 %d 个文件", n, countFiles(res.matches))
}

// globSummary describes what a glob found; truncated means the list was cut, so n is not the total.
func globSummary(n int, truncated bool) string {
	switch {
	case n == 0:
		return "没有匹配的文件"
	case truncated:
		return fmt.Sprintf("%d 个文件，还有更多没列出", n)
	}
	return fmt.Sprintf("%d 个文件", n)
}
