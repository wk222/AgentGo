package proactive

import (
	"fmt"
	"strings"
	"time"
)

// SynthesizeDailyBrief builds a Morning Brief or EOD Wrap-up suggestion from current
// WorldState, UserModel goals, OpenLoops, Kanban todo items, and recent background results.
// When kind is empty, morning (06:00..11:59) or eod (17:00..22:59) is inferred automatically.
func SynthesizeDailyBrief(
	kind string,
	world WorldState,
	user UserModel,
	openLoops []string,
	kanbanTodo []string,
	recentCronResults []string,
	now time.Time,
) (DiscoveredTask, bool) {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == "" {
		h := now.Hour()
		switch {
		case h >= 6 && h <= 11:
			k = "morning"
		case h >= 17 && h <= 22:
			k = "eod"
		default:
			return DiscoveredTask{}, false
		}
	}

	var goals []string
	for _, p := range user.Propositions {
		if (p.Category == "goal" || p.Category == "progress") && p.Confidence >= 0.45 {
			goals = append(goals, truncate(oneLine(p.Statement), 80))
			if len(goals) >= 3 {
				break
			}
		}
	}

	hasSignals := len(openLoops) > 0 || len(kanbanTodo) > 0 || len(recentCronResults) > 0 ||
		len(goals) > 0 || world.WorkspaceDirtyCount > 0
	if !hasSignals {
		return DiscoveredTask{}, false
	}

	dateStr := now.Format("2006-01-02")
	var b strings.Builder
	var title string
	if k == "eod" {
		title = fmt.Sprintf("今日工作复盘与收尾建议（%s）", now.Format("01-02"))
		b.WriteString("### 日终工作区与待办复盘\n")
		if world.WorkspaceBranch != "" || world.WorkspaceDirtyCount > 0 {
			fmt.Fprintf(&b, "- **工作区状态**：分支 `%s`，未提交改动 %d 处\n", nonEmpty(world.WorkspaceBranch, "当前分支"), world.WorkspaceDirtyCount)
		}
		if len(goals) > 0 {
			b.WriteString("- **今日聚焦目标**：" + strings.Join(goals, "；") + "\n")
		}
		if len(openLoops) > 0 {
			b.WriteString("- **仍未闭环待办**：\n")
			for _, l := range limitSlice(openLoops, 4) {
				b.WriteString("  - " + truncate(oneLine(l), 80) + "\n")
			}
		}
		if len(kanbanTodo) > 0 {
			b.WriteString("- **看板待做项**：\n")
			for _, t := range limitSlice(kanbanTodo, 4) {
				b.WriteString("  - " + truncate(oneLine(t), 80) + "\n")
			}
		}
	} else {
		k = "morning"
		title = fmt.Sprintf("今日晨报与待办优先级（%s）", now.Format("01-02"))
		b.WriteString("### 早间上下文同步\n")
		if len(goals) > 0 {
			b.WriteString("- **近期聚焦目标**：" + strings.Join(goals, "；") + "\n")
		}
		if len(recentCronResults) > 0 {
			b.WriteString("- **后台定时产出**：\n")
			for _, r := range limitSlice(recentCronResults, 3) {
				b.WriteString("  - " + truncate(oneLine(r), 90) + "\n")
			}
		}
		if len(openLoops) > 0 {
			b.WriteString("- **待跟进未闭环**：\n")
			for _, l := range limitSlice(openLoops, 4) {
				b.WriteString("  - " + truncate(oneLine(l), 80) + "\n")
			}
		}
		if len(kanbanTodo) > 0 {
			b.WriteString("- **看板待办**：\n")
			for _, t := range limitSlice(kanbanTodo, 4) {
				b.WriteString("  - " + truncate(oneLine(t), 80) + "\n")
			}
		}
		if world.WorkspaceDirtyCount > 0 {
			fmt.Fprintf(&b, "- **工作区留存改动**：分支 `%s` 有 %d 个未提交文件\n", nonEmpty(world.WorkspaceBranch, "当前分支"), world.WorkspaceDirtyCount)
		}
	}

	body := strings.TrimSpace(b.String())
	return DiscoveredTask{
		Candidate: Candidate{
			Key:         fmt.Sprintf("brief|%s|%s", k, dateStr),
			At:          now.Unix(),
			Task:        title,
			Evidence:    []string{"brief:" + k, "date:" + dateStr},
			Can:         0.94,
			Want:        0.82,
			BenefitSecs: 300,
			Cost:        Cost{Interrupt: 1, ReviewSecs: 20, Risk: RiskLow},
			Reversible:  true,
		},
		ActionKind:      "suggest",
		Category:        "daily_brief",
		ExecutionPrompt: body,
		SourceState:     "brief:" + k,
	}, true
}

func limitSlice(items []string, max int) []string {
	if len(items) <= max {
		return items
	}
	return items[:max]
}
