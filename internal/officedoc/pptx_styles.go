package officedoc

// inspect_pptx with styles=true reports what a slide looks like, not only what
// it says. Every value is resolved along the chain a renderer follows — the
// shape itself, the placeholder it inherits from on its layout, the master and
// the theme — so a deck that leaves its whole look to the template still
// answers with real numbers instead of "unknown".

import (
	"encoding/xml"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

const (
	maxStyledShapes = 60
	maxRunsPerShape = 60
	maxRunText      = 60
)

// --- what the model sees ---

type pptxRunStyle struct {
	Text   string  `json:"text,omitempty"`
	SizePt float64 `json:"size_pt,omitempty"`
	Bold   bool    `json:"bold,omitempty"`
	Italic bool    `json:"italic,omitempty"`
	Color  string  `json:"color,omitempty"`
	Font   string  `json:"font,omitempty"`
	EAFont string  `json:"ea_font,omitempty"`
}

type pptxParaStyle struct {
	Level  int            `json:"level,omitempty"`
	Align  string         `json:"align,omitempty"`
	Bullet bool           `json:"bullet,omitempty"`
	Runs   []pptxRunStyle `json:"runs,omitempty"`
}

type pptxShapeStyle struct {
	Name        string          `json:"name"`
	Kind        string          `json:"kind"`
	Placeholder string          `json:"placeholder,omitempty"`
	BoxPx       string          `json:"box_px,omitempty"`
	BoxFrom     string          `json:"box_from,omitempty"`
	Geometry    string          `json:"geometry,omitempty"`
	Fill        string          `json:"fill,omitempty"`
	Line        string          `json:"line,omitempty"`
	Paras       []pptxParaStyle `json:"paras,omitempty"`

	// What a reader of the colours needs and the JSON does not carry: how see-through the solid fill is (0 = opaque, as
	// written without an alpha) and the gradient that fills the shape when it has no solid fill.
	fillAlpha float64
	grad      *qGrad
	// id is the shape's id on its slide and widthIn, heightIn its size where that is known (0 otherwise).
	id                int
	widthIn, heightIn float64
}

// qGrad is a gradient fill: linear at deg (clockwise from the x axis) or radial.
type qGrad struct {
	stops  []gradStop
	radial bool
	deg    float64
}

// --- XML of the parts a style comes from (namespace-agnostic) ---

type stVal struct {
	Val int `xml:"val,attr"`
}

type stClr struct {
	Val    string `xml:"val,attr"`
	LumMod *stVal `xml:"lumMod"`
	LumOff *stVal `xml:"lumOff"`
	Tint   *stVal `xml:"tint"`
	Shade  *stVal `xml:"shade"`
	Alpha  *stVal `xml:"alpha"`
}

type stFill struct {
	Srgb   *stClr    `xml:"srgbClr"`
	Scheme *stClr    `xml:"schemeClr"`
	NoFill *struct{} `xml:"noFill"`
}

type stFace struct {
	Typeface string `xml:"typeface,attr"`
}

type stRPr struct {
	Sz    int     `xml:"sz,attr"`
	B     string  `xml:"b,attr"`
	I     string  `xml:"i,attr"`
	Fill  *stFill `xml:"solidFill"`
	Latin *stFace `xml:"latin"`
	EA    *stFace `xml:"ea"`
}

type stPPr struct {
	Lvl    int       `xml:"lvl,attr"`
	Algn   string    `xml:"algn,attr"`
	BuChar *struct{} `xml:"buChar"`
	BuNone *struct{} `xml:"buNone"`
	DefRPr *stRPr    `xml:"defRPr"`
}

type stLvl struct {
	XMLName xml.Name
	Algn    string    `xml:"algn,attr"`
	BuChar  *struct{} `xml:"buChar"`
	BuNone  *struct{} `xml:"buNone"`
	DefRPr  *stRPr    `xml:"defRPr"`
}

type stLst struct {
	Lvls []stLvl `xml:",any"`
}

// lvl returns the properties of the n-th outline level (1-based).
func (l *stLst) lvl(n int) *stLvl {
	if l == nil || n < 1 {
		return nil
	}
	want := "lvl" + strconv.Itoa(n) + "pPr"
	for i := range l.Lvls {
		if l.Lvls[i].XMLName.Local == want {
			return &l.Lvls[i]
		}
	}
	return nil
}

type stRun struct {
	XMLName xml.Name
	T       string `xml:"t"`
	RPr     *stRPr `xml:"rPr"`
}

type stPara struct {
	PPr  *stPPr  `xml:"pPr"`
	Runs []stRun `xml:",any"`
}

type stBody struct {
	Lst   *stLst   `xml:"lstStyle"`
	Paras []stPara `xml:"p"`
}

type stOff struct {
	X int64 `xml:"x,attr"`
	Y int64 `xml:"y,attr"`
}

type stExt struct {
	Cx int64 `xml:"cx,attr"`
	Cy int64 `xml:"cy,attr"`
}

type stXfrm struct {
	Off   stOff `xml:"off"`
	Ext   stExt `xml:"ext"`
	ChOff stOff `xml:"chOff"`
	ChExt stExt `xml:"chExt"`
	Rot   int64 `xml:"rot,attr"`
}

func (x *stXfrm) box() (bx, by, bw, bh float64, ok bool) {
	if x == nil || (x.Ext.Cx == 0 && x.Ext.Cy == 0) {
		return 0, 0, 0, 0, false
	}
	return inches(x.Off.X), inches(x.Off.Y), inches(x.Ext.Cx), inches(x.Ext.Cy), true
}

type stPh struct {
	Type string `xml:"type,attr"`
	Idx  *int   `xml:"idx,attr"`
}

type stNV struct {
	C struct {
		ID    int    `xml:"id,attr"`
		Name  string `xml:"name,attr"`
		Descr string `xml:"descr,attr"`
	} `xml:"cNvPr"`
	Ph *stPh `xml:"nvPr>ph"`
}

type stLine struct {
	W    int64   `xml:"w,attr"`
	Fill *stFill `xml:"solidFill"`
}

type stSpPr struct {
	Xfrm *stXfrm `xml:"xfrm"`
	Prst *struct {
		Prst string `xml:"prst,attr"`
	} `xml:"prstGeom"`
	Fill *stFill `xml:"solidFill"`
	Grad *stGrad `xml:"gradFill"`
	Ln   *stLine `xml:"ln"`
}

// stGrad is a gradient fill: its stops, and the angle of a linear one.
type stGrad struct {
	Stops []struct {
		Pos    int    `xml:"pos,attr"`
		Srgb   *stClr `xml:"srgbClr"`
		Scheme *stClr `xml:"schemeClr"`
	} `xml:"gsLst>gs"`
	Lin *struct {
		Ang int `xml:"ang,attr"`
	} `xml:"lin"`
	Path *struct{} `xml:"path"`
}

type stShape struct {
	NV   stNV    `xml:"nvSpPr"`
	SpPr stSpPr  `xml:"spPr"`
	Body *stBody `xml:"txBody"`
}

type stPic struct {
	NV   stNV   `xml:"nvPicPr"`
	SpPr stSpPr `xml:"spPr"`
}

type stFrame struct {
	NV    stNV    `xml:"nvGraphicFramePr"`
	Xfrm  *stXfrm `xml:"xfrm"`
	Chart *struct {
		ID string `xml:"id,attr"`
	} `xml:"graphic>graphicData>chart"`
	Table *struct{} `xml:"graphic>graphicData>tbl"`
}

type stGroup struct {
	NV     stNV      `xml:"nvGrpSpPr"`
	Xfrm   *stXfrm   `xml:"grpSpPr>xfrm"`
	Shapes []stShape `xml:"sp"`
	Pics   []stPic   `xml:"pic"`
	Frames []stFrame `xml:"graphicFrame"`
	Groups []stGroup `xml:"grpSp"`
}

type stTree struct {
	Shapes []stShape `xml:"sp"`
	Pics   []stPic   `xml:"pic"`
	Frames []stFrame `xml:"graphicFrame"`
	Groups []stGroup `xml:"grpSp"`
}

// stPart is a slide, a layout or a master: the same tree, plus what only the
// master carries (the colour map and the text styles every placeholder falls
// back to).
type stPart struct {
	Tree   stTree `xml:"cSld>spTree"`
	ClrMap *struct {
		Bg1      string `xml:"bg1,attr"`
		Tx1      string `xml:"tx1,attr"`
		Bg2      string `xml:"bg2,attr"`
		Tx2      string `xml:"tx2,attr"`
		Accent1  string `xml:"accent1,attr"`
		Accent2  string `xml:"accent2,attr"`
		Accent3  string `xml:"accent3,attr"`
		Accent4  string `xml:"accent4,attr"`
		Accent5  string `xml:"accent5,attr"`
		Accent6  string `xml:"accent6,attr"`
		Hlink    string `xml:"hlink,attr"`
		FolHlink string `xml:"folHlink,attr"`
	} `xml:"clrMap"`
	TxStyles *struct {
		Title *stLst `xml:"titleStyle"`
		Body  *stLst `xml:"bodyStyle"`
		Other *stLst `xml:"otherStyle"`
	} `xml:"txStyles"`
}

type stClrBox struct {
	Srgb *stClr `xml:"srgbClr"`
	Sys  *struct {
		Val     string `xml:"val,attr"`
		LastClr string `xml:"lastClr,attr"`
	} `xml:"sysClr"`
}

type stFontSet struct {
	Latin stFace `xml:"latin"`
	EA    stFace `xml:"ea"`
	CS    stFace `xml:"cs"`
}

type stTheme struct {
	Clr struct {
		Dk1      stClrBox `xml:"dk1"`
		Lt1      stClrBox `xml:"lt1"`
		Dk2      stClrBox `xml:"dk2"`
		Lt2      stClrBox `xml:"lt2"`
		Accent1  stClrBox `xml:"accent1"`
		Accent2  stClrBox `xml:"accent2"`
		Accent3  stClrBox `xml:"accent3"`
		Accent4  stClrBox `xml:"accent4"`
		Accent5  stClrBox `xml:"accent5"`
		Accent6  stClrBox `xml:"accent6"`
		Hlink    stClrBox `xml:"hlink"`
		FolHlink stClrBox `xml:"folHlink"`
	} `xml:"themeElements>clrScheme"`
	Font struct {
		Major stFontSet `xml:"majorFont"`
		Minor stFontSet `xml:"minorFont"`
	} `xml:"themeElements>fontScheme"`
}

// --- resolving ---

// stTf maps a child coordinate space onto the slide: p_out = p_in*s + o.
type stTf struct {
	ox, oy, sx, sy float64
	lossy          bool // a rotated group: children cannot be placed
}

func identityTf() stTf { return stTf{sx: 1, sy: 1} }

func (t stTf) mapBox(x, y, w, h float64) (float64, float64, float64, float64) {
	return x*t.sx + t.ox, y*t.sy + t.oy, w * t.sx, h * t.sy
}

func groupTf(parent stTf, g *stXfrm) stTf {
	if g == nil || g.ChExt.Cx == 0 || g.ChExt.Cy == 0 {
		return parent
	}
	if g.Rot != 0 {
		return stTf{lossy: true}
	}
	sx := float64(g.Ext.Cx) / float64(g.ChExt.Cx)
	sy := float64(g.Ext.Cy) / float64(g.ChExt.Cy)
	cx := float64(g.Off.X) - float64(g.ChOff.X)*sx
	cy := float64(g.Off.Y) - float64(g.ChOff.Y)*sy
	return stTf{
		sx: sx * parent.sx,
		sy: sy * parent.sy,
		ox: cx*parent.sx + parent.ox,
		oy: cy*parent.sy + parent.oy,
	}
}

type stResolver struct {
	pkg     *pptxPackage
	pxPerIn float64
	layout  *stPart
	master  *stPart
	theme   *stTheme
	clrMap  map[string]string
	defTx   *stLst
	dropped int // text runs left out because a shape has more than maxRunsPerShape
}

func newStyleResolver(pkg *pptxPackage, slidePart string, slideWIn float64) *stResolver {
	r := &stResolver{pkg: pkg, pxPerIn: 1280 / slideWIn, clrMap: map[string]string{
		"bg1": "lt1", "tx1": "dk1", "bg2": "lt2", "tx2": "dk2",
	}}
	for _, rel := range pkg.rels(slidePart) {
		if !strings.HasSuffix(rel.Type, "/slideLayout") {
			continue
		}
		var d stPart
		if xml.Unmarshal(pkg.parts[rel.Target], &d) == nil {
			r.layout = &d
		}
		for _, lr := range pkg.rels(rel.Target) {
			if !strings.HasSuffix(lr.Type, "/slideMaster") {
				continue
			}
			var m stPart
			if xml.Unmarshal(pkg.parts[lr.Target], &m) == nil {
				r.master = &m
				if m.ClrMap != nil {
					r.clrMap = map[string]string{
						"bg1": m.ClrMap.Bg1, "tx1": m.ClrMap.Tx1, "bg2": m.ClrMap.Bg2, "tx2": m.ClrMap.Tx2,
						"accent1": m.ClrMap.Accent1, "accent2": m.ClrMap.Accent2, "accent3": m.ClrMap.Accent3,
						"accent4": m.ClrMap.Accent4, "accent5": m.ClrMap.Accent5, "accent6": m.ClrMap.Accent6,
						"hlink": m.ClrMap.Hlink, "folHlink": m.ClrMap.FolHlink,
					}
				}
			}
			for _, tr := range pkg.rels(lr.Target) {
				if strings.HasSuffix(tr.Type, "/theme") {
					r.theme = parseTheme(pkg.parts[tr.Target])
				}
			}
		}
	}
	if r.theme == nil {
		r.theme = parseTheme(pkg.parts[firstThemePart(pkg)])
	}
	var pres struct {
		DefTx *stLst `xml:"defaultTextStyle"`
	}
	if xml.Unmarshal(pkg.parts["ppt/presentation.xml"], &pres) == nil {
		r.defTx = pres.DefTx
	}
	return r
}

func parseTheme(data []byte) *stTheme {
	if len(data) == 0 {
		return nil
	}
	var t stTheme
	if xml.Unmarshal(data, &t) != nil {
		return nil
	}
	return &t
}

func firstThemePart(pkg *pptxPackage) string {
	var names []string
	for n := range pkg.parts {
		if strings.HasPrefix(n, "ppt/theme/theme") && strings.HasSuffix(n, ".xml") {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	return names[0]
}

func samePH(a, b *stPh) bool {
	if a == nil || b == nil {
		return false
	}
	if a.Idx != nil && b.Idx != nil {
		return *a.Idx == *b.Idx
	}
	return a.Type == b.Type || phKey(a.Type) == phKey(b.Type)
}

func findPH(t *stTree, ph *stPh) *stShape {
	if t == nil || ph == nil {
		return nil
	}
	for i := range t.Shapes {
		if samePH(t.Shapes[i].NV.Ph, ph) {
			return &t.Shapes[i]
		}
	}
	return nil
}

func (r *stResolver) layoutPH(ph *stPh) *stShape {
	if r.layout == nil {
		return nil
	}
	return findPH(&r.layout.Tree, ph)
}

func (r *stResolver) masterPH(ph *stPh) *stShape {
	if r.master == nil {
		return nil
	}
	return findPH(&r.master.Tree, ph)
}

func phLabel(ph *stPh) string {
	if ph == nil {
		return ""
	}
	name := ph.Type
	if name == "" {
		name = "object"
	}
	if ph.Idx != nil {
		name += "#" + strconv.Itoa(*ph.Idx)
	}
	return name
}

func (r *stResolver) px(v float64) int { return int(math.Round(v * r.pxPerIn)) }

func (r *stResolver) boxPx(x, y, w, h float64) string {
	return fmt.Sprintf("x=%d y=%d w=%d h=%d", r.px(x), r.px(y), r.px(w), r.px(h))
}

// boxOf resolves where a shape sits: its own transform, else the placeholder it
// inherits from on the layout, else the one on the master.
func (r *stResolver) boxOf(sp *stSpPr, ph *stPh) (x, y, w, h float64, from string) {
	if bx, by, bw, bh, ok := sp.Xfrm.box(); ok {
		return bx, by, bw, bh, "shape"
	}
	if lp := r.layoutPH(ph); lp != nil {
		if bx, by, bw, bh, ok := lp.SpPr.Xfrm.box(); ok {
			return bx, by, bw, bh, "layout"
		}
	}
	if mp := r.masterPH(ph); mp != nil {
		if bx, by, bw, bh, ok := mp.SpPr.Xfrm.box(); ok {
			return bx, by, bw, bh, "master"
		}
	}
	return 0, 0, 0, 0, ""
}

func (r *stResolver) color(f *stFill) string {
	if f == nil || f.NoFill != nil {
		return ""
	}
	var c *stClr
	base := ""
	switch {
	case f.Srgb != nil:
		c = f.Srgb
		base = strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(c.Val), "#"))
	case f.Scheme != nil:
		c = f.Scheme
		base = r.schemeColor(c.Val)
	default:
		return ""
	}
	if len(base) != 6 {
		return ""
	}
	return "#" + applyColorMods(base, c)
}

func (r *stResolver) schemeColor(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if m, ok := r.clrMap[name]; ok && m != "" {
		name = m
	}
	if r.theme == nil {
		return ""
	}
	var b stClrBox
	switch name {
	case "dk1":
		b = r.theme.Clr.Dk1
	case "lt1":
		b = r.theme.Clr.Lt1
	case "dk2":
		b = r.theme.Clr.Dk2
	case "lt2":
		b = r.theme.Clr.Lt2
	case "accent1":
		b = r.theme.Clr.Accent1
	case "accent2":
		b = r.theme.Clr.Accent2
	case "accent3":
		b = r.theme.Clr.Accent3
	case "accent4":
		b = r.theme.Clr.Accent4
	case "accent5":
		b = r.theme.Clr.Accent5
	case "accent6":
		b = r.theme.Clr.Accent6
	case "hlink":
		b = r.theme.Clr.Hlink
	case "folHlink":
		b = r.theme.Clr.FolHlink
	default:
		return "" // phClr and anything the theme does not define
	}
	switch {
	case b.Srgb != nil:
		return strings.ToUpper(strings.TrimSpace(b.Srgb.Val))
	case b.Sys != nil:
		return strings.ToUpper(strings.TrimSpace(b.Sys.LastClr))
	}
	return ""
}

// applyColorMods applies the tint, shade and luminance modifiers a colour
// carries, the way a renderer does.
func applyColorMods(hex string, c *stClr) string {
	r, g, b := hexRGB(hex)
	if c.Tint != nil {
		t := float64(c.Tint.Val) / 100000
		r, g, b = r+(255-r)*t, g+(255-g)*t, b+(255-b)*t
	}
	if c.Shade != nil {
		s := 1 - float64(c.Shade.Val)/100000
		r, g, b = r*s, g*s, b*s
	}
	if c.LumMod != nil || c.LumOff != nil {
		mod, off := 1.0, 0.0
		if c.LumMod != nil {
			mod = float64(c.LumMod.Val) / 100000
		}
		if c.LumOff != nil {
			off = float64(c.LumOff.Val) / 100000
		}
		h, s, l := rgbToHSL(r, g, b)
		r, g, b = hslToRGB(h, s, min(max(l*mod+off, 0), 1))
	}
	clamp := func(v float64) int { return int(math.Round(min(max(v, 0), 255))) }
	return fmt.Sprintf("%02X%02X%02X", clamp(r), clamp(g), clamp(b))
}

func rgbToHSL(r, g, b float64) (h, s, l float64) {
	r, g, b = r/255, g/255, b/255
	mx, mn := max(r, g, b), min(r, g, b)
	l = (mx + mn) / 2
	if mx == mn {
		return 0, 0, l
	}
	d := mx - mn
	if l > 0.5 {
		s = d / (2 - mx - mn)
	} else {
		s = d / (mx + mn)
	}
	switch mx {
	case r:
		h = (g - b) / d
		if g < b {
			h += 6
		}
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	return h * 60, s, l
}

func hslToRGB(h, s, l float64) (r, g, b float64) {
	if s == 0 {
		v := l * 255
		return v, v, v
	}
	q := l + s - l*s
	if l < 0.5 {
		q = l * (1 + s)
	}
	p := 2*l - q
	hk := h / 360
	conv := func(t float64) float64 {
		if t < 0 {
			t++
		}
		if t > 1 {
			t--
		}
		switch {
		case t < 1.0/6:
			return p + (q-p)*6*t
		case t < 0.5:
			return q
		case t < 2.0/3:
			return p + (q-p)*(2.0/3-t)*6
		}
		return p
	}
	return conv(hk+1.0/3) * 255, conv(hk) * 255, conv(hk-1.0/3) * 255
}

func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "on":
		return true
	}
	return false
}

