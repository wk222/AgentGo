package officedoc

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"image"
	_ "image/jpeg" // picture sizes are read from the image headers
	_ "image/png"
	"io"
	"math"
	"strings"
)

// The checks in the pptx_quality_*.go files measure a finished deck with arithmetic only: shape boxes, picture
// headers, resolved colours and font sizes. They are the rulers the baseline scores with, and the same functions
// can warn while a deck is being made. Each returns the problems it found, empty when there are none; anything it
// could not measure is counted in qDeck.unmeasured rather than passed or failed.

// qFinding is one problem on one slide.
type qFinding struct {
	Slide int
	Msg   string
}

// String names the slide; a finding about the whole deck has Slide 0 and says only what it found.
func (f qFinding) String() string {
	if f.Slide == 0 {
		return f.Msg
	}
	return fmt.Sprintf("slide %d: %s", f.Slide, f.Msg)
}

func qSummary(fs []qFinding, max int) string {
	var out []string
	for i, f := range fs {
		if i == max {
			out = append(out, fmt.Sprintf("and %d more", len(fs)-max))
			break
		}
		out = append(out, f.String())
	}
	return strings.Join(out, "; ")
}

// qBox is a shape box in pixels of a 1280 pixel wide slide, the unit inspect_pptx styles reports.
type qBox struct{ x, y, w, h float64 }

func (b qBox) area() float64 { return b.w * b.h }

func (b qBox) centre() (float64, float64) { return b.x + b.w/2, b.y + b.h/2 }

func (b qBox) contains(x, y float64) bool {
	return x >= b.x && x <= b.x+b.w && y >= b.y && y <= b.y+b.h
}

func overlapArea(a, b qBox) float64 {
	w := math.Min(a.x+a.w, b.x+b.w) - math.Max(a.x, b.x)
	h := math.Min(a.y+a.h, b.y+b.h) - math.Max(a.y, b.y)
	if w <= 0 || h <= 0 {
		return 0
	}
	return w * h
}

func parseBoxPx(s string) (qBox, bool) {
	var x, y, w, h int
	if _, err := fmt.Sscanf(s, "x=%d y=%d w=%d h=%d", &x, &y, &w, &h); err != nil || w <= 0 || h <= 0 {
		return qBox{}, false
	}
	return qBox{float64(x), float64(y), float64(w), float64(h)}, true
}

// qShape is one styled shape with its box parsed.
type qShape struct {
	pptxShapeStyle
	box    qBox
	hasBox bool
}

// text is every run of the shape, joined.
func (s qShape) text() string {
	var b strings.Builder
	for _, p := range s.Paras {
		for _, r := range p.Runs {
			b.WriteString(r.Text)
		}
	}
	return strings.TrimSpace(b.String())
}

// hero reports a cover, section or closing slide: it has a centred title and is meant to be sparse.
func (s qSlide) hero() bool {
	for _, sh := range s.shapes {
		if sh.Placeholder == "ctrTitle" {
			return true
		}
	}
	return false
}

func (s qShape) isTitle() bool { return s.Placeholder == "title" || s.Placeholder == "ctrTitle" }

// isChrome is the footer, slide number and decoration a layout adds: not content the audience reads.
func (s qShape) isChrome() bool {
	n := strings.ToLower(s.Name)
	return strings.HasPrefix(n, "deco") || n == "footer" || n == "slide number" || s.Placeholder == "sldNum" || s.Placeholder == "ftr"
}

// qPic is a picture with what it shows: the box it is drawn in and the part of the source it shows.
type qPic struct {
	name           string
	box            qBox
	hasBox         bool
	srcW, srcH     int     // pixels of the source image; 0 when it could not be read
	l, t, r, b     float64 // srcRect crop as fractions
	grouped        bool    // inside a group: its box is not measured
	alt            string
	media          string
	unreadableNote string
}

type qSlide struct {
	n      int
	part   string
	shapes []qShape
	pics   []qPic
	// bg is the page colour as #RRGGBB, "" when it is a gradient, a picture or could not be resolved; then bgGrad or
	// bgPicture says which of the first two it is. page is the slide in the same pixels as the shapes.
	bg        string
	bgGrad    *qGrad
	bgPicture bool
	page      qBox
	// partial is set when slideStyles left shapes out, so what is measured is not the whole slide.
	partial bool
}

