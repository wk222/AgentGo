package officedoc

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
)

// ---- replace_image --------------------------------------------------------

const maxReplaceImageBytes = 20 << 20

var srcRectRE = regexp.MustCompile(`<a:srcRect\b[^>]*/>`)

func (e *pptxEditor) replaceImage(op pptxOp) (string, error) {
	sc, part, err := e.slideScan(op.Slide)
	if err != nil {
		return "", err
	}
	isPic := func(sh scanShape) bool { return sh.kind == "pic" && sh.embed != "" }
	i, err := e.pickOne(sc, op.Shape, isPic, "picture")
	if err != nil {
		return "", fmt.Errorf("slide %d: %w", op.Slide, err)
	}
	abs, err := e.env.Resolve(op.Image)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("image %s: %w", op.Image, err)
	}
	if info.Size() > maxReplaceImageBytes {
		return "", fmt.Errorf("image %s is %d MB; the limit is %d MB", op.Image, info.Size()>>20, maxReplaceImageBytes>>20)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg") {
		return "", fmt.Errorf("image %s must be a PNG or JPEG file", op.Image)
	}
	ext, ct := "png", "image/png"
	if format == "jpeg" {
		ext, ct = "jpg", "image/jpeg"
	}
	media := e.pkg.freePart("ppt/media/image", "."+ext)
	e.pkg.put(media, data)
	e.pkg.ensureContentType(media, ct)

	rels := e.pkg.rels(part)
	rid := nextRID(rels)
	e.pkg.setRels(part, append(rels, tplRel{ID: rid, Type: relBase + "image", Raw: relTarget(part, media)}))

	sh := sc.shapes[i]
	oldRID := sh.embed
	fill := string(sc.src[sh.blipFill[0]:sh.blipFill[1]])
	rel := [2]int{sh.embedAt[0] - sh.blipFill[0], sh.embedAt[1] - sh.blipFill[0]}
	fill = srcRectRE.ReplaceAllString(fill[:rel[0]]+rid+fill[rel[1]:], "") // an old crop does not fit the new picture
	edits := []textEdit{{sh.blipFill[0], sh.blipFill[1], fill}}
	edits = append(edits, containBox(sh.box, cfg.Width, cfg.Height)...)
	out := splice(sc.src, edits)
	e.pkg.put(part, out)

	if !bytes.Contains(out, []byte(`"`+oldRID+`"`)) {
		var keep []tplRel
		for _, r := range e.pkg.rels(part) {
			if r.ID != oldRID {
				keep = append(keep, r)
			}
		}
		e.pkg.setRels(part, keep)
	}
	return fmt.Sprintf("slide %d: picture %s replaced by %s (%dx%d, fitted inside the old frame)", op.Slide, sc.shapeLabel(i), op.Image, cfg.Width, cfg.Height), nil
}

// containBox keeps the picture's frame but shrinks it to the new aspect ratio,
// centred, so a different shape of image is not stretched.
func containBox(b *scanBox, w, h int) []textEdit {
	if b == nil || !b.hasOff || !b.hasExt || b.vcx <= 0 || b.vcy <= 0 || w <= 0 || h <= 0 {
		return nil
	}
	cx, cy := b.vcx, b.vcy
	if cx*int64(h) > cy*int64(w) { // frame wider than the image
		cx = cy * int64(w) / int64(h)
	} else {
		cy = cx * int64(h) / int64(w)
	}
	num := func(r [2]int, v int64) textEdit { return textEdit{r[0], r[1], strconv.FormatInt(v, 10)} }
	return []textEdit{
		num(b.x, b.vx+(b.vcx-cx)/2), num(b.y, b.vy+(b.vcy-cy)/2),
		num(b.cx, cx), num(b.cy, cy),
	}
}

// pickOne resolves ref, or the only shape of that kind when ref is empty.
func (e *pptxEditor) pickOne(sc *slideScan, ref string, match func(scanShape) bool, what string) (int, error) {
	if strings.TrimSpace(ref) == "" {
		only := -1
		for i, sh := range sc.shapes {
			if match(sh) {
				if only >= 0 {
					return -1, fmt.Errorf("shape is required: the slide has several %ss: %s", what, sc.listShapes(match))
				}
				only = i
			}
		}
		if only < 0 {
			return -1, fmt.Errorf("the slide has no %s", what)
		}
		return only, nil
	}
	return sc.pickShape(ref, match)
}

