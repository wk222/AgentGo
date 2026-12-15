package proactive

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Two Log values over one directory are two processes over one data dir: the
// desktop app that writes and the CLI that reads. Memory-only observations are
// what made the CLI report zero about a person who had made plenty.
func TestAnObservationWrittenByOneProcessIsReadByAnother(t *testing.T) {
	dir := t.TempDir()
	writer, reader := NewLog(dir), NewLog(dir)
	for i, text := range []string{"a", "b", "c"} {
		o := NewObservation(Observation{Kind: KindSteer, SessionID: "s1", Text: text, At: int64(1000 + i)})
		if err := writer.Append(o); err != nil {
			t.Fatal(err)
		}
	}
	got, err := reader.Load(time.Unix(0, 0), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Text != "a" || got[2].Text != "c" {
		t.Fatalf("the reader saw %+v, want the three steers in order", got)
	}
}

func TestLoadSkipsDamagedLinesAndCollapsesRepeatedIDs(t *testing.T) {
	dir := t.TempDir()
	l := NewLog(dir)
	o := NewObservation(Observation{ID: "turn:r1", Kind: KindTurnEnded, SessionID: "s1", At: 1000})
	_ = l.Append(o)
	_ = l.Append(o) // the same event delivered twice
	f, err := os.OpenFile(l.Path(), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"id":"half","kind":"steer","session`) // a process killed mid-write
	_ = f.Close()

	got, err := l.Load(time.Unix(0, 0), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "turn:r1" {
		t.Fatalf("got %+v, want exactly the one named turn", got)
	}
}

func TestLoadKeepsTheMostRecentWithinTheWindow(t *testing.T) {
	l := NewLog(t.TempDir())
	for i := 1; i <= 5; i++ {
		_ = l.Append(NewObservation(Observation{Kind: KindSteer, SessionID: "s", Text: "x", At: int64(i * 100)}))
	}
	got, err := l.Load(time.Unix(200, 0), 2) // window drops At=100, cap keeps the last two
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].At != 400 || got[1].At != 500 {
		t.Fatalf("got %+v, want At 400 and 500", got)
	}
}

func TestADisabledLogRecordsAndReadsNothing(t *testing.T) {
	l := NewLog("")
	if err := l.Append(NewObservation(Observation{Kind: KindSteer})); err != nil {
		t.Fatal(err)
	}
	if got, err := l.Load(time.Unix(0, 0), 0); err != nil || got != nil {
		t.Fatalf("got %v, %v from a log with no directory", got, err)
	}
}

func TestRotationKeepsTwoGenerationsReadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.jsonl")
	for _, line := range []string{`{"n":1}`, `{"n":2}`, `{"n":3}`} {
		if err := appendLine(path, []byte(line), 1); err != nil { // 1 byte: every append after the first rotates
			t.Fatal(err)
		}
	}
	lines, err := readLines(path)
	if err != nil {
		t.Fatal(err)
	}
	// Generation .1 holds the previous line and the live file the newest; the
	// oldest fell off, which is the point: history is bounded without a cleanup job.
	if len(lines) != 2 || string(lines[1]) != `{"n":3}` {
		t.Fatalf("lines = %q", lines)
	}
}

// --- the delivery store ---------------------------------------------------------

func TestRecordOnceMakesAScanIdempotent(t *testing.T) {
	s := NewStore(t.TempDir())
	d := Delivery{ID: "c-1", Task: "t", Stage: StageRecord}
	for i := 0; i < 3; i++ {
		if _, err := s.RecordOnce(d); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.RecordOnce(Delivery{ID: "c-2", Task: "u", Stage: StageRecord}); err != nil {
		t.Fatal(err)
	}
	all, err := s.All()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("%d deliveries after three scans of one candidate plus one other, want 2", len(all))
	}
}

func TestRecordOnceReportsWhetherItWrote(t *testing.T) {
	s := NewStore(t.TempDir())
	wrote, _ := s.RecordOnce(Delivery{ID: "c-1", Task: "t"})
	again, _ := s.RecordOnce(Delivery{ID: "c-1", Task: "t"})
	if !wrote || again {
		t.Fatalf("wrote=%v again=%v, want true then false", wrote, again)
	}
}

// Two processes scanning at once can both pass the check; the read collapses
// them, so a replay still sees one proposal.
func TestARaceThatWroteTwiceStillReadsAsOne(t *testing.T) {
	s := NewStore(t.TempDir())
	_ = s.Record(Delivery{ID: "c-1", Task: "t"})
	_ = s.Record(Delivery{ID: "c-1", Task: "t"})
	all, _ := s.All()
	if len(all) != 1 {
		t.Fatalf("%d deliveries, want 1", len(all))
	}
}

func TestDeliveriesWithoutAnIDAreAllKept(t *testing.T) {
	s := NewStore(t.TempDir())
	_ = s.Record(Delivery{Task: "old one"})
	_ = s.Record(Delivery{Task: "old two"})
	all, _ := s.All()
	if len(all) != 2 {
		t.Fatalf("%d deliveries, want 2: records from before identities exist cannot be matched", len(all))
	}
}

func TestACandidateIsTheSameProposalWhenItsKeyMatches(t *testing.T) {
	a := Candidate{Key: "steer|先跑测试", Task: "把「先跑测试」记进工作约定：最近被打断纠正 2 次"}
	b := Candidate{Key: "steer|先跑测试", Task: "把「先跑测试」记进工作约定：最近被打断纠正 5 次"}
	if a.ID() != b.ID() {
		t.Fatal("a pattern that recurred must stay one candidate; its count is not its identity")
	}
	c := Candidate{Task: "  Run   tests first "}
	d := Candidate{Task: "run tests first"}
	if c.ID() != d.ID() {
		t.Fatal("whitespace and case must not make a second proposal")
	}
	if a.ID() == c.ID() {
		t.Fatal("different proposals collided")
	}
}
