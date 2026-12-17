package officedoc

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"time"
)

// editPkg is a .pptx held in memory for in-place editing. Entries nobody
// touches are copied back raw (same compressed bytes), so a deck edited on one
// slide keeps every other page, master and theme exactly as the author saved it.
type editPkg struct {
	order []string
	src   map[string]*zip.File
	mod   map[string][]byte
	gone  map[string]bool
	cache map[string][]byte
}

func openEditPkg(data []byte) (*editPkg, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("not a valid pptx package: %w", err)
	}
	p := &editPkg{src: map[string]*zip.File{}, mod: map[string][]byte{}, gone: map[string]bool{}, cache: map[string][]byte{}}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		p.order = append(p.order, f.Name)
		p.src[f.Name] = f
	}
	if !p.has("[Content_Types].xml") || !p.has("ppt/presentation.xml") {
		return nil, errors.New("not a pptx package: missing [Content_Types].xml or ppt/presentation.xml")
	}
	return p, nil
}

func (p *editPkg) has(name string) bool {
	if p.gone[name] {
		return false
	}
	if _, ok := p.mod[name]; ok {
		return true
	}
	_, ok := p.src[name]
	return ok
}

func (p *editPkg) get(name string) ([]byte, error) {
	if p.gone[name] {
		return nil, fmt.Errorf("part %s does not exist", name)
	}
	if b, ok := p.mod[name]; ok {
		return b, nil
	}
	if b, ok := p.cache[name]; ok {
		return b, nil
	}
	f, ok := p.src[name]
	if !ok {
		return nil, fmt.Errorf("part %s does not exist", name)
	}
	if f.UncompressedSize64 > maxPartBytes {
		return nil, fmt.Errorf("part %s is too large (%d bytes)", name, f.UncompressedSize64)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		return nil, err
	}
	p.cache[name] = b
	return b, nil
}

func (p *editPkg) text(name string) (string, error) {
	b, err := p.get(name)
	return string(b), err
}

func (p *editPkg) put(name string, body []byte) {
	if !p.has(name) {
		p.order = append(p.order, name)
	}
	delete(p.gone, name)
	p.mod[name] = body
}

func (p *editPkg) putText(name, body string) { p.put(name, []byte(body)) }

func (p *editPkg) drop(name string) {
	if !p.has(name) {
		return
	}
	delete(p.mod, name)
	p.gone[name] = true
}

func (p *editPkg) names() []string {
	out := make([]string, 0, len(p.order))
	for _, n := range p.order {
		if p.has(n) {
			out = append(out, n)
		}
	}
	return out
}

// bytes writes the package; untouched entries are raw-copied.
func (p *editPkg) bytes(now time.Time) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range p.names() {
		if body, ok := p.mod[name]; ok {
			w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: now})
			if err != nil {
				return nil, err
			}
			if _, err := w.Write(body); err != nil {
				return nil, err
			}
			continue
		}
		if err := zw.Copy(p.src[name]); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ---- relationships --------------------------------------------------------

func (p *editPkg) rels(part string) []tplRel {
	b, err := p.get(relsFileFor(part))
	if err != nil {
		return nil
	}
	return parseRels(b, path.Dir(part))
}

func (p *editPkg) setRels(part string, rels []tplRel) {
	name := relsFileFor(part)
	if len(rels) == 0 {
		p.drop(name)
		return
	}
	var b strings.Builder
	b.WriteString(relsHead)
	for _, r := range rels {
		b.WriteString(`<Relationship Id="` + escapeXML(r.ID) + `" Type="` + escapeXML(r.Type) + `" Target="` + escapeXML(r.Raw) + `"`)
		if r.Mode != "" {
			b.WriteString(` TargetMode="` + escapeXML(r.Mode) + `"`)
		}
		b.WriteString(`/>`)
	}
	b.WriteString(`</Relationships>`)
	p.putText(name, b.String())
}

func nextRID(rels []tplRel) string {
	used := map[string]bool{}
	for _, r := range rels {
		used[r.ID] = true
	}
	for i := 1; ; i++ {
		if id := fmt.Sprintf("rId%d", i); !used[id] {
			return id
		}
	}
}

