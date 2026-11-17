// What the right panel can show of a delivered file, and the small calculations the viewers share. Pure (no runtime
// imports), so it is unit-tested.

export type PreviewKind =
  | 'markdown' | 'text' | 'csv' | 'html' | 'image' | 'pdf' | 'docx' | 'xlsx' | 'pptx' | 'audio' | 'video' | 'none'

const KINDS: Record<Exclude<PreviewKind, 'none'>, string[]> = {
  markdown: ['md', 'markdown'],
  text: [
    'txt', 'log', 'json', 'jsonl', 'xml', 'yaml', 'yml', 'toml', 'ini', 'conf', 'cfg', 'properties', 'sql', 'sh', 'bat', 'ps1',
    'py', 'js', 'mjs', 'ts', 'tsx', 'jsx', 'vue', 'css', 'scss', 'java', 'kt', 'go', 'rs', 'c', 'h', 'cpp', 'hpp', 'cs', 'rb',
    'php', 'swift', 'lua', 'tex', 'srt', 'vtt',
  ],
  csv: ['csv', 'tsv'],
  html: ['html', 'htm'],
  image: ['png', 'jpg', 'jpeg', 'gif', 'webp', 'bmp', 'svg', 'ico', 'avif'],
  pdf: ['pdf'],
  docx: ['docx'],
  xlsx: ['xlsx', 'xlsm'],
  pptx: ['pptx'],
  audio: ['mp3', 'wav', 'm4a', 'ogg', 'oga', 'flac', 'aac'],
  video: ['mp4', 'webm', 'm4v', 'ogv'],
}

/** The extension of a file name in lower case, without the dot ('' when it has none). */
export function extOf(name: string): string {
  const base = name.slice(Math.max(name.lastIndexOf('/'), name.lastIndexOf('\\')) + 1)
  const dot = base.lastIndexOf('.')
  return dot > 0 && dot < base.length - 1 ? base.slice(dot + 1).toLowerCase() : ''
}

/** How the panel shows a file; 'none' for formats it cannot (old .doc/.xls/.ppt, archives, ...). */
export function previewKind(name: string): PreviewKind {
  const ext = extOf(name)
  if (!ext) return 'none'
  for (const kind of Object.keys(KINDS) as Exclude<PreviewKind, 'none'>[]) {
    if (KINDS[kind].includes(ext)) return kind
  }
  return 'none'
}

const MIME: Record<string, string> = {
  pdf: 'application/pdf', png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', gif: 'image/gif', webp: 'image/webp',
  bmp: 'image/bmp', svg: 'image/svg+xml', ico: 'image/x-icon', avif: 'image/avif', mp3: 'audio/mpeg', wav: 'audio/wav',
  m4a: 'audio/mp4', ogg: 'audio/ogg', oga: 'audio/ogg', flac: 'audio/flac', aac: 'audio/aac', mp4: 'video/mp4',
  m4v: 'video/mp4', webm: 'video/webm', ogv: 'video/ogg',
}

/** The media type a viewer needs on a file's bytes (the server's download type is not trusted to be inline-friendly). */
export function mimeOf(name: string): string {
  return MIME[extOf(name)] || 'application/octet-stream'
}

const MB = 1024 * 1024
const LIMITS: Record<PreviewKind, number> = {
  markdown: 2 * MB, text: 2 * MB, csv: 8 * MB, html: 4 * MB, image: 30 * MB, pdf: 80 * MB,
  docx: 40 * MB, xlsx: 25 * MB, pptx: 60 * MB, audio: 300 * MB, video: 500 * MB, none: 0,
}

/** A file past this size is offered for download instead of being read into the page. */
export function tooLarge(kind: PreviewKind, size: number): boolean {
  return size > LIMITS[kind]
}

/** The size, in bytes, up to which a file of this kind is opened in the panel. */
export function previewLimit(kind: PreviewKind): number {
  return LIMITS[kind]
}

