package shop

import "testing"

var tea = Item{Name: "Tea", Cents: 350, Quantity: 2}
var cake = Item{Name: "Cake", Cents: 425, Quantity: 1}

func TestCalcTot(t *testing.T) {
	if got := calcTot([]Item{tea, cake}); got != 1125 {
		t.Fatalf("calcTot = %d, want 1125", got)
	}
	if got := calcTot(nil); got != 0 {
		t.Fatalf("calcTot(nil) = %d, want 0", got)
	}
}

func TestCart(t *testing.T) {
	if got, want := CartLine(tea), "2 x Tea = $7.00"; got != want {
		t.Errorf("CartLine = %q, want %q", got, want)
	}
	if got, want := CartTotal([]Item{tea, cake}), "Total: $11.25"; got != want {
		t.Errorf("CartTotal = %q, want %q", got, want)
	}
	if !Cheaper([]Item{cake}, []Item{tea}) || Cheaper([]Item{tea}, []Item{cake}) {
		t.Errorf("Cheaper compares the wrong way")
	}
}

func TestInvoice(t *testing.T) {
	inv := Invoice{Number: 7, Items: []Item{tea, cake}, TaxPct: 8}
	want := "Invoice #7\n  Tea $7.00\n  Cake $4.25\n  Subtotal $11.25\n  Tax $0.90\n  Due $12.15\n"
	if got := inv.Render(); got != want {
		t.Errorf("Render =\n%q\nwant\n%q", got, want)
	}
}

func TestReport(t *testing.T) {
	invs := []Invoice{
		{Number: 1, Items: []Item{tea}, TaxPct: 0},
		{Number: 2, Items: []Item{cake}, TaxPct: 10},
	}
	want := "#1: $7.00\n#2: $4.67\nAll: $11.67\n"
	if got := Report(invs); got != want {
		t.Errorf("Report =\n%q\nwant\n%q", got, want)
	}
	if got := Average(invs); got != 562 {
		t.Errorf("Average = %d, want 562", got)
	}
	if got := Average(nil); got != 0 {
		t.Errorf("Average(nil) = %d, want 0", got)
	}
}
