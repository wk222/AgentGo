package shop

import (
	"strconv"
	"strings"
)

// Invoice is a priced order.
type Invoice struct {
	Number int
	Items  []Item
	TaxPct int // whole percent
}

// Subtotal is the cost of the items before tax, in cents.
func (inv Invoice) Subtotal() int { return CalculateTotal(inv.Items) }

// Tax is the tax on the subtotal in cents, rounded down.
func (inv Invoice) Tax() int { return inv.Subtotal() * inv.TaxPct / 100 }

// Render prints the invoice as text.
func (inv Invoice) Render() string {
	var b strings.Builder
	b.WriteString("Invoice #" + strconv.Itoa(inv.Number) + "\n")
	for _, it := range inv.Items {
		b.WriteString("  " + it.Name + " " + FormatMoney(it.Cents*it.Quantity) + "\n")
	}
	b.WriteString("  Subtotal " + FormatMoney(inv.Subtotal()) + "\n")
	b.WriteString("  Tax " + FormatMoney(inv.Tax()) + "\n")
	b.WriteString("  Due " + FormatMoney(inv.Subtotal()+inv.Tax()) + "\n")
	return b.String()
}
