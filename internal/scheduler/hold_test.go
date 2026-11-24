package scheduler

import (
	"context"
	"testing"
	"time"
)

// quietUntilSeven holds anything that comes due before 07:00 local time until 07:00.
func quietUntilSeven(_ Job, now time.Time) (time.Time, bool) {
	local := now.In(shanghai)
	if local.Hour() >= 7 {
		return time.Time{}, false
	}
	return at(local.Year(), local.Month(), local.Day(), 7, 0, shanghai), true
}

func fireCollector() (func(context.Context, Job), *[]Job) {
	var fired []Job
	return func(_ context.Context, j Job) { fired = append(fired, j) }, &fired
}

func TestHeldJobWaitsForTheEndOfQuietHoursThenKeepsItsCadence(t *testing.T) {
	s, clock := newStore(t, at(2026, 11, 4, 20, 0, shanghai))
	j, err := s.CreateWith(CreateOptions{Spec: "cron:0 2 * * *", TZ: "Asia/Shanghai", Prompt: "night report"})
	if err != nil {
		t.Fatal(err)
	}
	onFire, fired := fireCollector()
	r := NewRunner(s, onFire)
	r.SetHold(quietUntilSeven)

	*clock = at(2026, 11, 5, 2, 0, shanghai).Add(5 * time.Second)
	r.fireDue()
	if len(*fired) != 0 {
		t.Fatal("a run that comes due in quiet hours must not fire")
	}
	got, _ := s.Get(j.ID)
	seven := at(2026, 11, 5, 7, 0, shanghai).Unix()
	if got.NextRunAt != seven || got.HeldUntil != seven || !got.Enabled || got.FireCount != 0 || got.LastRunAt != 0 {
		t.Fatalf("a held job waits for 07:00 and counts nothing as run: %+v", got)
	}
	// Still quiet a moment later: nothing is due, nothing fires.
	*clock = at(2026, 11, 5, 5, 0, shanghai)
	r.fireDue()
	if len(*fired) != 0 {
		t.Fatal("fired while the hold was still on")
	}

	*clock = at(2026, 11, 5, 7, 0, shanghai).Add(5 * time.Second)
	r.fireDue()
	if len(*fired) != 1 {
		t.Fatalf("the held run must fire once the quiet hours end, got %d", len(*fired))
	}
	if (*fired)[0].ScheduledFor != seven {
		t.Errorf("the run is due at the end of the hold, got %d", (*fired)[0].ScheduledFor)
	}
	got, _ = s.Get(j.ID)
	if want := at(2026, 11, 6, 2, 0, shanghai).Unix(); got.NextRunAt != want || got.HeldUntil != 0 || got.FireCount != 1 {
		t.Fatalf("after the held run the schedule goes on at 02:00 and the hold is cleared: %+v (next %s)", got, time.Unix(got.NextRunAt, 0).In(shanghai))
	}
}

func TestHeldOneShotStaysSwitchedOnUntilItFires(t *testing.T) {
	s, clock := newStore(t, at(2026, 11, 4, 23, 0, shanghai))
	j, err := s.CreateWith(CreateOptions{Spec: "at:2026-11-05 03:00", TZ: "Asia/Shanghai", Prompt: "remind me"})
	if err != nil {
		t.Fatal(err)
	}
	onFire, fired := fireCollector()
	r := NewRunner(s, onFire)
	r.SetHold(quietUntilSeven)

	*clock = at(2026, 11, 5, 3, 0, shanghai).Add(time.Second)
	r.fireDue()
	if got, _ := s.Get(j.ID); !got.Enabled || len(*fired) != 0 {
		t.Fatalf("a held one-shot must not be spent: %+v fired=%d", got, len(*fired))
	}
	*clock = at(2026, 11, 5, 7, 0, shanghai).Add(time.Second)
	r.fireDue()
	if len(*fired) != 1 {
		t.Fatalf("fired %d times", len(*fired))
	}
	if got, _ := s.Get(j.ID); got.Enabled {
		t.Fatal("once it has fired the one-shot switches itself off")
	}
}

