// Viewer for Excel files: a grid with column letters and row numbers, the file's own number formats, colours, merged cells
// and widths, its frozen header rows kept in view, and the sheets as tabs along the bottom. The workbook is read here from
// its XML parts (xlsxModel); the zip is opened with JSZip, loaded the first time a workbook is opened.
import { defineComponent, ref, shallowRef, watch, type VNode } from 'vue'
import type JSZip from 'jszip'
import {
  colName, DEFAULT_COL_PX, DEFAULT_ROW_PX, parseSheet, workbookContext,
  type XCell, type XContext, type XMerge, type XSheet,
} from '../../models/xlsxModel'
import { useFileBytes } from '../../state/useFileData'
import { downloadAction, failedNotice, Notice } from './Notice'
import { recordProp } from './SimpleViews'

const ROWS_AT_FIRST = 200
const ROWS_MORE = 400
/** Width of the row-number column and height of the column-letter row, in px. */
const GUTTER = 46
const HEAD = 24

function cellStyle(cell: XCell | undefined, sticky: { top?: number; left?: number }): Record<string, string> | undefined {
  const s: Record<string, string> = {}
  if (cell) {
    if (cell.al) s.textAlign = cell.al
    if (cell.b) s.fontWeight = '600'
    if (cell.i) s.fontStyle = 'italic'
    if (cell.c) s.color = cell.c
    if (cell.bg) s.background = cell.bg
    if (cell.wrap) { s.whiteSpace = 'pre-wrap'; s.wordBreak = 'break-word' }
  }
  if (sticky.top !== undefined || sticky.left !== undefined) {
    s.position = 'sticky'
    s.zIndex = sticky.top !== undefined && sticky.left !== undefined ? '3' : sticky.top !== undefined ? '2' : '1'
    if (sticky.top !== undefined) s.top = `${sticky.top}px`
    if (sticky.left !== undefined) s.left = `${sticky.left}px`
    if (!s.background) s.background = '#fff'
  }
  return Object.keys(s).length > 0 ? s : undefined
}

/** The sheet as a table: `shown` rows, merged cells spanning, frozen rows and columns sticky. */
function sheetTable(s: XSheet, shown: number): VNode {
  const nCols = Math.max(s.colCount, 1)
  const nRows = Math.min(s.rowCount, shown)
  const widths = Array.from({ length: nCols }, (_, c) => s.cols[c] ?? DEFAULT_COL_PX)
  const rowH = (r: number) => s.heights[r] ?? DEFAULT_ROW_PX

  const origin = new Map<string, XMerge>()
  const covered = new Set<string>()
  for (const m of s.merges) {
    origin.set(`${m.r},${m.c}`, m)
    for (let r = m.r; r < m.r + m.rows; r++) {
      for (let c = m.c; c < m.c + m.cols; c++) if (r !== m.r || c !== m.c) covered.add(`${r},${c}`)
    }
  }
  const top: number[] = []
  let y = HEAD
  for (let r = 0; r < Math.min(s.frozenRows, nRows); r++) { top[r] = y; y += rowH(r) }
  const left: number[] = []
  let x = GUTTER
  for (let c = 0; c < Math.min(s.frozenCols, nCols); c++) { left[c] = x; x += widths[c] }

  const body: VNode[] = []
  for (let r = 0; r < nRows; r++) {
    if (rowH(r) === 0) continue
    const cells: VNode[] = []
    for (let c = 0; c < nCols; c++) {
      const key = `${r},${c}`
      if (covered.has(key)) continue
      const cell = s.rows[r]?.[c]
      const span = origin.get(key)
      cells.push(
        <td
          key={c}
          class={['mt-xl-c', cell?.err && 'err', cell?.f && 'formula']}
          colspan={span?.cols}
          rowspan={span?.rows}
          style={cellStyle(cell, { top: top[r], left: left[c] })}
        >
          {cell?.t}
        </td>,
      )
    }
    body.push(<tr key={r} style={{ height: `${rowH(r)}px` }}><th class="mt-xl-rn" scope="row">{r + 1}</th>{cells}</tr>)
  }

  return (
    <table class="mt-xl" style={{ width: `${GUTTER + widths.reduce((a, b) => a + b, 0)}px` }}>
      <colgroup>
        <col style={{ width: `${GUTTER}px` }} />
        {widths.map((w, c) => <col key={c} style={{ width: `${w}px`, visibility: w === 0 ? 'collapse' : 'visible' }} />)}
      </colgroup>
      <thead>
        <tr style={{ height: `${HEAD}px` }}>
          <th class="mt-xl-corner" />
          {widths.map((_, c) => <th key={c} class="mt-xl-cn" scope="col">{colName(c)}</th>)}
        </tr>
      </thead>
      <tbody>{body}</tbody>
    </table>
  )
}

