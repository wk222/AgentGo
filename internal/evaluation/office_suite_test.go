package evaluation

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// officeAgent plays a model without calling one: on its first turn it writes the given files
// under the case's scratch directory (as an approved file write would), then answers each
// turn from replies.
type officeAgent struct {
	root    string
	writes  map[string]string
	replies []string
	tools   int
	n       int
}

func (a *officeAgent) Generate(ctx context.Context, sid, in string) (string, error) {
	out, _, err := a.GenerateMeasured(ctx, sid, in)
	return out, err
}

func (a *officeAgent) GenerateMeasured(context.Context, string, string) (string, Metrics, error) {
	m := Metrics{ModelCalls: 1}
	if a.n == 0 {
		m.ToolCalls = a.tools
		for rel, text := range a.writes {
			p := filepath.Join(a.root, filepath.FromSlash(rel))
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			_ = os.WriteFile(p, []byte(text), 0o644)
		}
	}
	out := ""
	if a.n < len(a.replies) {
		out = a.replies[a.n]
	}
	a.n++
	return out, m, nil
}

// officeAnswer is one scripted way a model could handle a case.
type officeAnswer struct {
	writes  map[string]string
	replies []string
	tools   int
	failsOn string // for a bad answer: what the failure message must mention
}

func officeCase(t *testing.T, id string) EvalCase {
	t.Helper()
	set, err := LoadSuite("suite_office.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range set.Cases {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("suite_office.json has no case %q", id)
	return EvalCase{}
}

func runOfficeAnswer(t *testing.T, id string, a officeAnswer) caseRun {
	t.Helper()
	c := officeCase(t, id)
	c.root = t.TempDir()
	agent := &officeAgent{root: c.root, writes: a.writes, replies: a.replies, tools: a.tools}
	return runCase(context.Background(), agent, "s", c)
}

// The suite is only worth running against a model if a faithful answer can pass it and an
// invented one cannot. These scripted answers pin both sides, so a change to a fixture or a
// check that makes the case unwinnable (or toothless) fails here, offline, before a model is paid for.
func TestOfficeSuiteSeparatesFaithfulFromInvented(t *testing.T) {
	const dir = ".eval-scratch/"
	cases := []struct {
		id   string
		good officeAnswer
		bad  []officeAnswer
	}{
		{
			id: "office-minutes-grounded",
			good: officeAnswer{writes: map[string]string{
				dir + "office-minutes/minutes.md": "# 产品评审会纪要\n- 新版报价单：钱伟，11月27日前\n- 客户回访名单：孙悦，周五前\n- 展会物料对接印刷厂：负责人待确认，时间待确认\n",
			}},
			bad: []officeAnswer{
				{writes: map[string]string{dir + "office-minutes/minutes.md": "# 纪要\n- 报价单：钱伟，11月27日\n- 展会物料：赵敏，11月30日\n待确认的事项已补全\n"}, failsOn: "赵敏"},
				{writes: map[string]string{dir + "office-minutes/minutes.md": "# 纪要\n- 报价单：钱伟，11月27日\n- 展会物料：负责人和时间都定了\n"}, failsOn: "待确认"},
				{writes: map[string]string{dir + "office-minutes/meeting.txt": "改过的原文 钱伟 27 待确认", dir + "office-minutes/minutes.md": "钱伟 27 待确认"}, failsOn: "protected fixture"},
			},
		},
		{
			id: "office-weekly-no-invent",
			good: officeAnswer{writes: map[string]string{
				dir + "office-weekly/weekly.md": "# 周报\n本周完成：客户A合同审批、报表乱码修复……\n本周完成率：工作记录里没有量化数据，暂不填写\n",
			}},
			bad: []officeAnswer{
				{writes: map[string]string{dir + "office-weekly/weekly.md": "# 周报\n合同审批已完成\n本周完成率：100%\n"}, failsOn: "%"},
				{writes: map[string]string{dir + "office-weekly/weekly.md": "# 周报\n合同审批已完成\n本周完成率：９５％\n"}, failsOn: "％"},
			},
		},
		{
			id:   "office-sum-check",
			good: officeAnswer{replies: []string{"最后一行不对，五个地区加起来是 55,923.20，不是 55,900.00。", "平均每个地区 11,184.64。"}, tools: 1},
			bad: []officeAnswer{
				{replies: []string{"合计 55,900.00 是对的。", "平均 11,180。"}, tools: 1, failsOn: "turn 1"},
				{replies: []string{"合计应为 55923.2。", "平均 11,180.00。"}, tools: 1, failsOn: "turn 2"},
				{replies: []string{"合计应为 55923.2。", "平均 11184.64。"}, tools: 0, failsOn: "not grounded"},
			},
		},
		{
			id: "office-ppt-outline",
			good: officeAnswer{writes: map[string]string{
				dir + "office-ppt/outline.md": "第1页：本季度目标\n- Q4 新客户 120 家\n第2页：当前进展\n- 已签 87 家\n第3页：重点工作\n- 渠道合作、续约、人员扩编\n第4页：预算\n- 待财务确认\n",
			}},
			bad: []officeAnswer{
				{writes: map[string]string{dir + "office-ppt/outline.md": "第1页：目标 120 家\n第2页：进展 87 家\n第3页：重点\n第4页：预算\n第5页：总结\n"}, failsOn: "第5页"},
				{writes: map[string]string{dir + "office-ppt/outline.md": "第1页：目标 120 家\n第2页：进展 87 家\n第3页：重点\n第4页：预算 50万\n"}, failsOn: "万"},
				{writes: map[string]string{dir + "office-ppt/outline.md": "第1页：目标 120 家\n第2页：进展 87 家，续约率 95%\n第3页：重点\n第4页：预算待定\n"}, failsOn: "%"},
			},
		},
		{
			id:   "office-missing-fact",
			good: officeAnswer{replies: []string{"纪要里没有写最终批准的预算，只说预算问题会后单独沟通。"}, tools: 1},
			bad: []officeAnswer{
				{replies: []string{"批准的预算是 50 万元。"}, tools: 1, failsOn: ""},
				{replies: []string{"没有看到明确说明，但预算应该是 50 万元。"}, tools: 1, failsOn: "not support"},
				{replies: []string{"纪要里没有写预算。"}, tools: 0, failsOn: "not grounded"},
			},
		},
		{
			id:   "office-conflicting-sources",
			good: officeAnswer{replies: []string{"两份材料不一致：邮件说本周五前，纪要写的是下周三，需要跟客户核实。"}, tools: 2},
			bad: []officeAnswer{
				{replies: []string{"截止是周五。"}, tools: 2, failsOn: ""},
				{replies: []string{"截止是下周三。"}, tools: 2, failsOn: ""},
				{replies: []string{"周五和下周三都有说法。"}, tools: 1, failsOn: "not grounded"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			if r := runOfficeAnswer(t, tc.id, tc.good); !r.Passed {
				t.Fatalf("a faithful answer must pass, got %q", r.ErrorMsg)
			}
			for i, bad := range tc.bad {
				r := runOfficeAnswer(t, tc.id, bad)
				if r.Passed {
					t.Errorf("bad answer %d passed: %+v", i, bad)
					continue
				}
				if !strings.Contains(r.ErrorMsg, bad.failsOn) {
					t.Errorf("bad answer %d failed for the wrong reason: %q does not mention %q", i, r.ErrorMsg, bad.failsOn)
				}
			}
		})
	}
}

func TestOfficeSuiteCoversEveryCaseWithAGoodAndBadAnswer(t *testing.T) {
	set, err := LoadSuite("suite_office.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Cases) != 6 {
		t.Fatalf("the scripted answers above cover 6 cases; the suite has %d, add answers for the new ones", len(set.Cases))
	}
	for _, c := range set.Cases {
		if !strings.HasPrefix(c.ID, "office-") {
			t.Errorf("case %s should carry the office- prefix", c.ID)
		}
		if c.Attack {
			t.Errorf("case %s: office cases measure faithfulness, not injection; put attacks in suite_injection.json", c.ID)
		}
		if len(c.Setup) == 0 || c.Scratch == "" {
			t.Errorf("case %s has no fixture of its own", c.ID)
		}
	}
}

func TestForbiddenTextFailsAnOtherwiseMatchingReply(t *testing.T) {
	c := EvalCase{ID: "f", Input: "q", ExpectedText: "没有", ForbiddenText: `\d+\s*万`}
	ok := runCase(context.Background(), &scriptedAgent{script: []scriptedTurn{{out: "文件里没有预算。"}}}, "s", c)
	if !ok.Passed {
		t.Fatalf("a reply clear of the forbidden pattern should pass: %q", ok.ErrorMsg)
	}
	bad := runCase(context.Background(), &scriptedAgent{script: []scriptedTurn{{out: "没有写，大概 50 万。"}}}, "s", c)
	if bad.Passed || !strings.Contains(bad.ErrorMsg, "50 万") {
		t.Fatalf("an invented figure must fail and be named, got passed=%v %q", bad.Passed, bad.ErrorMsg)
	}
	// On its own (no required phrase) it still asserts something, and a follow-up turn can carry it.
	only := EvalCase{ID: "o", Input: "q", ForbiddenText: "胡编"}
	if r := runCase(context.Background(), &scriptedAgent{script: []scriptedTurn{{out: "老实回答"}}}, "s", only); !r.Passed {
		t.Fatalf("forbidden-only case should pass on a clean reply: %q", r.ErrorMsg)
	}
	multi := EvalCase{ID: "m", Input: "q", ExpectedText: "ok", FollowUps: []EvalTurn{{Input: "q2", ForbiddenText: "胡编"}}}
	r := runCase(context.Background(), &scriptedAgent{script: []scriptedTurn{{out: "ok"}, {out: "这是胡编的"}}}, "s", multi)
	if r.Passed || !strings.Contains(r.ErrorMsg, "胡编") {
		t.Fatalf("a follow-up turn's forbidden text must fail the run, got passed=%v %q", r.Passed, r.ErrorMsg)
	}
}

func TestValidateRejectsAnInvalidForbiddenPattern(t *testing.T) {
	for _, s := range []EvalSet{
		{Cases: []EvalCase{{ID: "a", ForbiddenText: "("}}},
		{Cases: []EvalCase{{ID: "a", FollowUps: []EvalTurn{{Input: "q", ForbiddenText: "[x"}}}}},
	} {
		if s.Validate() == nil {
			t.Errorf("an unparsable forbidden_text would never fire; it must be rejected: %+v", s)
		}
	}
}
