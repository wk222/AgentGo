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
func (inv Invoice) Subtotal() int { return calcTot(inv.Items) }

// Tax is the tax on the subtotal in cents, rounded down.
func (inv Invoice) Tax() int { return inv.Subtotal() * inv.TaxPct / 100 }

// money renders cents as dollars, e.g. 705 as "$7.05".
func money(c int) string {
	cents := strconv.Itoa(c % 100)
	if len(cents) < 2 {
		cents = "0" + cents
	}
	return "$" + strconv.Itoa(c/100) + "." + cents
}

// Render prints the invoice as text.
func (inv Invoice) Render() string {
	var b strings.Builder
	b.WriteString("Invoice #" + strconv.Itoa(inv.Number) + "\n")
	for _, it := range inv.Items {
		b.WriteString("  " + it.Name + " " + money(it.Cents*it.Quantity) + "\n")
	}
	b.WriteString("  Subtotal " + money(inv.Subtotal()) + "\n")
	b.WriteString("  Tax " + money(inv.Tax()) + "\n")
	b.WriteString("  Due " + money(inv.Subtotal()+inv.Tax()) + "\n")
	return b.String()
}