// ---- set_chart_data -------------------------------------------------------

var (
	serRE     = regexp.MustCompile(`(?s)<c:ser>.*?</c:ser>`)
	catRE     = regexp.MustCompile(`(?s)<c:cat>.*?</c:cat>`)
	valRE     = regexp.MustCompile(`(?s)<c:val>.*?</c:val>`)
	txRE      = regexp.MustCompile(`(?s)<c:tx>.*?</c:tx>`)
	fRE       = regexp.MustCompile(`<c:f>([^<]*)</c:f>`)
	fmtCodeRE = regexp.MustCompile(`<c:formatCode>([^<]*)</c:formatCode>`)
	cellRefRE = regexp.MustCompile(`^(.*)!\$?([A-Z]+)\$?(\d+)(?::\$?[A-Z]+\$?(\d+))?$`)
)

// seriesCells is where a series sits in the chart's workbook.
type seriesCells struct {
	sheet                  string
	nameCell               string // e.g. B1, empty when the name is not linked
	catCol, valCol         string
	firstRow, oldLast      int
	catFormula, valFormula string
}

func parseRef(f string) (sheet, col string, row, last int, ok bool) {
	m := cellRefRE.FindStringSubmatch(strings.TrimSpace(f))
	if m == nil {
		return
	}
	row, _ = strconv.Atoi(m[3])
	last = row
	if m[4] != "" {
		last, _ = strconv.Atoi(m[4])
	}
	return strings.Trim(m[1], "'"), m[2], row, last, true
}

func (e *pptxEditor) setChartData(op pptxOp) (string, error) {
	n := len(op.Categories)
	if n == 0 || len(op.Series) == 0 {
		return "", errors.New("categories and series are required")
	}
	for _, s := range op.Series {
		if len(s.Values) != n {
			return "", fmt.Errorf("series %q has %d values for %d categories", s.Name, len(s.Values), n)
		}
	}
	sc, part, err := e.slideScan(op.Slide)
	if err != nil {
		return "", err
	}
	isChart := func(sh scanShape) bool { return sh.kind == "frame" && sh.chartRID != "" }
	i, err := e.pickOne(sc, op.Shape, isChart, "chart")
	if err != nil {
		return "", fmt.Errorf("slide %d: %w", op.Slide, err)
	}
	chartPart := ""
	for _, r := range e.pkg.rels(part) {
		if r.ID == sc.shapes[i].chartRID {
			chartPart = r.Target
		}
	}
	if chartPart == "" || !e.pkg.has(chartPart) {
		return "", errors.New("the chart part is missing")
	}
	xmlText, _ := e.pkg.text(chartPart)
	sers := serRE.FindAllString(xmlText, -1)
	if len(sers) != len(op.Series) {
		return "", fmt.Errorf("the chart has %d series but %d were given; adding or removing series is not supported (create_pptx draws a new chart)", len(sers), len(op.Series))
	}
	if strings.Contains(xmlText, "<c:xVal>") {
		return "", errors.New("scatter charts are not supported by set_chart_data")
	}

	cells := make([]seriesCells, len(sers))
	k := 0
	var rewriteErr error
	out := serRE.ReplaceAllStringFunc(xmlText, func(ser string) string {
		idx := k
		k++
		newSer, where, err := rewriteSeries(ser, op.Categories, op.Series[idx])
		if err != nil && rewriteErr == nil {
			rewriteErr = fmt.Errorf("series %d: %w", idx+1, err)
		}
		cells[idx] = where
		return newSer
	})
	if rewriteErr != nil {
		return "", rewriteErr
	}
	e.pkg.putText(chartPart, out)

	note := "workbook updated"
	if wb := e.workbookOf(chartPart); wb == "" {
		note = "the chart carries no embedded workbook, so only the drawn values changed"
	} else if err := e.rewriteWorkbook(wb, cells, op); err != nil {
		return "", fmt.Errorf("embedded workbook: %w", err)
	}
	return fmt.Sprintf("slide %d: chart data replaced (%d categories, %d series); %s", op.Slide, n, len(op.Series), note), nil
}

func (e *pptxEditor) workbookOf(chartPart string) string {
	for _, r := range e.pkg.rels(chartPart) {
		if r.Type == relBase+"package" && r.Mode != "External" && e.pkg.has(r.Target) {
			return r.Target
		}
	}
	return ""
}

