package officedoc

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// pptxEditor applies edit operations to one open package.
type pptxEditor struct {
	env   Env
	pkg   *editPkg
	notes []string // remarks about side effects the caller should hear about
}

type slideRef struct {
	ID        int
	RID, Part string
}

var (
	sldIdRE      = regexp.MustCompile(`<p:sldId\b[^>]*/>`)
	idAttrRE     = regexp.MustCompile(`\sid="(\d+)"`)
	ridAttrRE    = regexp.MustCompile(`\sr:id="([^"]*)"`)
	sectionIdsRE = regexp.MustCompile(`(?s)<p14:sldIdLst\s*/>|<p14:sldIdLst>(.*?)</p14:sldIdLst>`)
	p14IdRE      = regexp.MustCompile(`<p14:sldId\s+id="(\d+)"\s*/>`)
)

func (e *pptxEditor) slideRefs() ([]slideRef, error) {
	pres, err := e.pkg.text("ppt/presentation.xml")
	if err != nil {
		return nil, err
	}
	target := map[string]string{}
	for _, r := range e.pkg.rels("ppt/presentation.xml") {
		target[r.ID] = r.Target
	}
	var out []slideRef
	for _, m := range sldIdRE.FindAllString(pres, -1) {
		id, _ := strconv.Atoi(firstGroup(idAttrRE, m))
		rid := firstGroup(ridAttrRE, m)
		part := target[rid]
		if part == "" || !e.pkg.has(part) {
			return nil, fmt.Errorf("presentation.xml lists slide %s but no such slide part exists", rid)
		}
		out = append(out, slideRef{ID: id, RID: rid, Part: part})
	}
	return out, nil
}

