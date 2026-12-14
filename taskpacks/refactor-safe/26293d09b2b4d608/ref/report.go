package shop

import "fmt"

// Report summarises many invoices: one line each, then the grand total.
func Report(invoices []Invoice) string {
	grand := 0
	lines := ""
	for _, inv := range invoices {
		due := CalculateTotal(inv.Items) + inv.Tax()
		grand += due
		lines += fmt.Sprintf("#%d: %s\n", inv.Number, FormatMoney(due))
	}
	return lines + "All: " + FormatMoney(grand) + "\n"
}

// Average is the mean cost of the items per invoice, in cents, rounded down; 0 for no invoices.
func Average(invoices []Invoice) int {
	if len(invoices) == 0 {
		return 0
	}
	sum := 0
	for _, inv := range invoices {
		sum += CalculateTotal(inv.Items)
	}
	return sum / len(invoices)
}
