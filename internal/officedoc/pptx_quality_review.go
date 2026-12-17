package officedoc

import "fmt"

// maxReview is how many design findings create_pptx returns; the rest are counted.
const maxReview = 8

// designReview runs the design checks on a deck the generator just wrote and returns what a person would want
// changed: pictures stretched or covered, text hard to read, shapes on each other or off the slide, titles that do
// not stand out from the body, slides all built alike. A deck that fails to read gives no review rather than an error:
// the file is already written and valid.
func designReview(data []byte) []string {
	d, err := analyzeDeck(data)
	if err != nil {
		return nil
	}
	var all []qFinding
	for _, check := range []func(*qDeck) []qFinding{imageProblems, colorProblems, overlapProblems, hierarchyProblems} {
		all = append(all, check(d)...)
	}
	all = append(all, d.notMeasured...) // read after colorProblems has filled it in
	var out []string
	for i, f := range all {
		if i == maxReview {
			out = append(out, fmt.Sprintf("(%d more)", len(all)-maxReview))
			break
		}
		out = append(out, f.String())
	}
	return out
}
