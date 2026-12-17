package bridge

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"agentgo/internal/proactive"
)

// ProactiveReportText renders the shadow report for the CLI. It leads with the
// correction rate and the classes, because the question a person asks is "is
// this thing going to start bothering me", and a list of candidates does not
// answer it.
func (h *proactiveHost) ProactiveReportText(days int) (string, error) {
	b, err := h.ProactiveReportJSON(days)
	if err != nil {
		return "", err
	}
	var rep ProactiveReport
	if err := json.Unmarshal(b, &rep); err != nil {
		return "", err
	}
	var s strings.Builder
	fmt.Fprintf(&s, "主动式（影子模式，最近 %d 天）\n", days)
	if !rep.Enabled {
		s.WriteString("未开启。设 AGENTGO_PROACTIVE=1 开始收集（只记录，不打扰）。\n")
		return s.String(), nil
	}
	f := rep.Friction
	corrections := f.Steers + f.ApprovalRejections + f.Rollbacks
	if f.Turns == 0 {
		// A rate over no turns is unknown, not zero: "每轮 0.00" next to five
		// corrections reads as "never corrected".
		fmt.Fprintf(&s, "纠偏 %d 次 / 0 轮（没有轮次记录，比率未知）：steer %d，拒绝审批 %d，回滚 %d\n",
			corrections, f.Steers, f.ApprovalRejections, f.Rollbacks)
	} else {
		fmt.Fprintf(&s, "纠偏 %d 次 / %d 轮（每轮 %.2f）：steer %d，拒绝审批 %d，回滚 %d\n",
			corrections, f.Turns, f.PerTurn, f.Steers, f.ApprovalRejections, f.Rollbacks)
	}
	if f.GateHits > 0 || f.TaskFailures > 0 {
		fmt.Fprintf(&s, "关口命中 %d，任务失败 %d\n", f.GateHits, f.TaskFailures)
	}

	// No repeated pattern only empties this list. It must not end the report:
	// model-made candidates, the replay, the calibration and the log path exist
	// without one, and an early return here hid all of them.
	if len(rep.Patterns) == 0 {
		s.WriteString("\n还没有重复出现的纠偏。影子期需要积累，样本不足时任何建议都是猜的。\n")
	} else {
		sort.Slice(rep.Patterns, func(i, j int) bool { return rep.Patterns[i].Count > rep.Patterns[j].Count })
		s.WriteString("\n重复纠偏（跨会话，≥2 次）：\n")
		for _, p := range rep.Patterns {
			fmt.Fprintf(&s, "  %2d 次  %-20s  %s\n", p.Count, p.Kind, truncateRunes(p.Objection, 60))
		}
	}

	m := rep.Metrics
	// In shadow mode nothing is delivered, and a block of zeros headed "投递账本"
	// says nothing the candidate ledger and the replay below do not say better.
	if m.Delivered > 0 {
		s.WriteString("\n投递账本：\n")
		fmt.Fprintf(&s, "  已投递 %d，接受 %d，拒绝 %d，忽略 %d\n", m.Delivered, m.Accepted, m.Rejected, m.Ignored)
		if m.Delivered > 0 {
			fmt.Fprintf(&s, "  采纳率 %.2f（这个数单独看没有意义，必须配 induced 计数）\n", m.AcceptanceRate)
		}
		if m.Unclassified > 0 {
			fmt.Fprintf(&s, "  未分类 %d（反事实未知，是诚实的数，不是零）\n", m.Unclassified)
		}
		if len(m.Classes) > 0 {
			keys := make([]string, 0, len(m.Classes))
			for k := range m.Classes {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			s.WriteString("  分类：\n")
			for _, k := range keys {
				fmt.Fprintf(&s, "    %-16s %d\n", k, m.Classes[k])
			}
			fmt.Fprintf(&s, "  正确率 %.2f（accelerated + correct_silence）\n", m.Accuracy)
		}
	}
	if len(rep.Replay) > 0 {
		hits := 0
		for _, r := range rep.Replay {
			if r.LaterAsk != nil {
				hits++
			}
		}
		fmt.Fprintf(&s, "\n回放：%d 个候选，%d 个与用户后来自己提出的请求匹配（匹配率 %.2f）\n",
			len(rep.Replay), hits, float64(hits)/float64(len(rep.Replay)))
		s.WriteString("  匹配 = 用户后来自己做了；没匹配可能是正确沉默，也可能漏了，要人看\n")
	}
	writeActions(&s, rep.Actions)
	writeCalibration(&s, rep.Calibration)
	if rep.Log != "" {
		fmt.Fprintf(&s, "\n观察日志：%s（桌面端和 CLI 读同一个文件）\n", rep.Log)
	}
	s.WriteString("\n影子模式：候选只记录、不投递。\n")
	return s.String(), nil
}

// writeActions shows what the judge decided about the recorded candidates. The
// abstentions belong on the page: silence is a recorded decision.
func writeActions(s *strings.Builder, actions map[string]int) {
	total := 0
	for _, n := range actions {
		total += n
	}
	if total == 0 {
		return
	}
	order := []string{"abstain", "ask", "prepare", "deliver", "act", "unknown"}
	parts := make([]string, 0, len(order))
	for _, k := range order {
		if n := actions[k]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", k, n))
		}
	}
	fmt.Fprintf(s, "\n候选账本：%d 个（评审若放开会怎么做：%s）\n", total, strings.Join(parts, "，"))
}

// writeCalibration shows the track record of the probabilities, with the table
// the ECE came from. The labels are proxies and the page says which way they
// are biased, because a calibration number with its caveats removed is the
// kind of figure that gets quoted later as if it were measured.
func writeCalibration(s *strings.Builder, c proactive.Calibrations) {
	if c.Resolved == 0 && c.Pending == 0 {
		return
	}
	fmt.Fprintf(s, "\n校准（影子回放）：已有结果 %d 个，待定 %d 个（窗口没过完的不算「没要」，只是还没到时候）\n",
		c.Resolved, c.Pending)
	line := func(name string, cal proactive.Calibration, note string) {
		if cal.N == 0 {
			fmt.Fprintf(s, "  %s：还没有样本\n", name)
			return
		}
		state := fmt.Sprintf("样本不足 %d，不改动判决", proactive.MinCalibrationN)
		if cal.Ready() {
			state = "已用于判决"
		}
		fmt.Fprintf(s, "  %s：n=%d，Brier %.3f，ECE %.3f（%s）\n", name, cal.N, cal.MeanBrier(), cal.ECE(), state)
		for _, r := range cal.BucketRows() {
			fmt.Fprintf(s, "      预测 ≈%.0f%% → 实际 %.0f%%（%d 个）\n", r.Predicted*100, r.Actual*100, r.N)
		}
		if note != "" {
			fmt.Fprintf(s, "      %s\n", note)
		}
	}
	line("Want", c.Want, "标签：用户后来自己提过。没提过 ≠ 不想要，只是没在窗口内提。")
	line("Can ", c.Can, "标签：用户后来提问的那一轮没被纠偏。只覆盖用户真要过的任务，偏乐观，只能当下限看。")
}

// ProactiveReportJSON is the machine-readable form.
func (h *proactiveHost) ProactiveReportJSON(days int) ([]byte, error) {
	return json.MarshalIndent(h.ProactiveReportFor(days), "", "  ")
}
