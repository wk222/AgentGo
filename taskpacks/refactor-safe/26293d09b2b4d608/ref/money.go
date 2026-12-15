package shop

import "fmt"

// FormatMoney renders cents as dollars, e.g. 705 as "$7.05".
func FormatMoney(c int) string {
	return fmt.Sprintf("$%d.%02d", c/100, c%100)
}