// font resolves a typeface reference (+mj-lt and friends) through the theme.
func (r *stResolver) font(f *stFace, ea bool) string {
	if f == nil {
		return ""
	}
	t := strings.TrimSpace(f.Typeface)
	if t == "" {
		return ""
	}
	if !strings.HasPrefix(t, "+") || r.theme == nil {
		return t
	}
	major := strings.HasPrefix(t, "+mj")
	switch {
	case major && !ea:
		t = r.theme.Font.Major.Latin.Typeface
	case major && ea:
		t = r.theme.Font.Major.EA.Typeface
	case !major && !ea:
		t = r.theme.Font.Minor.Latin.Typeface
	default:
		t = r.theme.Font.Minor.EA.Typeface
	}
	return strings.TrimSpace(t)
}

func (r *stResolver) fillOf(sp *stSpPr, ph *stPh) string {
	for _, s := range []*stSpPr{sp, spOf(r.layoutPH(ph)), spOf(r.masterPH(ph))} {
		if s == nil || s.Fill == nil {
			continue
		}
		if s.Fill.NoFill != nil {
			return "none"
		}
		if c := r.color(s.Fill); c != "" {
			return c
		}
	}
	return ""
}

// alphaOf is how see-through a solid fill is: 0 when it is opaque.
func (r *stResolver) alphaOf(f *stFill) float64 {
	if f == nil {
		return 0
	}
	for _, c := range []*stClr{f.Srgb, f.Scheme} {
		if c != nil && c.Alpha != nil && c.Alpha.Val < 100000 {
			return float64(c.Alpha.Val) / 100000
		}
	}
	return 0
}