// relTarget is the relationship Target for part, written from the directory of from.
func relTarget(from, part string) string {
	base := strings.Split(strings.Trim(path.Clean(path.Dir(from)), "/"), "/")
	tgt := strings.Split(path.Clean(part), "/")
	if base[0] == "." {
		base = nil
	}
	i := 0
	for i < len(base) && i < len(tgt)-1 && base[i] == tgt[i] {
		i++
	}
	var out []string
	for range base[i:] {
		out = append(out, "..")
	}
	return strings.Join(append(out, tgt[i:]...), "/")
}

// ---- content types --------------------------------------------------------

var overrideRE = regexp.MustCompile(`<Override\s+PartName="([^"]*)"\s+ContentType="([^"]*)"\s*/>`)

func (p *editPkg) contentType(part string) string {
	ct, _ := p.text("[Content_Types].xml")
	for _, m := range overrideRE.FindAllStringSubmatch(ct, -1) {
		if m[1] == "/"+part {
			return m[2]
		}
	}
	ext := strings.TrimPrefix(path.Ext(part), ".")
	for _, m := range regexp.MustCompile(`<Default\s+Extension="([^"]*)"\s+ContentType="([^"]*)"\s*/>`).FindAllStringSubmatch(ct, -1) {
		if strings.EqualFold(m[1], ext) {
			return m[2]
		}
	}
	return ""
}

// ensureContentType gives part its content type: a Default entry covers it when
// the extension already maps to the same type, otherwise an Override is added.
func (p *editPkg) ensureContentType(part, contentType string) {
	if contentType == "" || p.contentType(part) == contentType {
		return
	}
	ct, _ := p.text("[Content_Types].xml")
	ext := strings.TrimPrefix(path.Ext(part), ".")
	if strings.HasPrefix(contentType, "image/") && !strings.Contains(ct, `Extension="`+ext+`"`) {
		ct = strings.Replace(ct, "</Types>", `<Default Extension="`+ext+`" ContentType="`+contentType+`"/></Types>`, 1)
	} else {
		ct = strings.Replace(ct, "</Types>", `<Override PartName="/`+part+`" ContentType="`+contentType+`"/></Types>`, 1)
	}
	p.putText("[Content_Types].xml", ct)
}

func (p *editPkg) dropOverride(part string) {
	ct, _ := p.text("[Content_Types].xml")
	re := regexp.MustCompile(`<Override\s+PartName="/` + regexp.QuoteMeta(part) + `"[^>]*/>`)
	if re.MatchString(ct) {
		p.putText("[Content_Types].xml", re.ReplaceAllString(ct, ""))
	}
}

// freePart returns the first unused name of the form prefix<N>suffix.
func (p *editPkg) freePart(prefix, suffix string) string {
	for i := 1; ; i++ {
		if n := fmt.Sprintf("%s%d%s", prefix, i, suffix); !p.has(n) {
			return n
		}
	}
}

// ---- garbage collection ---------------------------------------------------

// collect drops every part no relationship chain from the package root reaches
// (a deleted slide's notes, chart, workbook and pictures), with its content type.
func (p *editPkg) collect() []string {
	keep := map[string]bool{"[Content_Types].xml": true}
	var visit func(part string)
	visit = func(part string) {
		if keep[part] || !p.has(part) {
			return
		}
		keep[part] = true
		rf := relsFileFor(part)
		if !p.has(rf) {
			return
		}
		keep[rf] = true
		for _, r := range parseRels(mustGet(p, rf), path.Dir(part)) {
			if r.Mode != "External" {
				visit(r.Target)
			}
		}
	}
	keep["_rels/.rels"] = true
	for _, r := range parseRels(mustGet(p, "_rels/.rels"), ".") {
		if r.Mode != "External" {
			visit(r.Target)
		}
	}
	var dropped []string
	for _, n := range p.names() {
		if keep[n] {
			continue
		}
		p.drop(n)
		p.dropOverride(n)
		dropped = append(dropped, n)
	}
	return dropped
}

func mustGet(p *editPkg, name string) []byte {
	b, _ := p.get(name)
	return b
}
