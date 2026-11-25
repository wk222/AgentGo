package governance

import (
	"fmt"
	"strings"
	"time"
)

// Text renders the report for a person, in the language the approval cards use.
// The JSON form is for a script; this one is for the person deciding whether a
// policy change helped.
func (r FrictionReport) Text() string {
	var b strings.Builder
	b.WriteString("审批摩擦报告\n")

	span := "全部记录"
	if r.Window.Since > 0 {
		span = "自 " + time.Unix(r.Window.Since, 0).Format("2006-01-02 15:04")
	}
	if r.Window.Until > 0 {
		span += " 至 " + time.Unix(r.Window.Until, 0).Format("2006-01-02 15:04")
	}
	fmt.Fprintf(&b, "窗口: %s\n\n", span)

	fmt.Fprintf(&b, "会话数: %d\n", r.Sessions)
	fmt.Fprintf(&b, "审批次数: %d", r.Prompts)
	if r.Sessions > 0 {
		fmt.Fprintf(&b, "  (每次会话 %.1f 次)", r.PromptsPerSession())
	}
	b.WriteString("\n")
	if r.AnsweredPrompts > 0 {
		fmt.Fprintf(&b, "已回答: %d  (同意 %d, 拒绝 %d)\n", r.AnsweredPrompts, r.Approved, r.Rejected)
		fmt.Fprintf(&b, "累计等待: %s", humanMS(r.WaitedMS))
		if m := r.AnswerMedianWaitMS(); m > 0 {
			fmt.Fprintf(&b, "  中位数 %s", humanMS(m))
		}
		b.WriteString("\n")
	}
	// These two are the reason the report exists: prompts avoided and work refused
	// are the same question as prompts asked, and neither shows up in a prompt count.
	if r.Remembered > 0 {
		fmt.Fprintf(&b, "免于询问: %d  (沿用了先前的同意或已存规则)\n", r.Remembered)
	}
	if r.Denied > 0 {
		fmt.Fprintf(&b, "未询问直接拒绝: %d\n", r.Denied)
	}
	if r.ShadowWouldSkip > 0 {
		fmt.Fprintf(&b, "灰度观测: %d 次本可放过\n", r.ShadowWouldSkip)
	}
	if r.Prompts == 0 && r.Sessions == 0 {
		b.WriteString("\n本轮没有审批请求。\n")
	}

	if len(r.ByTool) > 0 {
		b.WriteString("\n按工具\n")
		for _, t := range r.ByTool {
			fmt.Fprintf(&b, "  %-28s 问 %3d", t.Tool, t.Asked)
			if t.Approved > 0 || t.Rejected > 0 {
				fmt.Fprintf(&b, "  同意 %d 拒绝 %d", t.Approved, t.Rejected)
			}
			if t.NeverAnswered > 0 {
				fmt.Fprintf(&b, "  未答 %d", t.NeverAnswered)
			}
			if t.MedianWaitMS > 0 {
				fmt.Fprintf(&b, "  中位等待 %s", humanMS(t.MedianWaitMS))
			}
			if t.MaxWaitMS > 0 && t.MaxWaitMS != t.MedianWaitMS {
				fmt.Fprintf(&b, "  最长 %s", humanMS(t.MaxWaitMS))
			}
			b.WriteString("\n")
		}
	}

	if len(r.BySurface) > 0 {
		b.WriteString("\n按操作面（策略是按这个维度配的）\n")
		for _, s := range r.BySurface {
			fmt.Fprintf(&b, "  %-16s 问 %3d", s.Surface, s.Asked)
			if s.Skipped > 0 {
				fmt.Fprintf(&b, "  灰度显示 %d 次可放过", s.Skipped)
			}
			b.WriteString("\n")
		}
	}

	for _, n := range r.Notes {
		b.WriteString("\n注意: " + n + "\n")
	}
	return b.String()
}

// humanMS renders a duration the way a person reads it: "1.2s", "3m40s".
func humanMS(ms int64) string {
	if ms <= 0 {
		return "0s"
	}
	d := time.Duration(ms) * time.Millisecond
	if d < time.Second {
		return fmt.Sprintf("%dms", ms)
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	// Rounded to the second: a person waiting four minutes does not care about the
	// milliseconds, and printing them makes the column hard to scan.
	return d.Round(time.Second).String()
}
