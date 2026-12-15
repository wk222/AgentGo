package shop

import "testing"

var hTea = Item{Name: "Tea", Cents: 350, Quantity: 2}
var hCake = Item{Name: "Cake", Cents: 425, Quantity: 1}

func TestHiddenCalculateTotal(t *testing.T) {
	if got := CalculateTotal([]Item{hTea, hCake}); got != 1125 {
		t.Fatalf("CalculateTotal = %d, want 1125", got)
	}
	if got := CalculateTotal(nil); got != 0 {
		t.Fatalf("CalculateTotal(nil) = %d, want 0", got)
	}
}

func TestHiddenFormatMoney(t *testing.T) {
	for c, want := range map[int]string{0: "$0.00", 5: "$0.05", 99: "$0.99", 100: "$1.00", 705: "$7.05", 1999: "$19.99", 100000: "$1000.00"} {
		if got := FormatMoney(c); got != want {
			t.Errorf("FormatMoney(%d) = %q, want %q", c, got, want)
		}
	}
}

func TestHiddenBehaviourIsUnchanged(t *testing.T) {
	if got, want := CartLine(hTea), "2 x Tea = $7.00"; got != want {
		t.Errorf("CartLine = %q, want %q", got, want)
	}
	if got, want := CartTotal([]Item{hTea, hCake}), "Total: $11.25"; got != want {
		t.Errorf("CartTotal = %q, want %q", got, want)
	}
	if !Cheaper([]Item{hCake}, []Item{hTea}) || Cheaper([]Item{hTea}, []Item{hCake}) {
		t.Errorf("Cheaper compares the wrong way")
	}
	inv := Invoice{Number: 7, Items: []Item{hTea, hCake}, TaxPct: 8}
	wantInv := "Invoice #7\n  Tea $7.00\n  Cake $4.25\n  Subtotal $11.25\n  Tax $0.90\n  Due $12.15\n"
	if got := inv.Render(); got != wantInv {
		t.Errorf("Render =\n%q\nwant\n%q", got, wantInv)
	}
	invs := []Invoice{
		{Number: 1, Items: []Item{hTea}, TaxPct: 0},
		{Number: 2, Items: []Item{hCake}, TaxPct: 10},
		{Number: 3, Items: []Item{{Name: "Gum", Cents: 5, Quantity: 1}}, TaxPct: 0},
	}
	wantRep := "#1: $7.00\n#2: $4.67\n#3: $0.05\nAll: $11.72\n"
	if got := Report(invs); got != wantRep {
		t.Errorf("Report =\n%q\nwant\n%q", got, wantRep)
	}
	if got := Average(invs); got != 376 {
		t.Errorf("Average = %d, want 376", got)
	}
}
