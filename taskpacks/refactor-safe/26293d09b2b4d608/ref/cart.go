package shop

import "fmt"

// Item is one line of an order.
type Item struct {
	Name     string
	Cents    int // price of one unit
	Quantity int
}

// CalculateTotal returns the cost of all items, in cents.
func CalculateTotal(items []Item) int {
	total := 0
	for _, it := range items {
		total += it.Cents * it.Quantity
	}
	return total
}

// CartLine renders one cart line, e.g. "2 x Tea = $7.00".
func CartLine(it Item) string {
	return fmt.Sprintf("%d x %s = %s", it.Quantity, it.Name, FormatMoney(it.Cents*it.Quantity))
}

// CartTotal renders the cart total, e.g. "Total: $12.50".
func CartTotal(items []Item) string {
	return "Total: " + FormatMoney(CalculateTotal(items))
}

// sortKey applies a measure to a list of items; it exists so the measure can be passed around.
func sortKey(items []Item, measure func([]Item) int) int {
	return measure(items)
}

// Cheaper reports whether the first order costs less than the second.
func Cheaper(a, b []Item) bool {
	return sortKey(a, CalculateTotal) < sortKey(b, CalculateTotal)
}
