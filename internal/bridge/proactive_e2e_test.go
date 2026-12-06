package bridge

import (
	"strings"
	"testing"
	"time"

	"agentgo/internal/proactive"
)

// This is the end-to-end walk a person can run by hand: collect corrections,
// produce shadow candidates, and see them in the CLI report. It is one test so
// the sequence is readable as the story it tells.
func TestTheWholeShadowLoopEndToEnd(t *testing.T) {
	rt := withProactive(t)

	// Six observations, of which two were corrected the same way in two sessions.
	rt.ObserveTurnEnded("s1", "r1")
	rt.ObserveApprovalRejected("s1", "a1", "execute_bash", "先别删")
	rt.ObserveTurnEnded("s2", "r2")
	rt.ObserveApprovalRejected("s2", "a2", "execute_bash", "先别删")
	rt.ObserveTurnEnded("s2", "r3")
	rt.ObserveSteer("s2", "改代码前先跑测试")

	// Friction: 2 refusals + 1 steer over 3 turns. An earlier version of this
	// test expected "2 轮" and called the report's output "my arithmetic"; three
	// turns were recorded, and the report was the thing that was wrong.
	doc, err := rt.ProactiveReportText(7)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc, "纠偏 3 次 / 3 轮（每轮 1.00）") {
		t.Fatalf("friction line is wrong:\n%s", doc)
	}

	// The shadow pass turns the repeated refusal into a candidate, shown nowhere.
	cands := rt.proactiveShadowPass()
	if len(cands) != 1 {
		t.Fatalf("%d candidates, want 1 (the execute_bash refusal in two sessions)", len(cands))
	}
	if !strings.Contains(cands[0].Task, "execute_bash") {
		t.Fatalf("candidate = %q", cands[0].Task)
	}

	// The person later asks for exactly that. The replay pairs them up.
	rt.proactive.mu.Lock()
	rt.proactive.obs = append(rt.proactive.obs, proactive.NewObservation(proactive.Observation{
		Kind: proactive.KindUserAsked, SessionID: "s1",
		Text: "以后运行 execute_bash 前先确认参数", At: timeNowAfter(cands[0].At),
	}))
	rt.proactive.mu.Unlock()

	rep := rt.proactiveReplay()
	if len(rep) != 1 || rep[0].LaterAsk == nil {
		t.Fatalf("replay did not pair the later ask: %+v", rep)
	}

	// The report now shows a real replay match rate.
	doc, err = rt.ProactiveReportText(7)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc, "回放：1 个候选，1 个与用户后来自己提出的请求匹配") {
		t.Fatalf("the replay line is wrong:\n%s", doc)
	}
	for _, want := range []string{"重复纠偏", "execute_bash", "影子模式：候选只记录、不投递"} {
		if !strings.Contains(doc, want) {
			t.Fatalf("report is missing %q:\n%s", want, doc)
		}
	}
}

func timeNowAfter(t int64) int64 {
	if now := time.Now().Unix(); now > t {
		return now
	}
	return t + 60
}
