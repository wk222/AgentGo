// An .xlsx read for the preview: sheets, the text of each cell as Excel shows it (number formats applied), bold / colour /
// fill / alignment, merged cells, column widths and frozen panes. It works on the XML parts of the file (the viewer
// unzips them), so it needs no browser and is unit-tested. Rows and columns past a limit are left out and flagged.
import { formatCodeOf, formatNumber } from './numFmtModel'

export interface XCell {
  /** What the cell shows. */
  t: string
  /** Bold, italic. */
  b?: boolean
  i?: boolean
  /** Text colour and fill, as #rrggbb. */
  c?: string
  bg?: string
  /** Alignment: the file's, else right for numbers and centred for TRUE/FALSE and errors. */
  al?: 'left' | 'center' | 'right'
  wrap?: boolean
  /** An error value (#DIV/0!). */
  err?: boolean
  /** A formula the file has no result for: shown as its own text. */
  f?: boolean
}

export interface XMerge { r: number; c: number; rows: number; cols: number }

export interface XSheet {
  name: string
  /** rows[r][c], 0-based; undefined where a cell is empty and unstyled. */
  rows: (XCell | undefined)[][]
  /** Column widths in px (index = column); missing = default. */
  cols: number[]
  /** Row heights in px by row index; 0 hides the row. */
  heights: Record<number, number>
  merges: XMerge[]
  frozenRows: number
  frozenCols: number
  rowCount: number
  colCount: number
  /** Rows or columns beyond the limits were left out. */
  truncated: boolean
}

export interface SheetRef { name: string; path: string; hidden: boolean }

export interface XStyle { fmt: string; b: boolean; i: boolean; c: string; bg: string; al: '' | 'left' | 'center' | 'right'; wrap: boolean }

export interface XContext { date1904: boolean; sheets: SheetRef[]; shared: string[]; styles: XStyle[] }

export const DEFAULT_COL_PX = 64
export const DEFAULT_ROW_PX = 20

// ---- small XML helpers (the parts are well-formed, machine-written XML; no DOM is needed) ----

function unescapeXml(s: string): string {
  return s
    .replace(/&(#x[0-9a-f]+|#\d+|lt|gt|amp|quot|apos);/gi, (_m, e: string) => {
      switch (e.toLowerCase()) {
        case 'lt': return '<'
        case 'gt': return '>'
        case 'amp': return '&'
        case 'quot': return '"'
        case 'apos': return "'"
      }
      const code = e[1].toLowerCase() === 'x' ? parseInt(e.slice(2), 16) : parseInt(e.slice(1), 10)
      return Number.isFinite(code) && code >= 0 && code <= 0x10ffff ? String.fromCodePoint(code) : ''
    })
    .replace(/_x([0-9a-f]{4})_/gi, (_m, h: string) => String.fromCharCode(parseInt(h, 16)))
}

function attrs(tag: string): Record<string, string> {
  const out: Record<string, string> = {}
  const re = /([\w:.-]+)\s*=\s*"([^"]*)"/g
  let m: RegExpExecArray | null
  while ((m = re.exec(tag))) out[m[1]] = unescapeXml(m[2])
  return out
}

/** The text of every <t> in a fragment, joined (rich-text runs become one string). */
function textOf(xml: string): string {
  let out = ''
  const re = /<t\b[^>]*?(?:\/>|>([\s\S]*?)<\/t>)/g
  let m: RegExpExecArray | null
  while ((m = re.exec(xml))) out += unescapeXml(m[1] || '')
  return out
}

/** Column letters to a 0-based index (A=0, AA=26). */
export function colIndex(letters: string): number {
  let n = 0
  for (const ch of letters.toUpperCase()) n = n * 26 + (ch.charCodeAt(0) - 64)
  return n - 1
}

/** A 0-based column index as letters (0=A, 26=AA). */
export function colName(i: number): string {
  let n = i + 1
  let out = ''
  while (n > 0) {
    const r = (n - 1) % 26
    out = String.fromCharCode(65 + r) + out
    n = Math.floor((n - 1) / 26)
  }
  return out
}

function parseRef(ref: string): { r: number; c: number } | null {
  const m = /^([A-Za-z]+)(\d+)$/.exec(ref)
  return m ? { r: parseInt(m[2], 10) - 1, c: colIndex(m[1]) } : null
}

// ---- colours ----