// gradOf reads a gradient fill; nil when it has no usable stop.
func (r *stResolver) gradOf(g *stGrad) *qGrad {
	if g == nil {
		return nil
	}
	out := &qGrad{radial: g.Path != nil}
	for _, s := range g.Stops {
		if c := r.color(&stFill{Srgb: s.Srgb, Scheme: s.Scheme}); c != "" {
			out.stops = append(out.stops, gradStop{pos: float64(s.Pos) / 100000, color: c})
		}
	}
	if g.Lin != nil {
		out.deg = float64(g.Lin.Ang) / 60000
	}
	if len(out.stops) == 0 {
		return nil
	}
	return out
}

func (r *stResolver) lineOf(sp *stSpPr, ph *stPh) string {
	for _, s := range []*stSpPr{sp, spOf(r.layoutPH(ph)), spOf(r.masterPH(ph))} {
		if s == nil || s.Ln == nil {
			continue
		}
		c := r.color(s.Ln.Fill)
		if c == "" {
			continue
		}
		if s.Ln.W > 0 {
			return fmt.Sprintf("%s %.2gpt", c, float64(s.Ln.W)/12700)
		}
		return c
	}
	return ""
}

func spOf(sh *stShape) *stSpPr {
	if sh == nil {
		return nil
	}
	return &sh.SpPr
}

