package officedoc

import (
	"fmt"
	"strings"
)

// revealGroups makes each paragraph of a flat bullet list one step a click shows, as an inclusive paragraph range.
// Lists with sub-points are refused: how PowerPoint groups a point with its sub-points could not be checked
// against a file it saved, and a guess would animate the wrong paragraphs.
func revealGroups(ps []para) ([][2]int, error) {
	groups := make([][2]int, len(ps))
	for i, p := range ps {
		if p.level != 0 {
			return nil, fmt.Errorf("reveal by_click does not support sub-points yet (paragraph %d is one); use a flat list or reveal none", i+1)
		}
		groups[i] = [2]int{i, i}
	}
	return groups, nil
}

// revealTimingXML is the <p:timing> that makes the paragraphs of shape spid appear one step per click: the
// Appear entrance effect, by paragraph, started on click, which is what PowerPoint writes for it.
func revealTimingXML(spid int, groups [][2]int) string {
	var b strings.Builder
	id := 2 // 1 is the root, 2 the main sequence
	next := func() int { id++; return id }
	b.WriteString(`<p:timing><p:tnLst><p:par><p:cTn id="1" dur="indefinite" restart="never" nodeType="tmRoot"><p:childTnLst>` +
		`<p:seq concurrent="1" nextAc="seek"><p:cTn id="2" dur="indefinite" nodeType="mainSeq"><p:childTnLst>`)
	for _, g := range groups {
		click, inner, effect, set := next(), next(), next(), next()
		fmt.Fprintf(&b, `<p:par><p:cTn id="%d" fill="hold"><p:stCondLst><p:cond delay="indefinite"/></p:stCondLst><p:childTnLst>`+
			`<p:par><p:cTn id="%d" fill="hold"><p:stCondLst><p:cond delay="0"/></p:stCondLst><p:childTnLst>`+
			`<p:par><p:cTn id="%d" presetID="1" presetClass="entr" presetSubtype="0" fill="hold" grpId="0" nodeType="clickEffect">`+
			`<p:stCondLst><p:cond delay="0"/></p:stCondLst><p:childTnLst>`+
			`<p:set><p:cBhvr><p:cTn id="%d" dur="1" fill="hold"><p:stCondLst><p:cond delay="0"/></p:stCondLst></p:cTn>`+
			`<p:tgtEl><p:spTgt spid="%d"><p:txEl><p:pRg st="%d" end="%d"/></p:txEl></p:spTgt></p:tgtEl>`+
			`<p:attrNameLst><p:attrName>style.visibility</p:attrName></p:attrNameLst></p:cBhvr><p:to><p:strVal val="visible"/></p:to></p:set>`+
			`</p:childTnLst></p:cTn></p:par></p:childTnLst></p:cTn></p:par></p:childTnLst></p:cTn></p:par>`,
			click, inner, effect, set, spid, g[0], g[1])
	}
	b.WriteString(`</p:childTnLst></p:cTn>` +
		`<p:prevCondLst><p:cond evt="onPrev" delay="0"><p:tgtEl><p:sldTgt/></p:tgtEl></p:cond></p:prevCondLst>` +
		`<p:nextCondLst><p:cond evt="onNext" delay="0"><p:tgtEl><p:sldTgt/></p:tgtEl></p:cond></p:nextCondLst></p:seq>` +
		`</p:childTnLst></p:cTn></p:par></p:tnLst>`)
	fmt.Fprintf(&b, `<p:bldLst><p:bldP spid="%d" grpId="0" build="p"/></p:bldLst></p:timing>`, spid)
	return b.String()
}

// revealByClick is the one reveal the generator writes.
const revealByClick = "by_click"

// revealMode checks the reveal field: "" and "none" show the slide at once, revealByClick one point per click.
func revealMode(name, layout string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "none":
		return false, nil
	case revealByClick:
		if layout != "bullets" {
			return false, fmt.Errorf("reveal by_click applies to bullets slides, not %q", layout)
		}
		return true, nil
	}
	return false, fmt.Errorf("reveal %q must be one of %s, none", name, revealByClick)
}