/** Text as people save it: UTF-8 (with or without a BOM), UTF-16 with a BOM, or the Chinese ANSI code page (GB18030). */
export function decodeText(bytes: Uint8Array): string {
  if (bytes.length >= 3 && bytes[0] === 0xef && bytes[1] === 0xbb && bytes[2] === 0xbf) {
    return new TextDecoder('utf-8').decode(bytes.subarray(3))
  }
  if (bytes.length >= 2 && bytes[0] === 0xff && bytes[1] === 0xfe) return new TextDecoder('utf-16le').decode(bytes.subarray(2))
  if (bytes.length >= 2 && bytes[0] === 0xfe && bytes[1] === 0xff) return new TextDecoder('utf-16be').decode(bytes.subarray(2))
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(bytes)
  } catch { /* not UTF-8: a Chinese Windows text file */ }
  try {
    return new TextDecoder('gb18030').decode(bytes)
  } catch {
    return new TextDecoder('utf-8').decode(bytes)
  }
}

/** A .json file laid out with indentation when it parses; anything else exactly as it is. */
export function prettyJson(name: string, text: string): string {
  if (extOf(name) !== 'json' || text.length > MB) return text
  try {
    return JSON.stringify(JSON.parse(text), null, 2)
  } catch {
    return text
  }
}

/** The field separator of a delimited text: tab for .tsv, otherwise whichever of , tab ; | the first line has most of. */
export function csvDelimiter(name: string, text: string): string {
  if (extOf(name) === 'tsv') return '\t'
  const first = text.slice(0, 4000).split(/\r?\n/, 1)[0] || ''
  let best = ','
  let most = 0
  for (const d of [',', '\t', ';', '|']) {
    const n = first.split(d).length - 1
    if (n > most) { best = d; most = n }
  }
  return best
}

/** Delimited text as rows of cells (quotes, doubled quotes and line breaks inside quotes understood), at most `maxRows` rows. */
export function parseCsv(text: string, delimiter = ',', maxRows = 2000): { rows: string[][]; truncated: boolean } {
  const rows: string[][] = []
  let row: string[] = []
  let cell = ''
  let quoted = false
  let i = text.charCodeAt(0) === 0xfeff ? 1 : 0
  const endRow = () => { row.push(cell); rows.push(row); row = []; cell = '' }
  for (; i < text.length; i++) {
    if (rows.length >= maxRows) return { rows, truncated: true }
    const ch = text[i]
    if (quoted) {
      if (ch !== '"') cell += ch
      else if (text[i + 1] === '"') { cell += '"'; i++ }
      else quoted = false
    } else if (ch === '"' && cell === '') {
      quoted = true
    } else if (ch === delimiter) {
      row.push(cell)
      cell = ''
    } else if (ch === '\n' || ch === '\r') {
      if (ch === '\r' && text[i + 1] === '\n') i++
      endRow()
    } else {
      cell += ch
    }
  }
  if (cell !== '' || row.length > 0) endRow()
  return { rows, truncated: false }
}

/** Widths the preview column may take, for a window `viewport` wide with the sidebar taking `sidebar` of it. */
export const PREVIEW_MIN_WIDTH = 400
const PAGE_KEEP = 360 // what the conversation keeps when the preview is as wide as it goes
const PREVIEW_CAP = 1000

export function previewBounds(viewport: number, sidebar: number): { min: number; normal: number; max: number } {
  const room = viewport - sidebar
  const max = Math.max(PREVIEW_MIN_WIDTH, Math.min(PREVIEW_CAP, room - PAGE_KEEP))
  const normal = Math.min(max, Math.max(PREVIEW_MIN_WIDTH + 40, Math.round(room * 0.46)))
  return { min: PREVIEW_MIN_WIDTH, normal, max }
}

/** The width to draw the preview column at: expanded, dragged to a width of the person's choosing, or the usual one. */
export function previewWidth(chosen: number, wide: boolean, viewport: number, sidebar: number): number {
  const b = previewBounds(viewport, sidebar)
  if (wide) return b.max
  if (!Number.isFinite(chosen) || chosen <= 0) return b.normal
  return Math.round(Math.min(b.max, Math.max(b.min, chosen)))
}

/** How much to shrink a page that is `natural` wide to fit `available`; never magnified past its own size. */
export function fitZoom(natural: number, available: number): number {
  if (!(natural > 0) || !(available > 0)) return 1
  return Math.max(0.2, Math.min(1, available / natural))
}