const OFFICE_THEME = ['FFFFFF', '000000', 'E7E6E6', '44546A', '4472C4', 'ED7D31', 'A5A5A5', 'FFC000', '5B9BD5', '70AD47', '0563C1', '954F72']
const INDEXED = { 8: '000000', 9: 'FFFFFF', 10: 'FF0000', 11: '00FF00', 12: '0000FF', 13: 'FFFF00', 14: 'FF00FF', 15: '00FFFF' } as Record<number, string>

/** The theme's colours in the order a style's theme="n" refers to them (light 1, dark 1, light 2, dark 2, accents, links). */
function themeColors(xml: string): string[] {
  const out = [...OFFICE_THEME]
  const scheme = /<a:clrScheme\b[\s\S]*?<\/a:clrScheme>/.exec(xml)
  if (!scheme) return out
  const order = ['lt1', 'dk1', 'lt2', 'dk2', 'accent1', 'accent2', 'accent3', 'accent4', 'accent5', 'accent6', 'hlink', 'folHlink']
  order.forEach((name, i) => {
    const m = new RegExp(`<a:${name}>([\\s\\S]*?)</a:${name}>`).exec(scheme[0])
    const c = m && (/srgbClr[^>]*\sval="([0-9a-fA-F]{6})"/.exec(m[1]) || /sysClr[^>]*lastClr="([0-9a-fA-F]{6})"/.exec(m[1]))
    if (c) out[i] = c[1].toUpperCase()
  })
  return out
}

/** Lighten (tint > 0) or darken (tint < 0) a colour by its lightness, the way Office applies a theme tint. */
function applyTint(hex: string, tint: number): string {
  if (!tint) return hex
  const rgb = [0, 2, 4].map(i => parseInt(hex.slice(i, i + 2), 16) / 255)
  const max = Math.max(...rgb)
  const min = Math.min(...rgb)
  let l = (max + min) / 2
  let h = 0
  let s = 0
  if (max !== min) {
    const d = max - min
    s = l > 0.5 ? d / (2 - max - min) : d / (max + min)
    h = max === rgb[0] ? (rgb[1] - rgb[2]) / d + (rgb[1] < rgb[2] ? 6 : 0) : max === rgb[1] ? (rgb[2] - rgb[0]) / d + 2 : (rgb[0] - rgb[1]) / d + 4
    h /= 6
  }
  l = tint < 0 ? l * (1 + tint) : l * (1 - tint) + tint
  const hue = (p: number, q: number, t: number) => {
    const u = t < 0 ? t + 1 : t > 1 ? t - 1 : t
    return u < 1 / 6 ? p + (q - p) * 6 * u : u < 1 / 2 ? q : u < 2 / 3 ? p + (q - p) * (2 / 3 - u) * 6 : p
  }
  let out: number[]
  if (s === 0) out = [l, l, l]
  else {
    const q = l < 0.5 ? l * (1 + s) : l + s - l * s
    const p = 2 * l - q
    out = [hue(p, q, h + 1 / 3), hue(p, q, h), hue(p, q, h - 1 / 3)]
  }
  return out.map(v => Math.round(Math.min(1, Math.max(0, v)) * 255).toString(16).padStart(2, '0')).join('').toUpperCase()
}

/** A colour element's attributes as #rrggbb; '' for "automatic". */
function colorOf(a: Record<string, string>, theme: string[]): string {
  let hex = ''
  if (a.rgb) hex = a.rgb.length === 8 ? a.rgb.slice(2) : a.rgb
  else if (a.theme !== undefined) hex = applyTint(theme[Number(a.theme)] || '', Number(a.tint || 0))
  else if (a.indexed !== undefined) hex = INDEXED[Number(a.indexed)] || ''
  return /^[0-9a-fA-F]{6}$/.test(hex) ? `#${hex.toLowerCase()}` : ''
}

// ---- workbook parts ----

function blocks(xml: string, tag: string): string[] {
  const out: string[] = []
  const re = new RegExp(`<${tag}\\b[^>]*?(?:/>|>([\\s\\S]*?)</${tag}>)`, 'g')
  let m: RegExpExecArray | null
  while ((m = re.exec(xml))) out.push(m[1] || '')
  return out
}

function inside(xml: string, tag: string): string {
  const m = new RegExp(`<${tag}\\b[^>]*>([\\s\\S]*?)</${tag}>`).exec(xml)
  return m ? m[1] : ''
}