func TestJobsTheHoldDoesNotCoverFireNormally(t *testing.T) {
	s, clock := newStore(t, at(2026, 11, 4, 8, 0, shanghai))
	if _, err := s.CreateWith(CreateOptions{Spec: "每30分钟", Prompt: "tick"}); err != nil {
		t.Fatal(err)
	}
	onFire, fired := fireCollector()
	r := NewRunner(s, onFire)
	r.SetHold(quietUntilSeven)
	*clock = clock.Add(31 * time.Minute)
	r.fireDue()
	if len(*fired) != 1 {
		t.Fatalf("outside quiet hours the job fires, got %d", len(*fired))
	}
}

func TestHoldLeavesAJobAnotherProcessAlreadyMoved(t *testing.T) {
	s, clock := newStore(t, at(2026, 11, 4, 1, 0, shanghai))
	j, _ := s.CreateWith(CreateOptions{Spec: "每30分钟", Prompt: "x"})
	*clock = clock.Add(31 * time.Minute)
	due, _ := s.Due(clock.Unix())
	if len(due) != 1 {
		t.Fatalf("due=%d", len(due))
	}
	if _, ok, _ := s.Claim(due[0]); !ok { // someone else won the run
		t.Fatal("claim")
	}
	if held, err := s.Hold(due[0], at(2026, 11, 4, 7, 0, shanghai)); err != nil || held {
		t.Fatalf("a stale hold must change nothing, held=%v err=%v", held, err)
	}
	if got, _ := s.Get(j.ID); got.HeldUntil != 0 {
		t.Fatalf("held_until written by a stale hold: %+v", got)
	}
	// A hold that would not delay the job at all is refused too.
	fresh, _ := s.Get(j.ID)
	if held, _ := s.Hold(fresh, time.Unix(fresh.NextRunAt-60, 0)); held {
		t.Fatal("a hold earlier than the due time is not a hold")
	}
}

func TestManualRunAndPauseClearTheHold(t *testing.T) {
	s, clock := newStore(t, at(2026, 11, 4, 20, 0, shanghai))
	j, _ := s.CreateWith(CreateOptions{Spec: "cron:0 2 * * *", TZ: "Asia/Shanghai", Prompt: "x"})
	*clock = at(2026, 11, 5, 2, 0, shanghai).Add(time.Second)
	due, _ := s.Due(clock.Unix())
	if held, _ := s.Hold(due[0], at(2026, 11, 5, 7, 0, shanghai)); !held {
		t.Fatal("hold")
	}
	if err := s.MarkRan(j.ID); err != nil { // "run now" pressed during the hold
		t.Fatal(err)
	}
	if got, _ := s.Get(j.ID); got.HeldUntil != 0 {
		t.Fatalf("a run started by hand ends the hold: %+v", got)
	}
	// Held again the next night, then paused: the pause leaves no hold behind.
	*clock = at(2026, 11, 6, 2, 0, shanghai).Add(time.Second)
	due, _ = s.Due(clock.Unix())
	if len(due) != 1 {
		t.Fatalf("due=%d", len(due))
	}
	if held, _ := s.Hold(due[0], at(2026, 11, 6, 7, 0, shanghai)); !held {
		t.Fatal("second hold")
	}
	if err := s.SetEnabled(j.ID, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(j.ID); got.HeldUntil != 0 || got.Enabled {
		t.Fatalf("a paused job is not held: %+v", got)
	}
}

func TestLastTaskIsRemembered(t *testing.T) {
	s, _ := newStore(t, at(2026, 11, 4, 9, 0, shanghai))
	j, _ := s.CreateWith(CreateOptions{Spec: "每30分钟", Prompt: "x"})
	if got, _ := s.Get(j.ID); got.LastTaskID != "" {
		t.Fatalf("a new job has run nothing: %+v", got)
	}
	if err := s.NoteTask(j.ID, "task-7"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(j.ID); got.LastTaskID != "task-7" {
		t.Fatalf("last task = %q", got.LastTaskID)
	}
}
