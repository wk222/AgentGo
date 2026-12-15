package notifyprefs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var shanghai = time.FixedZone("CST", 8*3600)

func at(day, h, m int) time.Time { return time.Date(2026, 11, day, h, m, 0, 0, shanghai) }

func TestQuietHoursAcrossMidnight(t *testing.T) {
	p, err := Prefs{QuietStart: "22:00", QuietEnd: "7:00"}.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if p.QuietEnd != "07:00" {
		t.Fatalf("stored form: %+v", p)
	}
	cases := []struct {
		now   time.Time
		quiet bool
		until time.Time
	}{
		{at(4, 21, 59), false, time.Time{}},
		{at(4, 22, 0), true, at(5, 7, 0)},  // evening: until tomorrow morning
		{at(4, 23, 30), true, at(5, 7, 0)}, //
		{at(5, 0, 0), true, at(5, 7, 0)},   // after midnight: until this morning
		{at(5, 6, 59), true, at(5, 7, 0)},
		{at(5, 7, 0), false, time.Time{}}, // the end itself is awake
		{at(5, 12, 0), false, time.Time{}},
	}
	for _, c := range cases {
		until, quiet := p.QuietUntil(c.now)
		if quiet != c.quiet || (quiet && !until.Equal(c.until)) {
			t.Errorf("at %s: quiet=%v until=%s, want quiet=%v until=%s", c.now.Format("01-02 15:04"), quiet, until.Format("01-02 15:04"), c.quiet, c.until.Format("01-02 15:04"))
		}
	}
}

func TestQuietHoursWithinOneDayAndMonthEnd(t *testing.T) {
	p, _ := Prefs{QuietStart: "12:00", QuietEnd: "13:30"}.Normalize()
	if until, quiet := p.QuietUntil(at(4, 12, 30)); !quiet || !until.Equal(at(4, 13, 30)) {
		t.Fatalf("lunch break: %v %s", quiet, until)
	}
	if _, quiet := p.QuietUntil(at(4, 13, 30)); quiet {
		t.Fatal("the end is awake")
	}
	night, _ := Prefs{QuietStart: "22:00", QuietEnd: "07:00"}.Normalize()
	got, quiet := night.QuietUntil(time.Date(2026, 11, 30, 23, 0, 0, 0, shanghai))
	if !quiet || !got.Equal(time.Date(2026, 12, 1, 7, 0, 0, 0, shanghai)) {
		t.Fatalf("across the month end: %v %s", quiet, got)
	}
}

func TestNormalizeRejectsWhatWouldMisfire(t *testing.T) {
	for _, bad := range []Prefs{
		{QuietStart: "22:00"},
		{QuietEnd: "07:00"},
		{QuietStart: "22:00", QuietEnd: "22:00"},
		{QuietStart: "25:00", QuietEnd: "07:00"},
		{QuietStart: "22", QuietEnd: "07:00"},
		{QuietStart: "22:7", QuietEnd: "07:00"},
		{Note: strings.Repeat("字", MaxNoteRunes+1)},
	} {
		if _, err := bad.Normalize(); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
	got, err := Prefs{QuietStart: "22：00", QuietEnd: " 07:00 ", Note: "  只要周报  "}.Normalize()
	if err != nil || got.QuietStart != "22:00" || got.QuietEnd != "07:00" || got.Note != "只要周报" {
		t.Fatalf("full-width colon and spaces: %+v %v", got, err)
	}
	// Without quiet hours nothing is ever held.
	if _, quiet := (Prefs{Note: "x"}).QuietUntil(at(4, 3, 0)); quiet {
		t.Fatal("no quiet hours were set")
	}
}

func TestStoreRoundTripAndHandEdits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "notify-preferences.json")
	s := Open(path)
	if got := s.Get(); !got.Empty() {
		t.Fatalf("nothing stored yet: %+v", got)
	}
	saved, err := s.Set(Prefs{QuietStart: "22:00", QuietEnd: "07:00", Note: "天气不用发"})
	if err != nil {
		t.Fatal(err)
	}
	if got := Open(path).Get(); got != saved {
		t.Fatalf("a second store reads %+v, want %+v", got, saved)
	}
	if d := saved.Describe(); !strings.Contains(d, "22:00 到 07:00 不要打扰") || !strings.Contains(d, "天气不用发") {
		t.Fatalf("describe: %q", d)
	}
	// The file is meant to be edited by hand, and a bad edit must not stop anything.
	if err := os.WriteFile(path, []byte(`{"quiet_start":"22:00","quiet_end":"99:99"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := s.Get(); !got.Empty() {
		t.Fatalf("an invalid edit means no preferences, got %+v", got)
	}
	if err := os.WriteFile(path, []byte(`not json`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := s.Get(); !got.Empty() {
		t.Fatalf("a damaged file means no preferences, got %+v", got)
	}
	// Setting nothing removes the file, and doing it twice is harmless.
	for i := 0; i < 2; i++ {
		if _, err := s.Set(Prefs{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("empty preferences must not leave a file")
	}
	if _, err := s.Set(Prefs{QuietStart: "22:00"}); err == nil {
		t.Fatal("half a window must be refused, not stored")
	}
}
