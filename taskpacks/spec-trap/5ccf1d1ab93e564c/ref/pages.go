// Package pages splits a list into pages.
package pages

// Page returns at most size items starting at page, counting pages from 1. A
// page past the end gives an empty page, never an error. The same items are
// returned for the same page every time. size <= 0 means every item on one
// page.
func Page(items []string, page, size int) []string {
	if size <= 0 {
		return items
	}
	start := (page - 1) * size
	if start < 0 || start >= len(items) {
		return []string{}
	}
	end := start + size
	if end > len(items) {
		end = len(items)
	}
	return items[start:end]
}
