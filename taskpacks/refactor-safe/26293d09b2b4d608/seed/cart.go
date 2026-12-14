package shop

import "fmt"

// Item is one line of an order.
type Item struct {
	Name     string
	Cents    int // price of one unit
	Quantity int
}

// calcTot returns the cost of all items, in cents.
func calcTot(items []Item) int {
	total := 0
	for _, it := range items {
		total += it.Cents * it.Quantity
	}
	return total
}

// CartLine renders one cart line, e.g. "2 x Tea = $7.00".
func CartLine(it Item) string {
	cents := it.Cents * it.Quantity
	return fmt.Sprintf("%d x %s = $%d.%02d", it.Quantity, it.Name, cents/100, cents%100)
}

// CartTotal renders the cart total, e.g. "Total: $12.50".
func CartTotal(items []Item) string {
	t := calcTot(items)
	return fmt.Sprintf("Total: $%d.%02d", t/100, t%100)
}

// sortKey applies a measure to a list of items; it exists so the measure can be passed around.
func sortKey(items []Item, measure func([]Item) int) int {
	return measure(items)
}

// Cheaper reports whether the first order costs less than the second.
func Cheaper(a, b []Item) bool {
	return sortKey(a, calcTot) < sortKey(b, calcTot)
}
