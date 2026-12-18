package officedoc

import (
	"errors"
	"fmt"
	"strings"
)

// The contents page: the heading ("目录") big at the left, and at the right one
// white pill per entry with a numbered blue disc, like the contents page of a
// company deck. The entries are the bullets of the slide.

const (
	agendaMin, agendaMax = 2, 6
	agendaGap            = 0.22
	agendaTop, agendaBot = 1.0, 1.3 // clear of a logo at the top and of the art at the foot of a template page
)

// pageSize is the slide size in inches: the template's, or ours.
func (d *deck) pageSize() (w, h float64) {
	if d.tpl != nil {
		return d.tpl.w, d.tpl.h
	}
	return slideW, slideH
}

// styled adds a shape with a gradient or shadow, which boxOpts cannot say; the text, when there is any, sits in it.
func (s *sb) styled(name, prst, fill, line, effects string, x, y, w, h float64, ps []para, adj int) {
	if line == "" {
		line = `<a:ln><a:noFill/></a:ln>`
	}
	id := s.id()
	av := ""
	if adj > 0 {
		av = fmt.Sprintf(`<a:gd name="adj" fmla="val %d"/>`, adj)
	}
	fmt.Fprintf(&s.shapes, `<p:sp><p:nvSpPr><p:cNvPr id="%d" name="%s"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr>%s<a:prstGeom prst="%s"><a:avLst>%s</a:avLst></a:prstGeom>%s%s%s</p:spPr>`,
		id, escapeXML(name), xfrmXML(x, y, w, h), prst, av, fill, line, effects)
	if len(ps) > 0 {
		s.shapes.WriteString(`<p:txBody><a:bodyPr wrap="none" lIns="0" tIns="0" rIns="0" bIns="0" rtlCol="0" anchor="ctr"><a:noAutofit/></a:bodyPr><a:lstStyle/>`)
		for _, p := range ps {
			s.shapes.WriteString(s.d.paraXML(p, s.d.pal.Accent))
		}
		s.shapes.WriteString(`</p:txBody>`)
	}
	s.shapes.WriteString(`</p:sp>`)
}

func gradFill(from, to string) string {
	return `<a:gradFill rotWithShape="1"><a:gsLst><a:gs pos="0"><a:srgbClr val="` + from + `"/></a:gs><a:gs pos="100000"><a:srgbClr val="` + to +
		`"/></a:gs></a:gsLst><a:lin ang="2700000" scaled="0"/></a:gradFill>`
}

const softShadow = `<a:effectLst><a:outerShdw blurRad="190500" dist="63500" dir="5400000" algn="t" rotWithShape="0"><a:srgbClr val="000000"><a:alpha val="14000"/></a:srgbClr></a:outerShdw></a:effectLst>`

func (d *deck) agendaSlide(in pptxSlideIn) (*slide, error) {
	var items []string
	for _, raw := range in.Bullets {
		if t := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(raw), "-•· ")); t != "" {
			items = append(items, t)
		}
	}
	if len(items) < agendaMin || len(items) > agendaMax {
		return nil, fmt.Errorf("agenda needs %d to %d entries in bullets, got %d", agendaMin, agendaMax, len(items))
	}
	if strings.TrimSpace(in.Title) == "" {
		return nil, errors.New("title is required")
	}
	var s *sb
	if d.tpl != nil {
		s = d.newSlide(d.curTpl.N)
	} else {
		s = d.newSlide(layoutTitleOnly)
		s.footer()
	}
	s.notes, s.title = in.Notes, in.Title
	w, h := d.pageSize()

	// The heading at the left, with a ring and arrow under it.
	headW := 0.16 * w
	headX, headY := 0.07*w, h*0.4
	tb := textBlock{widthIn: headW, heightIn: 1.0, insetX: 0.05, insetY: 0.03}
	ps, _, ok := fitParas(tb, []float64{40, 36, 32, 28, 24}, func(sz float64) []para {
		return []para{{text: in.Title, size: sz, bold: true, color: d.pal.Secondary}}
	})
	if !ok {
		var cut string
		ps, cut = clampParas(tb, ps)
		d.spill(s, "标题", cut)
	}
	s.box(headX, headY-0.5, headW, 1.0, ps, boxOpts{name: "Title", ph: `type="title"`, anchor: "ctr", insetX: 0.05, insetY: 0.03})
	ring := 0.5
	s.styled("Agenda ring", "ellipse", `<a:noFill/>`, `<a:ln w="19050"><a:solidFill><a:srgbClr val="`+d.pal.Secondary+`"/></a:solidFill></a:ln>`, "", headX+0.05, headY+0.7, ring, ring, nil, 0)
	s.styled("Agenda arrow", "rightArrow", fillXML(d.pal.Secondary, 0), "", "", headX+0.05+ring*0.25, headY+0.7+ring*0.3, ring*0.5, ring*0.4, nil, 0)

	// One pill per entry, the block centred between the logo and the foot of the page.
	n := len(items)
	areaH := h - agendaTop - agendaBot
	pillH := min(1.05, (areaH-agendaGap*float64(n-1))/float64(n))
	top := agendaTop + (areaH-(float64(n)*pillH+agendaGap*float64(n-1)))/2
	pillX, pillW := 0.25*w, 0.55*w
	disc := pillH * 0.72
	textX := pillX + pillH*0.2 + disc + 0.3
	body := textBlock{widthIn: pillX + pillW - textX - 0.3, heightIn: pillH, insetX: 0.05, insetY: 0.05}
	texts := make([][]para, n)
	size := 22.0
	for _, it := range items {
		_, sz, _ := fitParas(body, []float64{22, 20, 18, 16, 14}, func(sz float64) []para { return []para{{text: it, size: sz, bold: true}} })
		size = min(size, sz)
	}
	for i, it := range items {
		var cut string
		texts[i], cut = clampParas(body, []para{{text: it, size: size, bold: true, color: d.pal.Text}})
		d.spill(s, fmt.Sprintf("第 %d 条", i+1), cut)
	}
	for i := range items {
		y := top + float64(i)*(pillH+agendaGap)
		s.styled(fmt.Sprintf("Agenda pill %d", i+1), "roundRect", fillXML("FFFFFF", 0), "", softShadow, pillX, y, pillW, pillH, nil, 50000)
		s.styled(fmt.Sprintf("Agenda number %d", i+1), "ellipse", gradFill(d.pal.Secondary, d.pal.Primary), "", "",
			pillX+pillH*0.2, y+(pillH-disc)/2, disc, disc, []para{{text: fmt.Sprintf("%02d", i+1), size: 20, bold: true, color: "FFFFFF", align: "ctr"}}, 0)
		s.box(textX, y, body.widthIn+0.1, pillH, texts[i], boxOpts{name: fmt.Sprintf("Agenda entry %d", i+1), anchor: "ctr", insetX: 0.05, insetY: 0.05})
	}
	return s.finish(), nil
}
