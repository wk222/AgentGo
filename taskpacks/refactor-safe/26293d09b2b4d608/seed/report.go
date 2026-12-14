package shop

import "fmt"

// fmtMoney renders cents as dollars, e.g. 5 as "$0.05".
func fmtMoney(c int) string {
	d, r := c/100, c%100
	if r < 10 {
		return fmt.Sprintf("$%d.0%d", d, r)
	}
	return fmt.Sprintf("$%d.%d", d, r)
}

// Report summarises many invoices: one line each, then the grand total.
func Report(invoices []Invoice) string {
	grand := 0
	lines := ""
	for _, inv := range invoices {
		due := calcTot(inv.Items) + inv.Tax()
		grand += due
		lines += fmt.Sprintf("#%d: %s\n", inv.Number, fmtMoney(due))
	}
	return lines + "All: " + fmtMoney(grand) + "\n"
}

// Average is the mean cost of the items per invoice, in cents, rounded down; 0 for no invoices.
func Average(invoices []Invoice) int {
	if len(invoices) == 0 {
		return 0
	}
	sum := 0
	for _, inv := range invoices {
		sum += calcTot(inv.Items)
	}
	return sum / len(invoices)
}