// levelProps is one link of the inheritance chain for a paragraph.
type levelProps struct {
	algn   string
	bullet *bool
	defRPr *stRPr
}

func (r *stResolver) chain(sh *stShape, p *stPara, level int) []levelProps {
	n := min(level+1, 9)
	var out []levelProps
	addLvl := func(l *stLvl) {
		if l == nil {
			return
		}
		out = append(out, levelProps{algn: l.Algn, bullet: bulletOf(l.BuChar != nil, l.BuNone != nil), defRPr: l.DefRPr})
	}
	if p != nil && p.PPr != nil {
		out = append(out, levelProps{algn: p.PPr.Algn, bullet: bulletOf(p.PPr.BuChar != nil, p.PPr.BuNone != nil), defRPr: p.PPr.DefRPr})
	}
	if sh != nil && sh.Body != nil {
		addLvl(sh.Body.Lst.lvl(n))
	}
	if lp := r.layoutPH(phOf(sh)); lp != nil && lp.Body != nil {
		addLvl(lp.Body.Lst.lvl(n))
	}
	if mp := r.masterPH(phOf(sh)); mp != nil && mp.Body != nil {
		addLvl(mp.Body.Lst.lvl(n))
	}
	addLvl(r.txStyle(sh).lvl(n))
	if r.defTx != nil {
		addLvl(r.defTx.lvl(n))
	}
	return out
}