function parseStyles(xml: string, theme: string[]): XStyle[] {
  const defined: Record<number, string> = {}
  const nf = /<numFmt\b([^>]*?)\/?>/g
  let m: RegExpExecArray | null
  while ((m = nf.exec(xml))) {
    const a = attrs(m[1])
    if (a.numFmtId) defined[Number(a.numFmtId)] = a.formatCode || ''
  }
  const colorIn = (frag: string, tag: string) => {
    const c = new RegExp(`<${tag}\\b([^>]*?)/?>`).exec(frag)
    return c ? colorOf(attrs(c[1]), theme) : ''
  }
  const flag = (frag: string, tag: string) => {
    const f = new RegExp(`<${tag}(?=[\\s/>])([^>]*)>`).exec(frag)
    return !!f && !/val="(0|false)"/.test(f[1])
  }
  const fonts = blocks(inside(xml, 'fonts'), 'font').map(f => {
    const c = colorIn(f, 'color')
    return { b: flag(f, 'b'), i: flag(f, 'i'), c: c === '#000000' ? '' : c } // black is what the page already uses
  })
  const fills = blocks(inside(xml, 'fills'), 'fill').map(f => (/patternType="solid"/.test(f) ? colorIn(f, 'fgColor') : ''))
  const out: XStyle[] = []
  const re = /<xf\b([^>]*?)(?:\/>|>([\s\S]*?)<\/xf>)/g
  const xfs = inside(xml, 'cellXfs')
  while ((m = re.exec(xfs))) {
    const a = attrs(m[1])
    const font = fonts[Number(a.fontId || 0)] || { b: false, i: false, c: '' }
    const al = /<alignment\b([^>]*?)\/?>/.exec(m[2] || '')
    const aa = al ? attrs(al[1]) : {}
    const h = aa.horizontal
    out.push({
      fmt: formatCodeOf(Number(a.numFmtId || 0), defined),
      b: font.b, i: font.i, c: font.c, bg: fills[Number(a.fillId || 0)] || '',
      al: h === 'left' || h === 'center' || h === 'right' ? h : '',
      wrap: aa.wrapText === '1' || aa.wrapText === 'true',
    })
  }
  return out
}

/** The worksheets in order with the zip path of each, and whether the workbook counts dates from 1904. */
export function workbookSheets(workbookXml: string, relsXml: string): { sheets: SheetRef[]; date1904: boolean } {
  const targets = new Map<string, string>()
  const rel = /<Relationship\b([^>]*?)\/?>/g
  let m: RegExpExecArray | null
  while ((m = rel.exec(relsXml))) {
    const a = attrs(m[1])
    if (a.Id && a.Target) targets.set(a.Id, a.Target.startsWith('/') ? a.Target.slice(1) : `xl/${a.Target.replace(/^\.\//, '')}`)
  }
  const sheets: SheetRef[] = []
  const sh = /<sheet\b([^>]*?)\/?>/g
  while ((m = sh.exec(workbookXml))) {
    const a = attrs(m[1])
    const path = targets.get(a['r:id'] || '')
    if (path) sheets.push({ name: a.name || `Sheet${sheets.length + 1}`, path, hidden: a.state === 'hidden' || a.state === 'veryHidden' })
  }
  return { sheets, date1904: /<workbookPr\b[^>]*date1904="(1|true)"/.test(workbookXml) }
}

export interface WorkbookParts { workbook: string; rels: string; shared?: string; styles?: string; theme?: string }

export function workbookContext(p: WorkbookParts): XContext {
  const { sheets, date1904 } = workbookSheets(p.workbook, p.rels)
  const shared: string[] = []
  const si = /<si\b[^>]*?(?:\/>|>([\s\S]*?)<\/si>)/g
  let m: RegExpExecArray | null
  while ((m = si.exec(p.shared || ''))) shared.push(textOf((m[1] || '').replace(/<rPh\b[\s\S]*?<\/rPh>/g, '')))
  return { date1904, sheets, shared, styles: parseStyles(p.styles || '', themeColors(p.theme || '')) }
}

export interface SheetLimits { rows: number; cols: number }
export const DEFAULT_LIMITS: SheetLimits = { rows: 2000, cols: 60 }

