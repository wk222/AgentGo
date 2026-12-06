package proactive

import (
	"math"
	"strings"
	"testing"
)

// filler is n distinct Han characters with no stop character among them, so it
// yields n-1 distinct phrases. It stands in for a long preamble or a paste.
func filler(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteRune(rune(0x4E00 + i))
	}
	return b.String()
}

// The expected scores below were produced by an independent Python
// implementation and checked against this one on 568 synthetic pairs; every
// string here is invented, none is from anyone's history.
var restatePairs = []struct {
	name, task, ask string
	want            float64
}{
	{"reworded instruction keeps its phrases", "运行 execute_bash 前先确认参数", "以后运行 execute_bash 前先确认参数", 1},
	{"mixed Han and Latin", "把 logq 的 -format 参数补上 JSON 支持", "给 logq 加上 -format json", 0.75},
	{"English", "add a json flag to the export command", "please add a json flag to export", 1},
	{"reordered restatement", "导出订单表格功能", "表格功能导出订单", 6.0 / 7.0},
	{"Cyrillic is case folded", "Привет мир тест", "привет мир тест", 1},
	{"emoji separates words", "emoji 😀 测试一下", "测试一下 emoji", 1},
	{"unrelated", "把 logq 的 -format 参数补上 JSON 支持", "帮我写一封邮件给客户", 0},
	{"unrelated short", "重构排序逻辑", "帮我写封邮件", 0},
	{"shared topic words are not a restatement", "每次修改配置文件之前先备份", "把用户配置里的文件路径改成相对路径", 0},
	{"two shared phrases are a coincidence", "运行 execute_bash 前先确认参数", "以后执行 bash 前先问我参数", 0},
	{"an acknowledgement", "继续完成导出功能并补上测试", "继续", 0},
	{"an acknowledgement with filler words", "继续完成导出功能并补上测试", "好的，继续", 0},
	{"stop characters only", "的了请帮把", "的了请帮把", 0},
	{"empty", "", "abc", 0},
}

func TestRestatementScorePinned(t *testing.T) {
	for _, tc := range restatePairs {
		t.Run(tc.name, func(t *testing.T) {
			got := RestatementScore(tc.task, tc.ask)
			if math.Abs(got-tc.want) > 1e-9 {
				t.Fatalf("RestatementScore(%q, %q) = %v, want %v", tc.task, tc.ask, got, tc.want)
			}
		})
	}
}

func TestRestatementScoreIsSymmetricAndBounded(t *testing.T) {
	for _, tc := range restatePairs {
		ab := RestatementScore(tc.task, tc.ask)
		ba := RestatementScore(tc.ask, tc.task)
		if ab != ba {
			t.Errorf("%s: %v one way, %v the other", tc.name, ab, ba)
		}
		if ab < 0 || ab > 1 {
			t.Errorf("%s: %v is outside 0..1", tc.name, ab)
		}
	}
}

// TaskSimilarity scores an acknowledgement 1.0 against any proposal that
// contains its characters, because it measures against the smaller side. That
// is the case this score exists to refuse.
func TestAnAcknowledgementIsNotAnAskUnderTheLooseScore(t *testing.T) {
	if got := TaskSimilarity("继续完成导出功能并补上测试", "继续"); got < 0.5 {
		t.Fatalf("premise changed: the loose score is now %v, so this file's regression tests no longer demonstrate anything", got)
	}
}

func TestOnlyTheHeadOfAnAskIsRead(t *testing.T) {
	task := "运行 execute_bash 前先确认参数"
	late := filler(100) + "，" + task // the instruction sits after a long preamble
	early := task + "，" + filler(100)
	if got := RestatementScore(task, late); got != 0 {
		t.Fatalf("an instruction past the head scored %v, want 0", got)
	}
	if got := RestatementScore(task, early); got != 1 {
		t.Fatalf("an instruction at the head scored %v, want 1", got)
	}
}

func TestReplayDoesNotCountAnAcknowledgementAsAskingForIt(t *testing.T) {
	cands := []Delivery{{ID: "c1", At: 100, Task: "继续完成导出功能并补上测试"}} // no session: any ask in the window is in play
	asks := []Observation{
		obs(KindUserAsked, "s1", "继续", 200),
		obs(KindUserAsked, "s2", "好的，继续", 300),
	}
	got := ReplayCandidates(cands, asks, 0.5)
	if got[0].LaterAsk != nil {
		t.Fatalf("an acknowledgement was counted as the person asking for it: %+v", got[0])
	}
}

func TestReplayReadsOnlyTheHeadOfALongAsk(t *testing.T) {
	cands := []Delivery{{ID: "c1", At: 100, Task: "运行 execute_bash 前先确认参数"}}
	paste := []Observation{obs(KindUserAsked, "s1", filler(100)+"，运行 execute_bash 前先确认参数", 200)}
	if got := ReplayCandidates(cands, paste, 0.5); got[0].LaterAsk != nil {
		t.Fatalf("an instruction buried after a long preamble was counted: %+v", got[0])
	}
	head := []Observation{obs(KindUserAsked, "s1", "运行 execute_bash 前先确认参数，"+filler(100), 200)}
	if got := ReplayCandidates(cands, head, 0.5); got[0].LaterAsk == nil {
		t.Fatal("the same instruction at the front of a long ask was not counted")
	}
}

func TestReplayStillFindsARestatement(t *testing.T) {
	cands := []Delivery{
		{ID: "c1", At: 100, Task: "导出订单表格功能"},
		{ID: "c2", At: 100, Task: "add a json flag to the export command"},
	}
	asks := []Observation{
		obs(KindUserAsked, "s1", "表格功能导出订单", 200),
		obs(KindUserAsked, "s2", "please add a json flag to export", 300),
	}
	got := ReplayCandidates(cands, asks, 0.5)
	if got[0].LaterAsk == nil || got[0].LaterAsk.At != 200 {
		t.Fatalf("a reordered restatement was missed: %+v", got[0])
	}
	if got[1].LaterAsk == nil || got[1].LaterAsk.At != 300 {
		t.Fatalf("an English restatement was missed: %+v", got[1])
	}
}