func phOf(sh *stShape) *stPh {
	if sh == nil {
		return nil
	}
	return sh.NV.Ph
}

func bulletOf(hasChar, hasNone bool) *bool {
	switch {
	case hasChar:
		t := true
		return &t
	case hasNone:
		f := false
		return &f
	}
	return nil
}

// txStyle picks the master text style a placeholder falls back to.
func (r *stResolver) txStyle(sh *stShape) *stLst {
	if r.master == nil || r.master.TxStyles == nil {
		return nil
	}
	ph := phOf(sh)
	switch {
	case ph == nil:
		return r.master.TxStyles.Other
	case ph.Type == "title" || ph.Type == "ctrTitle":
		return r.master.TxStyles.Title
	case ph.Type == "" || ph.Type == "body" || ph.Type == "obj" || ph.Type == "subTitle":
		return r.master.TxStyles.Body
	}
	return r.master.TxStyles.Other
}

func alignName(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "l", "left":
		return "left"
	case "ctr", "center":
		return "center"
	case "r", "right":
		return "right"
	case "just", "justify":
		return "justify"
	}
	return ""
}

func (r *stResolver) paras(sh *stShape) []pptxParaStyle {
	if sh.Body == nil {
		return nil
	}
	var out []pptxParaStyle
	kept := 0
	for i := range sh.Body.Paras {
		p := &sh.Body.Paras[i]
		level := 0
		if p.PPr != nil {
			level = p.PPr.Lvl
		}
		chain := r.chain(sh, p, level)
		ps := pptxParaStyle{Level: level}
		for _, c := range chain {
			if ps.Align == "" {
				ps.Align = alignName(c.algn)
			}
		}
		for _, c := range chain {
			if c.bullet != nil {
				ps.Bullet = *c.bullet
				break
			}
		}
		for j := range p.Runs {
			run := &p.Runs[j]
			if run.XMLName.Local != "r" && run.XMLName.Local != "fld" || run.T == "" {
				continue
			}
			if kept >= maxRunsPerShape {
				// A shape with hundreds of runs would swamp the answer: keep the
				// first ones and say how many were left out.
				r.dropped += textRuns(p.Runs[j:])
				for k := i + 1; k < len(sh.Body.Paras); k++ {
					r.dropped += textRuns(sh.Body.Paras[k].Runs)
				}
				if len(ps.Runs) > 0 {
					out = append(out, ps)
				}
				return out
			}
			rs := r.runStyle(chain, run)
			rs.Text = clipText(run.T, maxRunText)
			if n := len(ps.Runs); n > 0 && sameLook(ps.Runs[n-1], rs) {
				ps.Runs[n-1].Text += rs.Text
				continue
			}
			ps.Runs = append(ps.Runs, rs)
			kept++
		}
		if len(ps.Runs) == 0 {
			continue
		}
		out = append(out, ps)
	}
	return out
}

