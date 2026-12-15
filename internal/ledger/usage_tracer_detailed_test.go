package ledger

import (
	"testing"
	"time"
)

func TestRecordDetailedKeepsProviderEndpointAndCost(t *testing.T) {
	tr := NewModelUsageTracer(t.TempDir(), time.Hour)
	defer tr.Close()
	tr.RecordDetailed("deepseek-chat", "sk-1234567890", "deepseek", "api.deepseek.com", 1_000_000, 100_000, 500_000, 0, 0)
	rows, err := tr.GetDailySummary(time.Now().Format("2006-01-02"))
	if err != nil {
		t.Fatal(err)
	}
	row := rows["deepseek|api.deepseek.com|deepseek-chat|sk-123***7890"]
	if row == nil {
		t.Fatalf("missing detailed row: %#v", rows)
	}
	if row.Provider != "deepseek" || row.Endpoint != "api.deepseek.com" {
		t.Fatalf("metadata not persisted: %+v", row)
	}
	if row.CostUSD <= 0 || row.CostCNY <= 0 {
		t.Fatalf("cost not estimated: %+v", row)
	}
	if row.APIKey == "sk-1234567890" {
		t.Fatal("api key was not masked")
	}
}

func TestMaskAPIKeyIdempotent(t *testing.T) {
	if got := MaskAPIKey("UNKNOWN"); got != "UNKNOWN" {
		t.Fatalf("UNKNOWN remasked as %q", got)
	}
	masked := MaskAPIKey("sk-1234567890abcdef")
	if got := MaskAPIKey(masked); got != masked {
		t.Fatalf("masked key remasked: %q -> %q", masked, got)
	}
}
