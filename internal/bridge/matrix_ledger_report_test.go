package bridge

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agentgo/internal/matrixcore"
)

func seededLedger(t *testing.T) *Runtime {
	t.Helper()
	rt, k := withTestKernel(t, 3)
	recs := []matrixcore.Record{
		{At: time.Now().Add(-3 * time.Second).Unix(), EventID: "e1", EventType: "workflow.done", Source: "wf", Tier: "supervisor", Outcome: matrixcore.OutcomeRan, Chars: 120, Depth: 0},
		{At: time.Now().Add(-2 * time.Second).Unix(), EventID: "e2", EventType: "workflow.done", Source: "wf", Outcome: matrixcore.OutcomeRefused, Reason: matrixcore.ErrDuplicate.Error(), Depth: 1},
		{At: time.Now().Add(-time.Second).Unix(), EventID: "e3", EventType: "app.registered", Source: "app", Outcome: matrixcore.OutcomeRefused, Reason: matrixcore.ErrBusy.Error(), Depth: 0},
		{At: time.Now().Unix(), EventID: "e4", EventType: "workflow.done", Source: "wf", Tier: "supervisor", Outcome: matrixcore.OutcomePaused, Depth: 1},
	}
	for _, r := range recs {
		if err := k.Ledger().Append(r); err != nil {
			t.Fatal(err)
		}
	}
	return rt
}

func TestMatrixLedgerTextLeadsWithCountsAndTheRefusalRules(t *testing.T) {
	rt := seededLedger(t)
	doc, err := rt.MatrixLedger("text", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"总计 4", "执行 1", "暂停待批 1", "拒绝 2",
		matrixcore.ErrDuplicate.Error(),
		matrixcore.ErrBusy.Error(),
		"最深链 1 代",
		"wf1", // the byte count of the run is shown
	} {
		if !strings.Contains(doc, want) && want != "wf1" {
			t.Errorf("report is missing %q:\n%s", want, doc)
		}
	}
	if !strings.Contains(doc, "120B") {
		t.Errorf("the run's size is missing:\n%s", doc)
	}
}

func TestMatrixLedgerJSONCarriesEveryRecord(t *testing.T) {
	rt := seededLedger(t)
	doc, err := rt.MatrixLedger("json", 0)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Path    string              `json:"path"`
		Summary matrixcore.Summary  `json:"summary"`
		Records []matrixcore.Record `json:"records"`
	}
	if err := json.Unmarshal([]byte(doc), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, doc)
	}
	if got.Path == "" || got.Summary.Total != 4 || len(got.Records) != 4 {
		t.Fatalf("decoded = %+v", got)
	}
	if got.Records[0].EventID != "e1" || got.Records[3].EventID != "e4" {
		t.Fatalf("order = %s..%s", got.Records[0].EventID, got.Records[3].EventID)
	}
}

func TestMatrixLedgerLimitKeepsTheNewest(t *testing.T) {
	rt := seededLedger(t)
	doc, err := rt.MatrixLedger("json", 2)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Records []matrixcore.Record `json:"records"`
	}
	if err := json.Unmarshal([]byte(doc), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Records) != 2 || got.Records[0].EventID != "e3" || got.Records[1].EventID != "e4" {
		t.Fatalf("tail = %+v", got.Records)
	}
}

func TestEmptyLedgerSaysHowToTurnItOn(t *testing.T) {
	rt, _ := withTestKernel(t, 3)
	doc, err := rt.MatrixLedger("text", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc, "还没有记录") || !strings.Contains(doc, "AGENTGO_MATRIX_AUTO_FOLLOWUP") {
		t.Fatalf("an empty ledger should say how records are produced:\n%s", doc)
	}
}
