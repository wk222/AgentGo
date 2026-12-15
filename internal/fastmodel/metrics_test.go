package fastmodel

import "testing"

func TestMetricsEvictsTheOldestRecord(t *testing.T) {
	m := NewMetrics(2)
	for _, label := range []string{"title", "routing", "compaction"} {
		m.Add(Record{Label: label, Status: StatusOK})
	}

	got := m.Records()
	if len(got) != 2 || got[0].Label != "routing" || got[1].Label != "compaction" {
		t.Fatalf("ring = %+v", got)
	}
}

func TestMetricsSnapshotCountsAndLatency(t *testing.T) {
	m := NewMetrics(10)
	m.Add(Record{Label: "title", Status: StatusOK, FirstTokenMS: 10, TotalMS: 40})
	m.Add(Record{Label: "title", Status: StatusOK, FirstTokenMS: 20, TotalMS: 50})
	m.Add(Record{Label: "routing", Status: StatusOK, FirstTokenMS: 30, TotalMS: 60})
	m.Add(Record{Label: "compaction", Status: StatusOK, FirstTokenMS: 40, TotalMS: 70})
	m.Add(Record{Label: "compaction", Status: StatusTimeout, FirstTokenMS: 2000, TotalMS: 2000})
	m.Add(Record{Label: "title", Status: StatusCancelled})
	m.Add(Record{Label: "title", Status: StatusError})

	s := m.Snapshot()
	if s.Requests != 7 || s.OK != 4 || s.Timeouts != 1 || s.Cancelled != 1 || s.Errors != 1 {
		t.Fatalf("counts = %+v", s)
	}
	if s.ByLabel["title"] != 4 || s.ByLabel["routing"] != 1 || s.ByLabel["compaction"] != 2 {
		t.Fatalf("by label = %+v", s.ByLabel)
	}
	// Latency percentiles cover successful calls only.
	if s.FirstTokenP50 != 20 || s.FirstTokenP95 != 40 {
		t.Fatalf("first token percentiles = %d/%d, want 20/40", s.FirstTokenP50, s.FirstTokenP95)
	}
	if s.TotalP50 != 50 || s.TotalP95 != 70 {
		t.Fatalf("total percentiles = %d/%d, want 50/70", s.TotalP50, s.TotalP95)
	}
}

func TestMetricsSnapshotOfAnEmptyRing(t *testing.T) {
	s := NewMetrics(0).Snapshot()
	if s.Requests != 0 || s.FirstTokenP50 != 0 || len(s.ByLabel) != 0 {
		t.Fatalf("an empty ring must report zeroes: %+v", s)
	}
}