export default defineComponent({
  name: 'PvXlsx',
  props: recordProp,
  setup(props) {
    const file = useFileBytes(() => props.record)
    const book = shallowRef<null | { zip: JSZip; ctx: XContext }>(null)
    const sheet = shallowRef<XSheet | null>(null)
    const active = ref(0)
    const shown = ref(ROWS_AT_FIRST)
    const busy = ref(true)
    const failed = ref('')

    const openSheet = async (i: number) => {
      const b = book.value
      if (!b) return
      busy.value = true
      try {
        const entry = b.ctx.sheets[i]
        const xml = (await b.zip.file(entry.path)?.async('string')) || ''
        sheet.value = parseSheet(xml, b.ctx, entry.name)
        active.value = i
        shown.value = ROWS_AT_FIRST
      } catch (e) {
        failed.value = String((e as Error)?.message || e)
      } finally {
        busy.value = false
      }
    }

    watch(() => file.value, async f => {
      if (f.state !== 'ready') return
      busy.value = true
      failed.value = ''
      book.value = null
      sheet.value = null
      try {
        const { default: Zip } = await import('jszip')
        const zip = await Zip.loadAsync(f.value)
        const read = async (path: string) => (await zip.file(path)?.async('string')) || ''
        const ctx = workbookContext({
          workbook: await read('xl/workbook.xml'),
          rels: await read('xl/_rels/workbook.xml.rels'),
          shared: await read('xl/sharedStrings.xml'),
          styles: await read('xl/styles.xml'),
          theme: await read('xl/theme/theme1.xml'),
        })
        if (ctx.sheets.length === 0) throw new Error('这个工作簿里没有工作表')
        book.value = { zip, ctx }
        await openSheet(Math.max(0, ctx.sheets.findIndex(s => !s.hidden)))
      } catch (e) {
        failed.value = String((e as Error)?.message || e)
        busy.value = false
      }
    }, { immediate: true })

    return () => {
      const f = file.value
      const s = sheet.value
      const b = book.value
      return (
        <div class="mt-xl-wrap">
          {s && (
            <div class="mt-xl-scroll">
              {sheetTable(s, shown.value)}
              {shown.value < s.rowCount && (
                <button type="button" class="mt-link mt-xl-more" onClick={() => { shown.value += ROWS_MORE }}>
                  显示更多行（还有 {s.rowCount - shown.value} 行）
                </button>
              )}
              {s.truncated && shown.value >= s.rowCount && <p class="mt-pv-more">只显示了前 {s.rowCount} 行、{s.colCount} 列，完整内容请下载后查看。</p>}
              {s.rowCount === 0 && <p class="mt-pv-more">这张工作表是空的。</p>}
            </div>
          )}
          {b && b.ctx.sheets.length > 0 && (
            <nav class="mt-xl-tabs" aria-label="工作表">
              {b.ctx.sheets.map((entry, i) => !entry.hidden && (
                <button key={i} type="button" class={['mt-xl-tab', i === active.value && 'active']} onClick={() => { void openSheet(i) }}>
                  {entry.name}
                </button>
              ))}
            </nav>
          )}
          {(f.state === 'loading' || (busy.value && !s)) && <Notice kind="loading" text="正在打开…" />}
          {f.state === 'error' && <Notice kind="error" text="没能打开这个文件" detail={f.message}>{downloadAction(props.record)}</Notice>}
          {failed.value && failedNotice(props.record, '这份表格没能显示出来', ' Excel 工作簿', failed.value)}
        </div>
      )
    }
  },
})