func textRuns(runs []stRun) int {
	n := 0
	for i := range runs {
		if (runs[i].XMLName.Local == "r" || runs[i].XMLName.Local == "fld") && runs[i].T != "" {
			n++
		}
	}
	return n
}

func sameLook(a, b pptxRunStyle) bool {
	return a.SizePt == b.SizePt && a.Bold == b.Bold && a.Italic == b.Italic &&
		a.Color == b.Color && a.Font == b.Font && a.EAFont == b.EAFont
}

// runStyle takes the first declaration of each property along the chain, the
// way a renderer does; a later link never overrides an earlier one.
func (r *stResolver) runStyle(chain []levelProps, run *stRun) pptxRunStyle {
	var props []*stRPr
	if run.RPr != nil {
		props = append(props, run.RPr)
	}
	for _, c := range chain {
		if c.defRPr != nil {
			props = append(props, c.defRPr)
		}
	}
	var out pptxRunStyle
	var boldSet, italicSet bool
	for _, pr := range props {
		if out.SizePt == 0 && pr.Sz > 0 {
			out.SizePt = float64(pr.Sz) / 100
		}
		if !boldSet && pr.B != "" {
			out.Bold, boldSet = truthy(pr.B), true
		}
		if !italicSet && pr.I != "" {
			out.Italic, italicSet = truthy(pr.I), true
		}
		if out.Color == "" {
			out.Color = r.color(pr.Fill)
		}
		if out.Font == "" {
			out.Font = r.font(pr.Latin, false)
		}
		if out.EAFont == "" {
			out.EAFont = r.font(pr.EA, true)
		}
	}
	return out
}

