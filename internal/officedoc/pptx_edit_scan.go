package officedoc

import (
	"bytes"
	"encoding/xml"
	"html"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// slideScan indexes a slide (or notes page) XML by byte offset so edits can be
// spliced into the original text. Nothing is re-serialised: attributes,
// namespaces and every element the scan does not care about survive verbatim.
type slideScan struct {
	src    []byte
	shapes []scanShape
	paras  []scanPara
}

type scanShape struct {
	kind       string // "sp", "pic", "frame"
	start, end int
	id         int
	name       string
	descr      string
	phType     string
	hasPh      bool
	paras      []int // indexes into slideScan.paras
	embed      string
	embedAt    [2]int // byte range of the r:embed value
	chartRID   string
	box        *scanBox
	blipFill   [2]int // byte range of <p:blipFill>…</p:blipFill>
}

// scanBox holds the byte ranges of the numbers in a:off / a:ext.
type scanBox struct {
	x, y, cx, cy     [2]int
	vx, vy, vcx, vcy int64
	hasOff, hasExt   bool
}

type scanPara struct {
	start, end int
	runs       []scanRun
}

type scanRun struct{ from, to int } // byte range of the text inside <a:t>

func (s *slideScan) runText(r scanRun) string {
	return html.UnescapeString(string(s.src[r.from:r.to]))
}

func (s *slideScan) paraText(i int) string {
	var b strings.Builder
	for _, r := range s.paras[i].runs {
		b.WriteString(s.runText(r))
	}
	return b.String()
}

var (
	embedAttrRE = regexp.MustCompile(`embed="([^"]*)"`)
	chartIDRE   = regexp.MustCompile(`(?:\br:)?id="([^"]*)"`)
	numAttrRE   = regexp.MustCompile(`\b(x|y|cx|cy)="(-?\d+)"`)
)

func scanSlide(src []byte) (*slideScan, error) {
	sc := &slideScan{src: src}
	dec := xml.NewDecoder(bytes.NewReader(src))
	type frame struct {
		local string
		shape int // enclosing shape when this element opened, -1 none
		para  int // enclosing paragraph when this element opened, -1 none
	}
	var stack []frame
	parent := func(n int) string {
		if len(stack) >= n {
			return stack[len(stack)-n].local
		}
		return ""
	}
	curShape, curPara := -1, -1
	for {
		before := int(dec.InputOffset())
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		after := int(dec.InputOffset())
		switch t := tok.(type) {
		case xml.StartElement:
			local := t.Name.Local
			raw := src[before:after]
			fr := frame{local: local, shape: curShape, para: curPara}
			switch local {
			case "sp", "pic", "graphicFrame":
				kind := map[string]string{"sp": "sp", "pic": "pic", "graphicFrame": "frame"}[local]
				sc.shapes = append(sc.shapes, scanShape{kind: kind, start: before, id: -1})
				curShape = len(sc.shapes) - 1
			case "cNvPr":
				if curShape >= 0 && sc.shapes[curShape].id < 0 {
					for _, a := range t.Attr {
						switch a.Name.Local {
						case "id":
							sc.shapes[curShape].id, _ = strconv.Atoi(a.Value)
						case "name":
							sc.shapes[curShape].name = a.Value
						case "descr":
							sc.shapes[curShape].descr = a.Value
						}
					}
				}
			case "ph":
				if curShape >= 0 {
					sh := &sc.shapes[curShape]
					sh.hasPh, sh.phType = true, "obj"
					for _, a := range t.Attr {
						if a.Name.Local == "type" {
							sh.phType = a.Value
						}
					}
				}
			case "blipFill":
				if curShape >= 0 && sc.shapes[curShape].kind == "pic" {
					sc.shapes[curShape].blipFill[0] = before
				}
			case "blip":
				if curShape >= 0 {
					if m := embedAttrRE.FindSubmatchIndex(raw); m != nil {
						sh := &sc.shapes[curShape]
						sh.embed = string(raw[m[2]:m[3]])
						sh.embedAt = [2]int{before + m[2], before + m[3]}
					}
				}
			case "chart":
				if curShape >= 0 && sc.shapes[curShape].kind == "frame" {
					if m := chartIDRE.FindSubmatch(raw); m != nil {
						sc.shapes[curShape].chartRID = string(m[1])
					}
				}
			case "off", "ext":
				if curShape >= 0 && sc.shapes[curShape].kind == "pic" && parent(1) == "xfrm" {
					sh := &sc.shapes[curShape]
					if sh.box == nil {
						sh.box = &scanBox{}
					}
					for _, m := range numAttrRE.FindAllSubmatchIndex(raw, -1) {
						key := string(raw[m[2]:m[3]])
						rng := [2]int{before + m[4], before + m[5]}
						val, _ := strconv.ParseInt(string(raw[m[4]:m[5]]), 10, 64)
						switch key {
						case "x":
							sh.box.x, sh.box.vx, sh.box.hasOff = rng, val, true
						case "y":
							sh.box.y, sh.box.vy = rng, val
						case "cx":
							sh.box.cx, sh.box.vcx, sh.box.hasExt = rng, val, true
						case "cy":
							sh.box.cy, sh.box.vcy = rng, val
						}
					}
				}
			case "p":
				sc.paras = append(sc.paras, scanPara{start: before})
				curPara = len(sc.paras) - 1
				if curShape >= 0 {
					sc.shapes[curShape].paras = append(sc.shapes[curShape].paras, curPara)
				}
			case "t":
				if parent(1) == "r" && curPara >= 0 {
					sc.paras[curPara].runs = append(sc.paras[curPara].runs, scanRun{from: after, to: after})
				}
			}
			stack = append(stack, fr)
		case xml.EndElement:
			if len(stack) == 0 {
				continue
			}
			fr := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			switch fr.local {
			case "sp", "pic", "graphicFrame":
				sc.shapes[curShape].end = after
				curShape = fr.shape
			case "blipFill":
				if curShape >= 0 && sc.shapes[curShape].kind == "pic" {
					sc.shapes[curShape].blipFill[1] = after
				}
			case "p":
				sc.paras[curPara].end = after
				curPara = fr.para
			case "t":
				if parent(1) == "r" && fr.para >= 0 && len(sc.paras[fr.para].runs) > 0 {
					runs := sc.paras[fr.para].runs
					runs[len(runs)-1].to = before
				}
			}
		}
	}
	return sc, nil
}

// textEdit replaces src[from:to].
type textEdit struct {
	from, to int
	with     string
}

// splice applies non-overlapping edits.
func splice(src []byte, edits []textEdit) []byte {
	sort.Slice(edits, func(i, j int) bool { return edits[i].from < edits[j].from })
	var out bytes.Buffer
	out.Grow(len(src))
	last := 0
	for _, e := range edits {
		out.Write(src[last:e.from])
		out.WriteString(e.with)
		last = e.to
	}
	out.Write(src[last:])
	return out.Bytes()
}