func firstGroup(re *regexp.Regexp, s string) string {
	if m := re.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

func (e *pptxEditor) slidePart(n int) (string, error) {
	refs, err := e.slideRefs()
	if err != nil {
		return "", err
	}
	if n < 1 || n > len(refs) {
		return "", fmt.Errorf("slide %d does not exist (the deck has %d slides)", n, len(refs))
	}
	return refs[n-1].Part, nil
}

// writeSlideList stores the slide order (and the section lists that must follow it).
func (e *pptxEditor) writeSlideList(refs []slideRef, edit func(pres string) string) error {
	pres, _ := e.pkg.text("ppt/presentation.xml")
	var list strings.Builder
	list.WriteString(`<p:sldIdLst>`)
	for _, r := range refs {
		fmt.Fprintf(&list, `<p:sldId id="%d" r:id="%s"/>`, r.ID, r.RID)
	}
	list.WriteString(`</p:sldIdLst>`)
	if !sldIdLstRE.MatchString(pres) {
		return errors.New("presentation.xml has no slide list")
	}
	pres = sldIdLstRE.ReplaceAllLiteralString(pres, list.String())
	if edit != nil {
		pres = edit(pres)
	}
	e.pkg.putText("ppt/presentation.xml", pres)
	return nil
}

// editSections lets fn rewrite the slide-id lists of the deck's sections (the
// groups shown in PowerPoint's slide sorter) and writes them back.
func editSections(pres string, fn func(lists [][]string) [][]string) string {
	locs := sectionIdsRE.FindAllStringSubmatchIndex(pres, -1)
	if len(locs) == 0 {
		return pres
	}
	lists := make([][]string, len(locs))
	for i, l := range locs {
		if l[2] >= 0 {
			for _, m := range p14IdRE.FindAllStringSubmatch(pres[l[2]:l[3]], -1) {
				lists[i] = append(lists[i], m[1])
			}
		}
	}
	lists = fn(lists)
	var out strings.Builder
	last := 0
	for i, l := range locs {
		out.WriteString(pres[last:l[0]])
		if len(lists[i]) == 0 {
			out.WriteString(`<p14:sldIdLst/>`)
		} else {
			out.WriteString(`<p14:sldIdLst>`)
			for _, id := range lists[i] {
				out.WriteString(`<p14:sldId id="` + id + `"/>`)
			}
			out.WriteString(`</p14:sldIdLst>`)
		}
		last = l[1]
	}
	out.WriteString(pres[last:])
	return out.String()
}

func removeID(lists [][]string, id string) {
	for i, l := range lists {
		for j, v := range l {
			if v == id {
				lists[i] = append(l[:j:j], l[j+1:]...)
				return
			}
		}
	}
}

// insertID puts id right after after in the same section, or at the very start
// when after is empty.
func insertID(lists [][]string, id, after string) {
	if after == "" {
		lists[0] = append([]string{id}, lists[0]...)
		return
	}
	for i, l := range lists {
		for j, v := range l {
			if v == after {
				lists[i] = append(append(l[:j+1:j+1], id), l[j+1:]...)
				return
			}
		}
	}
}

func (e *pptxEditor) deleteSlide(op pptxOp) (string, error) {
	refs, err := e.slideRefs()
	if err != nil {
		return "", err
	}
	if op.Slide < 1 || op.Slide > len(refs) {
		return "", fmt.Errorf("slide %d does not exist (the deck has %d slides)", op.Slide, len(refs))
	}
	if len(refs) == 1 {
		return "", errors.New("cannot delete the only slide")
	}
	gone := refs[op.Slide-1]
	refs = append(refs[:op.Slide-1:op.Slide-1], refs[op.Slide:]...)
	err = e.writeSlideList(refs, func(pres string) string {
		pres = regexp.MustCompile(`<p:sld\s+r:id="`+regexp.QuoteMeta(gone.RID)+`"\s*/>`).ReplaceAllString(pres, "")
		return editSections(pres, func(l [][]string) [][]string { removeID(l, strconv.Itoa(gone.ID)); return l })
	})
	if err != nil {
		return "", err
	}
	var keep []tplRel
	for _, r := range e.pkg.rels("ppt/presentation.xml") {
		if r.ID != gone.RID {
			keep = append(keep, r)
		}
	}
	e.pkg.setRels("ppt/presentation.xml", keep)
	return fmt.Sprintf("slide %d deleted (%d left)", op.Slide, len(refs)), nil
}

func (e *pptxEditor) moveSlide(op pptxOp) (string, error) {
	refs, err := e.slideRefs()
	if err != nil {
		return "", err
	}
	n := len(refs)
	if op.Slide < 1 || op.Slide > n || op.To < 1 || op.To > n {
		return "", fmt.Errorf("slide and to must be between 1 and %d", n)
	}
	moved := refs[op.Slide-1]
	rest := append(refs[:op.Slide-1:op.Slide-1], refs[op.Slide:]...)
	order := append(rest[:op.To-1:op.To-1], append([]slideRef{moved}, rest[op.To-1:]...)...)
	after := ""
	if op.To > 1 {
		after = strconv.Itoa(order[op.To-2].ID)
	}
	err = e.writeSlideList(order, func(pres string) string {
		return editSections(pres, func(l [][]string) [][]string {
			removeID(l, strconv.Itoa(moved.ID))
			insertID(l, strconv.Itoa(moved.ID), after)
			return l
		})
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("slide %d moved to position %d", op.Slide, op.To), nil
}

// sharedRelTypes are the targets a copied slide keeps pointing at; everything
// else a slide owns (notes page, charts and their workbooks) is copied.
func sharedRel(typ string) bool {
	switch typ {
	case relBase + "slideLayout", relBase + "slideMaster", relBase + "notesMaster", relBase + "handoutMaster",
		relBase + "theme", relBase + "image", relBase + "slide", relBase + "video", relBase + "audio",
		"http://schemas.microsoft.com/office/2007/relationships/media":
		return true
	}
	return false
}

// clonePart copies part (and the parts it owns) under fresh names. backTo is the
// copied slide that a notes page's slide relationship must point at.
func (e *pptxEditor) clonePart(part, backTo string, memo map[string]string) string {
	if done, ok := memo[part]; ok {
		return done
	}
	ext := path.Ext(part)
	stem := strings.TrimRight(strings.TrimSuffix(path.Base(part), ext), "0123456789")
	name := e.pkg.freePart(path.Join(path.Dir(part), stem), ext)
	memo[part] = name
	body, _ := e.pkg.get(part)
	e.pkg.put(name, append([]byte(nil), body...))
	e.pkg.ensureContentType(name, e.pkg.contentType(part))
	var rels []tplRel
	for _, r := range e.pkg.rels(part) {
		switch {
		case r.Mode == "External" || (sharedRel(r.Type) && r.Type != relBase+"slide"):
		case r.Type == relBase+"slide":
			if backTo != "" {
				r.Raw = relTarget(name, backTo)
			}
		default:
			r.Raw = relTarget(name, e.clonePart(r.Target, backTo, memo))
		}
		rels = append(rels, r)
	}
	e.pkg.setRels(name, rels)
	return name
}

func (e *pptxEditor) duplicateSlide(op pptxOp) (string, error) {
	refs, err := e.slideRefs()
	if err != nil {
		return "", err
	}
	n := len(refs)
	if op.Slide < 1 || op.Slide > n {
		return "", fmt.Errorf("slide %d does not exist (the deck has %d slides)", op.Slide, n)
	}
	to := op.To
	if to == 0 {
		to = op.Slide + 1
	}
	if to < 1 || to > n+1 {
		return "", fmt.Errorf("to must be between 1 and %d", n+1)
	}
	src := refs[op.Slide-1]

	newPart := e.pkg.freePart(path.Join(path.Dir(src.Part), "slide"), ".xml")
	memo := map[string]string{}
	// Reserve the slide's own name first so the notes page can point back at it.
	body, _ := e.pkg.get(src.Part)
	e.pkg.put(newPart, append([]byte(nil), body...))
	e.pkg.ensureContentType(newPart, e.pkg.contentType(src.Part))
	memo[src.Part] = newPart
	var rels []tplRel
	for _, r := range e.pkg.rels(src.Part) {
		if r.Mode != "External" && !sharedRel(r.Type) {
			r.Raw = relTarget(newPart, e.clonePart(r.Target, newPart, memo))
		}
		rels = append(rels, r)
	}
	e.pkg.setRels(newPart, rels)

	presRels := e.pkg.rels("ppt/presentation.xml")
	rid := nextRID(presRels)
	e.pkg.setRels("ppt/presentation.xml", append(presRels, tplRel{ID: rid, Type: relBase + "slide", Raw: relTarget("ppt/presentation.xml", newPart)}))

	newID := 255
	for _, r := range refs {
		newID = max(newID, r.ID)
	}
	newID++
	added := slideRef{ID: newID, RID: rid, Part: newPart}
	order := append(refs[:to-1:to-1], append([]slideRef{added}, refs[to-1:]...)...)
	after := ""
	if to > 1 {
		after = strconv.Itoa(order[to-2].ID)
	}
	err = e.writeSlideList(order, func(pres string) string {
		return editSections(pres, func(l [][]string) [][]string { insertID(l, strconv.Itoa(newID), after); return l })
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("slide %d duplicated as slide %d", op.Slide, to), nil
}
