package scheduler

import (
	"testing"
	"time"
)

func TestTemplateJobRoundTripsTemplateAndVars(t *testing.T) {
	s := mustStore(t)
	job, err := s.CreateWith(CreateOptions{
		Title: "模板:日报", Spec: "at:" + time.Now().Add(time.Hour).Format("2006-01-02T15:04:05"),
		Prompt:   "定时执行团队模板「日报」",
		Template: "日报", Vars: map[string]string{"群": "运营群", "日期口径": "昨日"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Template != "日报" {
		t.Fatalf("template lost: %q", got.Template)
	}
	if got.Vars["群"] != "运营群" || got.Vars["日期口径"] != "昨日" || len(got.Vars) != 2 {
		t.Fatalf("vars lost or wrong: %v", got.Vars)
	}
}

func TestPromptJobsHaveNoTemplatePayload(t *testing.T) {
	s := mustStore(t)
	job, err := s.Create("t", "每小时", "提醒我喝水", "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Template != "" || len(got.Vars) != 0 {
		t.Fatalf("a prompt job must stay a prompt job: %+v", got)
	}
}

func mustStore(t *testing.T) *Store {
	t.Helper()
	s, err := NewStore(openDB(t))
	if err != nil {
		t.Fatal(err)
	}
	return s
}
