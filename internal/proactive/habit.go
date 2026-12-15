package proactive

import (
	"fmt"
	"strings"
	"time"
)

// DetectHabitPromotions scans accepted deliveries and surfaces a habit-to-workflow
// promotion suggestion once the same recurring intent has been accepted minAccepts times.
func DetectHabitPromotions(deliveries []Delivery, existingWorkflowNames []string, minAccepts int, now time.Time) []DiscoveredTask {
	if minAccepts <= 0 {
		minAccepts = 3
	}

	existingNames := map[string]bool{}
	for _, n := range existingWorkflowNames {
		if k := strings.ToLower(strings.TrimSpace(n)); k != "" {
			existingNames[k] = true
		}
	}
	promotedKeys := map[string]bool{}
	for _, d := range deliveries {
		if d.Category == "habit_promote" {
			promotedKeys[d.Key] = true
			if t := strings.TrimSpace(d.Payload["action_target"]); t != "" {
				promotedKeys["habit_promote|"+t] = true
			}
		} else if strings.HasPrefix(d.Key, "habit_promote|") {
			promotedKeys[d.Key] = true
		}
	}

	type cluster struct {
		key          string
		sampleTask   string
		samplePrompt string
		evidence     []string
		count        int
		lastAt       int64
	}

	clusters := []*cluster{}
	byKey := map[string]*cluster{}

	for _, d := range deliveries {
		if d.Verdict != "accepted" || d.Category == "habit_promote" {
			continue
		}
		task := strings.TrimSpace(d.Task)
		if task == "" {
			continue
		}
		rawKey := strings.ToLower(strings.TrimSpace(d.Key))
		if rawKey == "" {
			rawKey = strings.ToLower(truncate(oneLine(task), 48))
		}

		var c *cluster
		if hit, ok := byKey[rawKey]; ok {
			c = hit
		} else {
			for _, cand := range clusters {
				if TaskSimilarity(task, cand.sampleTask) >= 0.75 {
					c = cand
					break
				}
			}
		}
		if c == nil {
			prompt := ""
			if d.Payload != nil {
				prompt = nonEmpty(strings.TrimSpace(d.Payload["execution_prompt"]), strings.TrimSpace(d.Payload["draft_text"]))
			}
			if prompt == "" {
				prompt = task
			}
			c = &cluster{
				key:          rawKey,
				sampleTask:   task,
				samplePrompt: prompt,
			}
			clusters = append(clusters, c)
			byKey[rawKey] = c
		}
		c.count++
		if d.At > c.lastAt {
			c.lastAt = d.At
		}
		if d.ID != "" && len(c.evidence) < 5 {
			c.evidence = append(c.evidence, "accepted:"+d.ID)
		}
	}

	ts := now.Unix()
	var out []DiscoveredTask
	for _, c := range clusters {
		if c.count < minAccepts {
			continue
		}
		promKey := "habit_promote|" + c.key
		if promotedKeys[promKey] {
			continue
		}
		lowTask := strings.ToLower(truncate(oneLine(c.sampleTask), 40))
		if existingNames[lowTask] {
			continue
		}
		out = append(out, DiscoveredTask{
			Candidate: Candidate{
				Key:         promKey,
				At:          ts,
				Task:        fmt.Sprintf("你已连续采纳 %d 次「%s」，要不要一键固化为自动化工作流？", c.count, truncate(oneLine(c.sampleTask), 48)),
				Evidence:    c.evidence,
				Can:         0.92,
				Want:        0.85,
				BenefitSecs: 600,
				Cost:        Cost{Interrupt: 1, ReviewSecs: 15, Risk: RiskLow},
				Reversible:  true,
			},
			ActionKind:      "suggest",
			Category:        "habit_promote",
			ExecutionPrompt: c.samplePrompt,
			ActionBinding:   "habit_promote",
			ActionTarget:    c.key,
			ActionInput:     c.samplePrompt,
			SourceState:     "habit_loop",
		})
	}
	return out
}