type qDeck struct {
	slideW, slideH float64
	slides         []qSlide
	unmeasured     int
	// notMeasured says where the text sits on a picture, whose colour is not known; colorProblems fills it in.
	notMeasured []qFinding
}

func (d *qDeck) hasPictures() bool {
	for _, s := range d.slides {
		if len(s.pics) > 0 {
			return true
		}
	}
	return false
}

type qGroupTree struct {
	Pics   []qXPic      `xml:"pic"`
	Groups []qGroupTree `xml:"grpSp"`
}

type qXPic struct {
	NV    stNV   `xml:"nvPicPr"`
	SpPr  stSpPr `xml:"spPr"`
	Embed struct {
		ID string `xml:"embed,attr"`
	} `xml:"blipFill>blip"`
	Src *struct {
		L int `xml:"l,attr"`
		T int `xml:"t,attr"`
		R int `xml:"r,attr"`
		B int `xml:"b,attr"`
	} `xml:"blipFill>srcRect"`
}

// analyzeDeck reads a deck once for all checks.
func analyzeDeck(data []byte) (*qDeck, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	pkg, err := pptxFromZip(zr.File, "the deck")
	if err != nil {
		return nil, err
	}
	media := map[string]*zip.File{}
	for _, f := range zr.File {
		media[f.Name] = f
	}
	w, h := pkg.slideSize()
	d := &qDeck{slideW: w, slideH: h}
	for i, part := range pkg.slideOrder() {
		s := qSlide{n: i + 1, part: part}
		styles, notes := pkg.slideStyles(part, w)
		s.partial = len(notes) > 0
		for _, st := range styles {
			q := qShape{pptxShapeStyle: st}
			q.box, q.hasBox = parseBoxPx(st.BoxPx)
			s.shapes = append(s.shapes, q)
		}
		var doc struct {
			Tree struct {
				Pics   []qXPic      `xml:"pic"`
				Groups []qGroupTree `xml:"grpSp"`
			} `xml:"cSld>spTree"`
		}
		if xml.Unmarshal(pkg.parts[part], &doc) == nil {
			scale := 1280 / w
			add := func(p qXPic, grouped bool) {
				s.pics = append(s.pics, d.readPic(pkg, part, media, p, scale, grouped))
			}
			for _, p := range doc.Tree.Pics {
				add(p, false)
			}
			var walk func(gs []qGroupTree)
			walk = func(gs []qGroupTree) {
				for _, g := range gs {
					for _, p := range g.Pics {
						add(p, true)
					}
					walk(g.Groups)
				}
			}
			walk(doc.Tree.Groups)
		}
		bg := pageBackground(pkg, part, w)
		s.bg, s.bgGrad, s.bgPicture, s.page = bg.color, bg.grad, bg.picture, qBox{0, 0, 1280, 1280 * h / w}
		d.slides = append(d.slides, s)
	}
	return d, nil
}

func (d *qDeck) readPic(pkg *pptxPackage, slidePart string, files map[string]*zip.File, p qXPic, scale float64, grouped bool) qPic {
	q := qPic{name: p.NV.C.Name, alt: p.NV.C.Descr, grouped: grouped}
	if bx, by, bw, bh, ok := p.SpPr.Xfrm.box(); ok {
		q.box, q.hasBox = qBox{bx * scale, by * scale, bw * scale, bh * scale}, !grouped
	}
	if p.Src != nil {
		q.l, q.t, q.r, q.b = float64(p.Src.L)/100000, float64(p.Src.T)/100000, float64(p.Src.R)/100000, float64(p.Src.B)/100000
	}
	for _, rel := range pkg.rels(slidePart) {
		if rel.ID != p.Embed.ID {
			continue
		}
		q.media = rel.Target
		f := files[rel.Target]
		if f == nil {
			q.unreadableNote = "the picture file is missing from the package"
			return q
		}
		rc, err := f.Open()
		if err != nil {
			q.unreadableNote = err.Error()
			return q
		}
		cfg, _, err := image.DecodeConfig(io.LimitReader(rc, 1<<20))
		rc.Close()
		if err != nil || cfg.Width == 0 || cfg.Height == 0 {
			q.unreadableNote = "the picture format is not PNG or JPEG"
			return q
		}
		q.srcW, q.srcH = cfg.Width, cfg.Height
	}
	return q
}
