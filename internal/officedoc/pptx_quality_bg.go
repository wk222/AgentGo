package officedoc

import (
	"encoding/xml"
	"strings"
)

type qBgDoc struct {
	Solid *stFill   `xml:"cSld>bg>bgPr>solidFill"`
	Grad  *struct{} `xml:"cSld>bg>bgPr>gradFill"`
	Blip  *struct{} `xml:"cSld>bg>bgPr>blipFill"`
	Ref   *stFill   `xml:"cSld>bg>bgRef"`
}

// pageBackground is the colour behind everything on a slide as #RRGGBB: the slide's own background, else its
// layout's, else its master's. It is "" when the page is a gradient or a picture, which no single colour describes.
func pageBackground(pkg *pptxPackage, slidePart string, slideWIn float64) string {
	r := newStyleResolver(pkg, slidePart, slideWIn)
	parts := []string{slidePart}
	for _, rel := range pkg.rels(slidePart) {
		if !strings.HasSuffix(rel.Type, "/slideLayout") {
			continue
		}
		parts = append(parts, rel.Target)
		for _, lr := range pkg.rels(rel.Target) {
			if strings.HasSuffix(lr.Type, "/slideMaster") {
				parts = append(parts, lr.Target)
			}
		}
	}
	for _, part := range parts {
		var doc qBgDoc
		if xml.Unmarshal(pkg.parts[part], &doc) != nil {
			continue
		}
		switch {
		case doc.Grad != nil || doc.Blip != nil:
			return ""
		case doc.Solid != nil:
			return r.color(doc.Solid)
		case doc.Ref != nil:
			return r.color(doc.Ref)
		}
	}
	if c := r.schemeColor("bg1"); c != "" {
		return "#" + c
	}
	return ""
}
