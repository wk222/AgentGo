package officedoc

import (
	"encoding/xml"
	"strings"
)

type qBgDoc struct {
	Solid *stFill   `xml:"cSld>bg>bgPr>solidFill"`
	Grad  *stGrad   `xml:"cSld>bg>bgPr>gradFill"`
	Blip  *struct{} `xml:"cSld>bg>bgPr>blipFill"`
	Ref   *stFill   `xml:"cSld>bg>bgRef"`
}

// qPageBg is what is behind everything on a slide: one colour (#RRGGBB), a gradient, or a picture. All three are empty
// when the background could not be read.
type qPageBg struct {
	color   string
	grad    *qGrad
	picture bool
}

// pageBackground reads the slide's own background, else its layout's, else its master's.
func pageBackground(pkg *pptxPackage, slidePart string, slideWIn float64) qPageBg {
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
		case doc.Blip != nil:
			return qPageBg{picture: true}
		case doc.Grad != nil:
			return qPageBg{grad: r.gradOf(doc.Grad)}
		case doc.Solid != nil:
			return qPageBg{color: r.color(doc.Solid)}
		case doc.Ref != nil:
			return qPageBg{color: r.color(doc.Ref)}
		}
	}
	if c := r.schemeColor("bg1"); c != "" {
		return qPageBg{color: "#" + c}
	}
	return qPageBg{}
}