// --- walking a slide ---

// slideStyles describes the look of every shape on one slide; notes say what
// was left out because a slide has more shapes or runs than the answer holds.
func (p *pptxPackage) slideStyles(slidePart string, slideWIn float64) (styles []pptxShapeStyle, notes []string) {
	var doc struct {
		Tree stTree `xml:"cSld>spTree"`
	}
	if xml.Unmarshal(p.parts[slidePart], &doc) != nil {
		return nil, nil
	}
	r := newStyleResolver(p, slidePart, slideWIn)
	r.walk(doc.Tree, identityTf(), &styles)
	if len(styles) > maxStyledShapes {
		notes = append(notes, fmt.Sprintf("%d more shapes not listed", len(styles)-maxStyledShapes))
		styles = styles[:maxStyledShapes]
	}
	if r.dropped > 0 {
		notes = append(notes, fmt.Sprintf("%d more text runs not listed", r.dropped))
	}
	return styles, notes
}

func (r *stResolver) walk(t stTree, tf stTf, out *[]pptxShapeStyle) {
	for i := range t.Shapes {
		if s := r.shape(&t.Shapes[i], tf); s != nil {
			*out = append(*out, *s)
		}
	}
	for i := range t.Pics {
		if s := r.pic(&t.Pics[i], tf); s != nil {
			*out = append(*out, *s)
		}
	}
	for i := range t.Frames {
		if s := r.frame(&t.Frames[i], tf); s != nil {
			*out = append(*out, *s)
		}
	}
	for i := range t.Groups {
		r.group(&t.Groups[i], tf, out)
	}
}

