package officedoc

import (
	"path"
	"regexp"
	"strconv"
)

// pruneLayouts drops every layout the given sample slides do not sit on, from each master that keeps at least one:
// the master loses their entries, so they and the pictures only they use are no longer reachable.
func (t *template) pruneLayouts(samples []int) {
	used := map[int]bool{}
	for _, n := range samples {
		used[n] = true
	}
	kept := t.sorted[:0:0]
	for _, l := range t.sorted {
		if used[l.N] {
			kept = append(kept, l)
		}
	}
	for part := range t.parts {
		if masterPartRE.FindStringSubmatch(part) == nil {
			continue
		}
		rels := relsFileFor(part)
		relsXML, master := string(t.parts[rels]), string(t.parts[part])
		var drop []tplRel
		anyKept := false
		for _, r := range parseRels(t.parts[rels], path.Dir(part)) {
			lm := layoutPartRE.FindStringSubmatch(r.Target)
			if lm == nil || r.Type != relBase+"slideLayout" {
				continue
			}
			if n, _ := strconv.Atoi(lm[1]); used[n] {
				anyKept = true
			} else {
				drop = append(drop, r)
			}
		}
		if !anyKept {
			continue
		}
		for _, r := range drop {
			id := regexp.QuoteMeta(r.ID)
			relsXML = regexp.MustCompile(`<Relationship\b[^>]*\bId="`+id+`"[^>]*/>`).ReplaceAllString(relsXML, "")
			master = regexp.MustCompile(`<p:sldLayoutId\b[^>]*\br:id="`+id+`"[^>]*/>`).ReplaceAllString(master, "")
		}
		t.parts[rels], t.parts[part] = []byte(relsXML), []byte(master)
	}
	t.sorted = kept
	for n := range t.layouts {
		if !used[n] {
			delete(t.layouts, n)
		}
	}
}
