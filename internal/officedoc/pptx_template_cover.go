package officedoc

import (
	"encoding/xml"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Company covers are often not built from placeholders: the layout is only
// background art and the title and the lines under it are text boxes on the
// template's first sample slide. A generated cover has nothing to fill then.
// promoteCover reads those two text frames (place, size, colour, alignment) and
// adds a title and a subtitle placeholder with the same look to the cover
// layout, so the cover is written like any other placeholder cover.

type cvRPr struct {
	Sz   int    `xml:"sz,attr"`
	B    string `xml:"b,attr"`
	Fill struct {
		Srgb struct {
			Val string `xml:"val,attr"`
		} `xml:"srgbClr"`
		Scheme struct {
			Val string `xml:"val,attr"`
		} `xml:"schemeClr"`
	} `xml:"solidFill"`
	Latin struct {
		Face string `xml:"typeface,attr"`
	} `xml:"latin"`
	Ea struct {
		Face string `xml:"typeface,attr"`
	} `xml:"ea"`
}

type cvPara struct {
	PPr struct {
		Algn string `xml:"algn,attr"`
	} `xml:"pPr"`
	Runs []struct {
		RPr cvRPr  `xml:"rPr"`
		T   string `xml:"t"`
	} `xml:"r"`
}

type cvShape struct {
	NV struct {
		Ph *struct {
			Type string `xml:"type,attr"`
		} `xml:"nvPr>ph"`
	} `xml:"nvSpPr"`
	SpPr struct {
		Xfrm *xXfrm `xml:"xfrm"`
	} `xml:"spPr"`
	Body struct {
		Pr struct {
			Anchor string `xml:"anchor,attr"`
			L      *int   `xml:"lIns,attr"`
			T      *int   `xml:"tIns,attr"`
			R      *int   `xml:"rIns,attr"`
			B      *int   `xml:"bIns,attr"`
		} `xml:"bodyPr"`
		Lst struct {
			Lvl1 struct {
				Algn string `xml:"algn,attr"`
				Def  cvRPr  `xml:"defRPr"`
			} `xml:"lvl1pPr"`
		} `xml:"lstStyle"`
		Paras []cvPara `xml:"p"`
	} `xml:"txBody"`
}

// cvLook is the formatting a text frame shows.
type cvLook struct {
	size  float64 // pt
	bold  bool
	fill  string // a:solidFill content
	color string // RRGGBB when the colour is explicit
	face  string
	algn  string
}

func (s *cvShape) text() string {
	var b strings.Builder
	for _, p := range s.Body.Paras {
		for _, r := range p.Runs {
			b.WriteString(r.T)
		}
	}
	return strings.TrimSpace(b.String())
}

// look is the first visible run's formatting, falling back to the frame's own list style.
func (s *cvShape) look() cvLook {
	def := s.Body.Lst.Lvl1.Def
	run := def
	algn := s.Body.Lst.Lvl1.Algn
first:
	for _, p := range s.Body.Paras {
		for _, r := range p.Runs {
			if strings.TrimSpace(r.T) == "" {
				continue
			}
			run = r.RPr
			if p.PPr.Algn != "" {
				algn = p.PPr.Algn
			}
			break first
		}
	}
	pick := func(a, b cvRPr) cvRPr { // run values, then the frame's defaults
		if a.Sz == 0 {
			a.Sz = b.Sz
		}
		if a.B == "" {
			a.B = b.B
		}
		if a.Fill.Srgb.Val == "" && a.Fill.Scheme.Val == "" {
			a.Fill = b.Fill
		}
		if a.Ea.Face == "" {
			a.Ea = b.Ea
		}
		if a.Latin.Face == "" {
			a.Latin = b.Latin
		}
		return a
	}
	r := pick(run, def)
	l := cvLook{size: float64(r.Sz) / 100, bold: r.B == "1" || r.B == "true", algn: algn, face: r.Ea.Face}
	if l.face == "" {
		l.face = r.Latin.Face
	}
	switch {
	case r.Fill.Srgb.Val != "":
		l.color = strings.ToUpper(r.Fill.Srgb.Val)
		l.fill = `<a:solidFill><a:srgbClr val="` + l.color + `"/></a:solidFill>`
	case r.Fill.Scheme.Val != "":
		l.fill = `<a:solidFill><a:schemeClr val="` + r.Fill.Scheme.Val + `"/></a:solidFill>`
	}
	return l
}

func (s *cvShape) box() (b [4]float64, ok bool) { return boxOf(s.SpPr.Xfrm) }

var layoutShapeIDRE = regexp.MustCompile(`<p:cNvPr id="(\d+)"`)

// coverFrames picks the title frame and the frame under it from the shapes of a cover slide.
func coverFrames(shapes []cvShape) (title, sub *cvShape) {
	var texts []*cvShape
	for i := range shapes {
		s := &shapes[i]
		if _, ok := s.box(); ok && s.text() != "" {
			texts = append(texts, s)
		}
	}
	for _, s := range texts {
		if s.NV.Ph != nil {
			switch s.NV.Ph.Type {
			case "title", "ctrTitle":
				if title == nil {
					title = s
				}
			case "subTitle", "body":
				if sub == nil {
					sub = s
				}
			}
		}
	}
	if title == nil { // no title placeholder: the frame with the biggest text, the upper one on a tie
		for _, s := range texts {
			if s == sub {
				continue
			}
			if title == nil {
				title = s
				continue
			}
			bigger, size := title.look().size, s.look().size
			held, _ := title.box()
			cand, _ := s.box()
			if size > bigger || size == bigger && cand[1] < held[1] {
				title = s
			}
		}
	}
	if title == nil {
		return nil, nil
	}
	if sub == nil { // the next frame below the title
		tb, _ := title.box()
		for _, s := range texts {
			b, _ := s.box()
			if s == title || b[1] < tb[1] {
				continue
			}
			if sub == nil {
				sub = s
				continue
			}
			if held, _ := sub.box(); b[1] < held[1] {
				sub = s
			}
		}
	}
	return title, sub
}

// placeholderXML writes one placeholder shape of a layout that looks like the frame it was taken from.
func (s *cvShape) placeholderXML(id int, name, ph, prompt string) string {
	b, _ := s.box()
	l := s.look()
	insets := ""
	for _, v := range []struct {
		name string
		val  *int
	}{{"lIns", s.Body.Pr.L}, {"tIns", s.Body.Pr.T}, {"rIns", s.Body.Pr.R}, {"bIns", s.Body.Pr.B}} {
		if v.val != nil {
			insets += fmt.Sprintf(` %s="%d"`, v.name, *v.val)
		}
	}
	anchor := ""
	if s.Body.Pr.Anchor != "" {
		anchor = ` anchor="` + s.Body.Pr.Anchor + `"`
	}
	algn := ""
	if l.algn != "" {
		algn = ` algn="` + l.algn + `"`
	}
	def := ""
	if l.size > 0 {
		def += ` sz="` + strconv.Itoa(int(l.size*100+0.5)) + `"`
	}
	if l.bold {
		def += ` b="1"`
	}
	inner := l.fill
	if l.face != "" {
		f := escapeXML(l.face)
		inner += `<a:latin typeface="` + f + `"/><a:ea typeface="` + f + `"/>`
	}
	return `<p:sp><p:nvSpPr><p:cNvPr id="` + strconv.Itoa(id) + `" name="` + name + `"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr>` +
		`<p:nvPr><p:ph ` + ph + `/></p:nvPr></p:nvSpPr><p:spPr>` + xfrmXML(b[0], b[1], b[2], b[3]) +
		`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr><p:txBody><a:bodyPr wrap="square"` + insets + anchor + `><a:normAutofit/></a:bodyPr>` +
		`<a:lstStyle><a:lvl1pPr marL="0" indent="0"` + algn + `><a:buNone/><a:defRPr` + def + `>` + inner + `</a:defRPr></a:lvl1pPr></a:lstStyle>` +
		`<a:p><a:r><a:rPr lang="zh-CN" altLang="en-US"/><a:t>` + escapeXML(prompt) + `</a:t></a:r></a:p></p:txBody></p:sp>`
}

func (s *cvShape) tplPH(typ string, idx int, hasIdx bool) tplPH {
	b, _ := s.box()
	return tplPH{Type: typ, Idx: idx, HasIdx: hasIdx, X: b[0], Y: b[1], W: b[2], H: b[3], Geo: true, Styled: true, Size: s.look().size}
}

// promoteCover gives a cover layout without a title placeholder one, taken from the template's first sample slide.
func (t *template) promoteCover(pkg *pptxPackage) {
	c := t.cover
	if c == nil || c.titlePH() != nil || len(t.samples) == 0 || t.samples[0] != c.N {
		return
	}
	order := pkg.slideOrder()
	if len(order) == 0 {
		return
	}
	var doc struct {
		Shapes []cvShape `xml:"cSld>spTree>sp"`
	}
	if xml.Unmarshal(pkg.parts[order[0]], &doc) != nil {
		return
	}
	title, sub := coverFrames(doc.Shapes)
	if title == nil {
		return
	}
	part := fmt.Sprintf("ppt/slideLayouts/slideLayout%d.xml", c.N)
	src := string(pkg.parts[part])
	end := strings.LastIndex(src, "</p:spTree>")
	if end < 0 {
		return
	}
	id := 1
	for _, m := range layoutShapeIDRE.FindAllStringSubmatch(src, -1) {
		if n, _ := strconv.Atoi(m[1]); n > id {
			id = n
		}
	}
	add := title.placeholderXML(id+1, "Title Placeholder", `type="ctrTitle"`, "单击此处编辑标题")
	c.PH = append(c.PH, title.tplPH("ctrTitle", 0, false))
	if sub != nil {
		add += sub.placeholderXML(id+2, "Subtitle Placeholder", `type="subTitle" idx="1"`, "单击此处编辑副标题")
		c.PH = append(c.PH, sub.tplPH("subTitle", 1, true))
	}
	out := []byte(src[:end] + add + src[end:])
	pkg.parts[part] = out
	if t.parts != nil {
		t.parts[part] = out
	}
	if v := title.look().color; validBrand(v) {
		c.clr = v
		if t.brand == "" {
			t.brand = v
		}
	}
}