function cellOf(attrsText: string, inner: string, seq: number, ctx: XContext): { c: number; r?: number; cell?: XCell } {
  const a = attrs(attrsText)
  const ref = a.r ? parseRef(a.r) : null
  const col = ref ? ref.c : seq
  const style = ctx.styles[Number(a.s || 0)]
  const v = (/<v\b[^>]*?(?:\/>|>([\s\S]*?)<\/v>)/.exec(inner) || [])[1] ?? ''
  const raw = unescapeXml(v)
  const type = a.t || 'n'
  const cell: XCell = { t: '' }
  if (type === 's') cell.t = ctx.shared[Number(raw)] ?? ''
  else if (type === 'str') cell.t = raw
  else if (type === 'inlineStr') cell.t = textOf(inner)
  else if (type === 'b') { cell.t = raw === '1' ? 'TRUE' : 'FALSE'; cell.al = 'center' }
  else if (type === 'e') { cell.t = raw; cell.err = true; cell.al = 'center' }
  else if (type === 'd') cell.t = raw.replace('T', ' ').replace(/:00(\.0+)?Z?$/, '')
  else if (raw !== '') {
    const n = Number(raw)
    cell.t = Number.isFinite(n) ? formatNumber(n, style?.fmt || 'General', ctx.date1904) : raw
    if (Number.isFinite(n)) cell.al = 'right'
  } else {
    const f = /<f\b[^>]*?(?:\/>|>([\s\S]*?)<\/f>)/.exec(inner)
    if (f && f[1]) { cell.t = `=${unescapeXml(f[1])}`; cell.f = true }
  }
  if (style) {
    if (style.b) cell.b = true
    if (style.i) cell.i = true
    if (style.c) cell.c = style.c
    if (style.bg) cell.bg = style.bg
    if (style.wrap) cell.wrap = true
    if (style.al) cell.al = style.al
  }
  if (cell.t === '' && !cell.bg) return { c: col, r: ref?.r }
  return { c: col, r: ref?.r, cell }
}

const px = (width: string | undefined) => Math.round(Number(width) * 7)

export function parseSheet(xml: string, ctx: XContext, name: string, limits: SheetLimits = DEFAULT_LIMITS): XSheet {
  const cols: number[] = []
  const colRe = /<col\b([^>]*?)\/?>/g
  const colsXml = inside(xml, 'cols')
  let m: RegExpExecArray | null
  while ((m = colRe.exec(colsXml))) {
    const a = attrs(m[1])
    const from = Number(a.min) - 1
    const to = Math.min(Number(a.max) - 1, limits.cols - 1)
    const w = a.hidden === '1' ? 0 : px(a.width)
    if (Number.isFinite(w) && Number.isFinite(from)) for (let c = from; c <= to; c++) cols[c] = w
  }
  const merges: XMerge[] = []
  const mergeRe = /<mergeCell\b([^>]*?)\/?>/g
  while ((m = mergeRe.exec(xml))) {
    const [a, b] = (attrs(m[1]).ref || '').split(':')
    const from = a ? parseRef(a) : null
    const to = b ? parseRef(b) : null
    if (from && to && (to.r > from.r || to.c > from.c)) merges.push({ r: from.r, c: from.c, rows: to.r - from.r + 1, cols: to.c - from.c + 1 })
  }
  const pane = /<pane\b([^>]*?)\/?>/.exec(xml)
  const pa = pane ? attrs(pane[1]) : {}
  const frozen = /frozen/.test(pa.state || '')

  const rows: (XCell | undefined)[][] = []
  const heights: Record<number, number> = {}
  let colCount = 0
  let truncated = false
  const rowRe = /<row\b([^>]*?)(?:\/>|>([\s\S]*?)<\/row>)/g
  let seqRow = 0
  while ((m = rowRe.exec(xml))) {
    const ra = attrs(m[1])
    const r = ra.r ? Number(ra.r) - 1 : seqRow
    seqRow = r + 1
    if (r >= limits.rows) { truncated = true; break }
    if (ra.hidden === '1') heights[r] = 0
    else if (ra.customHeight === '1' && ra.ht) heights[r] = Math.round(Number(ra.ht) * 4 / 3)
    const line: (XCell | undefined)[] = (rows[r] = rows[r] || [])
    const cellRe = /<c\b([^>]*?)(?:\/>|>([\s\S]*?)<\/c>)/g
    const body = m[2] || ''
    let seq = 0
    let cm: RegExpExecArray | null
    while ((cm = cellRe.exec(body))) {
      const got = cellOf(cm[1], cm[2] || '', seq, ctx)
      seq = got.c + 1
      if (got.c >= limits.cols) { truncated = true; continue }
      if (got.cell) { line[got.c] = got.cell; colCount = Math.max(colCount, got.c + 1) }
    }
  }
  for (let r = 0; r < rows.length; r++) rows[r] = rows[r] || []
  for (const mg of merges) colCount = Math.max(colCount, Math.min(limits.cols, mg.c + mg.cols))
  return {
    name, rows, cols, heights,
    merges: merges.filter(mg => mg.r < rows.length && mg.c < limits.cols),
    frozenRows: frozen ? Number(pa.ySplit || 0) : 0,
    frozenCols: frozen ? Number(pa.xSplit || 0) : 0,
    rowCount: rows.length, colCount, truncated,
  }
}