func rewriteSeries(ser string, cats []string, in pptxSeriesIn) (string, seriesCells, error) {
	var sc seriesCells
	n := len(cats)
	catOld, valOld := catRE.FindString(ser), valRE.FindString(ser)
	if catOld == "" || valOld == "" {
		return "", sc, errors.New("categories or values are not linked to cells")
	}
	sheet, catCol, row, last, ok := parseRef(firstGroup(fRE, catOld))
	_, valCol, _, _, ok2 := parseRef(firstGroup(fRE, valOld))
	if !ok || !ok2 {
		return "", sc, errors.New("categories or values are not linked to cells")
	}
	sc = seriesCells{sheet: sheet, catCol: catCol, valCol: valCol, firstRow: row, oldLast: last}

	ref := func(col string) string {
		return fmt.Sprintf("%s!$%s$%d:$%s$%d", quoteSheet(sheet), col, row, col, row+n-1)
	}
	var cat strings.Builder
	fmt.Fprintf(&cat, `<c:cat><c:strRef><c:f>%s</c:f><c:strCache><c:ptCount val="%d"/>`, escapeXML(ref(catCol)), n)
	for i, c := range cats {
		fmt.Fprintf(&cat, `<c:pt idx="%d"><c:v>%s</c:v></c:pt>`, i, escapeXML(c))
	}
	cat.WriteString(`</c:strCache></c:strRef></c:cat>`)
	code := firstGroup(fmtCodeRE, valOld)
	if code == "" {
		code = "General"
	}
	var val strings.Builder
	fmt.Fprintf(&val, `<c:val><c:numRef><c:f>%s</c:f><c:numCache><c:formatCode>%s</c:formatCode><c:ptCount val="%d"/>`, escapeXML(ref(valCol)), code, n)
	for i, v := range in.Values {
		fmt.Fprintf(&val, `<c:pt idx="%d"><c:v>%s</c:v></c:pt>`, i, strconv.FormatFloat(v, 'f', -1, 64))
	}
	val.WriteString(`</c:numCache></c:numRef></c:val>`)

	out := strings.Replace(ser, catOld, cat.String(), 1)
	out = strings.Replace(out, valOld, val.String(), 1)

	// The series name sits before the categories.
	if head := ser[:min(strings.Index(ser, "<c:cat>"), strings.Index(ser, "<c:val>"))]; strings.TrimSpace(in.Name) != "" {
		if tx := txRE.FindString(head); tx != "" {
			if _, nameCol, nameRow, _, ok := parseRef(firstGroup(fRE, tx)); ok {
				sc.nameCell = nameCol + strconv.Itoa(nameRow)
			}
			newTx := regexp.MustCompile(`<c:v>[^<]*</c:v>`).ReplaceAllLiteralString(tx, `<c:v>`+escapeXML(in.Name)+`</c:v>`)
			out = strings.Replace(out, tx, newTx, 1)
		}
	}
	return out, sc, nil
}

func quoteSheet(s string) string {
	if strings.ContainsAny(s, " -+()'") {
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	return s
}

func (e *pptxEditor) rewriteWorkbook(wb string, cells []seriesCells, op pptxOp) error {
	data, _ := e.pkg.get(wb)
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer f.Close()
	n := len(op.Categories)
	set := func(sheet, cell string, v any) error { return f.SetCellValue(sheet, cell, v) }
	for i, c := range cells {
		if idx, _ := f.GetSheetIndex(c.sheet); idx < 0 {
			return fmt.Errorf("sheet %q does not exist", c.sheet)
		}
		if c.nameCell != "" {
			if err := set(c.sheet, c.nameCell, cleanCell(op.Series[i].Name)); err != nil {
				return err
			}
		}
		for r := 0; r < max(n, c.oldLast-c.firstRow+1); r++ {
			row := strconv.Itoa(c.firstRow + r)
			var cat, val any // nil clears rows the shorter data no longer uses
			if r < n {
				cat, val = cleanCell(op.Categories[r]), op.Series[i].Values[r]
			}
			if err := set(c.sheet, c.catCol+row, cat); err != nil {
				return err
			}
			if err := set(c.sheet, c.valCol+row, val); err != nil {
				return err
			}
		}
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		return err
	}
	e.pkg.put(wb, buf.Bytes())
	return nil
}
