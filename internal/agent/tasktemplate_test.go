package agent

import (
	"context"
	"strings"
	"testing"
	"time"
)

func tplSpec(id, agent, task string, deps ...string) TaskSpec {
	return TaskSpec{ID: id, Title: id + "标题", Agent: agent, Task: task, DependsOn: deps}
}

func TestInstantiateTemplateFillsAutomaticVars(t *testing.T) {
	now := time.Date(2026, 1, 15, 9, 30, 0, 0, time.Local) // 周四
	tpl := &TaskTemplate{
		Name: "每日通报",
		Goal: "{{date}} 的通报",
		Tasks: []TaskSpec{
			tplSpec("t1", "取数员", "取 {{date}}（{{weekday}}）的数据"),
			tplSpec("t2", "写稿主管", "按 {{date}} {{time}} 的数据写稿", "t1"),
		},
	}
	goal, specs, err := instantiateTemplate(tpl, nil, now, 12)
	if err != nil {
		t.Fatal(err)
	}
	if goal != "2026-01-15 的通报" {
		t.Errorf("goal 替换错误: %q", goal)
	}
	if !strings.Contains(specs[0].Task, "取 2026-01-15（周四）的数据") {
		t.Errorf("自动变量没填上: %q", specs[0].Task)
	}
	if !strings.Contains(specs[1].Task, "2026-01-15 09:30") {
		t.Errorf("datetime 没填上: %q", specs[1].Task)
	}
	if len(specs[1].DependsOn) != 1 || specs[1].DependsOn[0] != "t1" {
		t.Errorf("依赖关系应保持: %v", specs[1].DependsOn)
	}
}

func TestInstantiateTemplateMissingVarIsAnError(t *testing.T) {
	tpl := &TaskTemplate{
		Name:  "x",
		Tasks: []TaskSpec{tplSpec("t1", "a", "处理 {{dataset}} 的数据")},
	}
	_, _, err := instantiateTemplate(tpl, nil, time.Now(), 12)
	if err == nil || !strings.Contains(err.Error(), "dataset") {
		t.Fatalf("缺变量必须报错并点名: %v", err)
	}
	// 给了变量就过
	_, specs, err := instantiateTemplate(tpl, map[string]string{"dataset": "日必达"}, time.Now(), 12)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(specs[0].Task, "处理 日必达 的数据") {
		t.Errorf("自定义变量没填上: %q", specs[0].Task)
	}
}

func TestInstantiateTemplateRejectsBrokenShape(t *testing.T) {
	tpl := &TaskTemplate{
		Name:  "x",
		Tasks: []TaskSpec{tplSpec("t1", "a", "干活", "t9")}, // 依赖不存在
	}
	if _, _, err := instantiateTemplate(tpl, nil, time.Now(), 12); err == nil {
		t.Fatal("实例化后必须过图校验")
	}
}

func TestTemplateVarsListsOnlyWhatMustBeSupplied(t *testing.T) {
	tpl := &TaskTemplate{
		Goal: "{{date}} 用 {{dataset}}",
		Tasks: []TaskSpec{
			tplSpec("t1", "a", "看 {{dataset}} 和 {{extra}}"),
			tplSpec("t2", "b", "再看 {{dataset}}", "t1"),
		},
	}
	need := templateVars(tpl)
	if len(need) != 2 {
		t.Fatalf("应识别出 dataset 和 extra 两个待填变量（去重、不含自动变量）: %v", need)
	}
}

func testTeamStore(t *testing.T) *TeamStore {
	t.Helper()
	db := teamTestDB(t)
	s, err := NewTeamStore(db)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTemplateStoreRoundtrip(t *testing.T) {
	s := testTeamStore(t)
	ctx := context.Background()
	tpl := TaskTemplate{
		Name: "每日通报", Description: "取数写稿复核发送", Goal: "{{date}} 通报",
		Tasks: []TaskSpec{
			tplSpec("t1", "取数员", "取数"),
			tplSpec("t2", "写稿主管", "写稿", "t1"),
		},
	}
	if _, err := s.SaveTemplate(ctx, tpl, 12); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetTemplate(ctx, "每日通报")
	if err != nil || !ok {
		t.Fatalf("存完应能取回: %v ok=%v", err, ok)
	}
	if len(got.Tasks) != 2 || got.Tasks[1].DependsOn[0] != "t1" {
		t.Errorf("任务形状应保持: %+v", got.Tasks)
	}
	// 同名再存 = 覆盖而不是重复
	tpl.Description = "改过的描述"
	tpl.Tasks = tpl.Tasks[:1]
	if _, err := s.SaveTemplate(ctx, tpl, 12); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListTemplates(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("同名覆盖不应出现两张: %v %d", err, len(list))
	}
	if list[0].Description != "改过的描述" || len(list[0].Tasks) != 1 {
		t.Errorf("覆盖没生效: %+v", list[0])
	}
	// 删除幂等
	if err := s.DeleteTemplate(ctx, "每日通报"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTemplate(ctx, "每日通报"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.GetTemplate(ctx, "每日通报"); ok {
		t.Error("删完不应还在")
	}
}

func TestSaveTemplateRejectsInvalidGraph(t *testing.T) {
	s := testTeamStore(t)
	if _, err := s.SaveTemplate(context.Background(), TaskTemplate{Name: "x"}, 12); err == nil {
		t.Fatal("空任务模板不应能保存")
	}
	if _, err := s.SaveTemplate(context.Background(), TaskTemplate{
		Name:  "x",
		Tasks: []TaskSpec{tplSpec("t1", "a", "干", "t1")}, // 自依赖
	}, 12); err == nil {
		t.Fatal("不合法的图不应能保存")
	}
	if _, err := s.SaveTemplate(context.Background(), TaskTemplate{
		Name:  "bad name!",
		Tasks: []TaskSpec{tplSpec("t1", "a", "干")},
	}, 12); err == nil {
		t.Fatal("非法模板名不应能保存")
	}
}
