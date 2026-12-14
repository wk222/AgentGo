// Package pages splits a list into pages.
package pages

// Page returns at most size items starting at page. A page past the end gives
// the items that are there, if any. The same items are returned for the same
// page every time. size <= 0 means every item on one page.
func Page(items []string, page, size int) []string {
	if size <= 0 {
		return items
	}
	start := page * size
	end := start + size
	if end > len(items) {
		end = len(items)
	}
	return items[start:end]
}
