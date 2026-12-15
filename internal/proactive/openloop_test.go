package proactive

import (
	"strings"
	"testing"
)

func TestExtractOpenLoops_ChineseAndEnglish(t *testing.T) {
	text := "先把当前测试修好。明天提醒我整理周报并发送给团队。另外记得 tomorrow review PR #42. 这行是普通的提问吗？"
	loops := ExtractOpenLoops(text, "")
	if len(loops) < 2 {
		t.Fatalf("expected >= 2 open loops, got %d: %+v", len(loops), loops)
	}
	joined := ""
	for _, l := range loops {
		joined += l.Summary + " | "
	}
	if !strings.Contains(joined, "整理周报") {
		t.Fatalf("missing Chinese reminder loop in %q", joined)
	}
	if !strings.Contains(joined, "review PR") {
		t.Fatalf("missing English follow-up loop in %q", joined)
	}
	if strings.Contains(joined, "普通的提问") {
		t.Fatalf("plain question should not be extracted: %q", joined)
	}
}

func TestFormatGoalMarkdown_PreservesManualAndDedupes(t *testing.T) {
	existing := "# 我的目标\n\n- [ ] 手写长期任务\n"
	loops := ExtractOpenLoops("明天查一下构建缓存问题。待会检查日志报错。", "")
	out1 := FormatGoalMarkdown(existing, loops)
	if !strings.Contains(out1, "# 我的目标") || !strings.Contains(out1, "手写长期任务") {
		t.Fatalf("manual goal lines lost:\n%s", out1)
	}
	if !strings.Contains(out1, openLoopsStart) || !strings.Contains(out1, openLoopsEnd) {
		t.Fatalf("managed markers missing:\n%s", out1)
	}
	out2 := FormatGoalMarkdown(out1, loops)
	if out1 != out2 {
		t.Fatalf("FormatGoalMarkdown should be idempotent:\nfirst:\n%s\nsecond:\n%s", out1, out2)
	}
	bullets := ParseGoalBullets(out2)
	if len(bullets) < 3 {
		t.Fatalf("expected >= 3 bullets, got %+v", bullets)
	}
}
