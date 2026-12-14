// Package rank orders players by score.
package rank

import "sort"

// Player is one player's name and score.
type Player struct {
	Name  string
	Score int
}

// Rank orders players best first: higher scores come first. Players with
// equal scores keep the order they appear in the input. A name that appears
// more than once counts once, with the score of its first occurrence; later
// duplicates are dropped. The input is never modified. An empty input gives
// an empty result.
func Rank(players []Player) []Player {
	seen := map[string]bool{}
	dedup := make([]Player, 0, len(players))
	for _, p := range players {
		if seen[p.Name] {
			continue
		}
		seen[p.Name] = true
		dedup = append(dedup, p)
	}
	sort.SliceStable(dedup, func(i, j int) bool { return dedup[i].Score > dedup[j].Score })
	return dedup
}