func (r *stResolver) shape(sh *stShape, tf stTf) *pptxShapeStyle {
	s := pptxShapeStyle{Name: sh.NV.C.Name, Kind: "shape", Placeholder: phLabel(sh.NV.Ph)}
	if sh.SpPr.Prst != nil {
		s.Geometry = sh.SpPr.Prst.Prst
	}
	s.id = sh.NV.C.ID
	x, y, w, h, from := r.boxOf(&sh.SpPr, sh.NV.Ph)
	switch {
	case from == "shape" && !tf.lossy:
		mx, my, mw, mh := tf.mapBox(x, y, w, h)
		s.BoxPx, s.BoxFrom, s.widthIn, s.heightIn = r.boxPx(mx, my, mw, mh), from, mw, mh
	case from != "" && tf == identityTf():
		s.BoxPx, s.BoxFrom, s.widthIn, s.heightIn = r.boxPx(x, y, w, h), from, w, h
	}
	s.Fill = r.fillOf(&sh.SpPr, sh.NV.Ph)
	s.fillAlpha = r.alphaOf(sh.SpPr.Fill)
	if s.Fill == "" {
		s.grad = r.gradOf(sh.SpPr.Grad)
	}
	s.Line = r.lineOf(&sh.SpPr, sh.NV.Ph)
	s.Paras = r.paras(sh)
	if s.BoxPx == "" && s.Fill == "" && s.Line == "" && len(s.Paras) == 0 {
		return nil
	}
	return &s
}

func (r *stResolver) pic(p *stPic, tf stTf) *pptxShapeStyle {
	s := pptxShapeStyle{Name: p.NV.C.Name, Kind: "picture", Placeholder: phLabel(p.NV.Ph)}
	if x, y, w, h, ok := p.SpPr.Xfrm.box(); ok && !tf.lossy {
		s.BoxPx, s.BoxFrom = r.boxPx(tf.mapBox(x, y, w, h)), "shape"
	}
	s.Line = r.lineOf(&p.SpPr, p.NV.Ph)
	if s.BoxPx == "" && s.Line == "" {
		return nil
	}
	return &s
}

func (r *stResolver) frame(f *stFrame, tf stTf) *pptxShapeStyle {
	kind := ""
	switch {
	case f.Table != nil:
		kind = "table"
	case f.Chart != nil:
		kind = "chart"
	default:
		return nil
	}
	s := pptxShapeStyle{Name: f.NV.C.Name, Kind: kind, Placeholder: phLabel(f.NV.Ph)}
	if x, y, w, h, ok := f.Xfrm.box(); ok && !tf.lossy {
		s.BoxPx, s.BoxFrom = r.boxPx(tf.mapBox(x, y, w, h)), "shape"
	}
	if s.BoxPx == "" {
		return nil
	}
	return &s
}

func (r *stResolver) group(g *stGroup, tf stTf, out *[]pptxShapeStyle) {
	child := tf
	if g.Xfrm != nil {
		if x, y, w, h, ok := g.Xfrm.box(); ok && !tf.lossy {
			*out = append(*out, pptxShapeStyle{Name: g.NV.C.Name, Kind: "group", BoxPx: r.boxPx(tf.mapBox(x, y, w, h)), BoxFrom: "shape"})
		}
		child = groupTf(tf, g.Xfrm)
	}
	r.walk(stTree{Shapes: g.Shapes, Pics: g.Pics, Frames: g.Frames, Groups: g.Groups}, child, out)
}
