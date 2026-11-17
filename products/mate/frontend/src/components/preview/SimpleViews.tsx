// Viewers for the files a browser can show on its own: Markdown, plain text and code, delimited tables, HTML, images,
// PDF, audio and video. Each reads the file from the record's URL and draws it; Office files are in OfficeViews.
import { computed, defineComponent, ref, type PropType } from 'vue'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import type { ArtifactRecord } from '@agentgo/shared/ipc/types'
import { csvDelimiter, parseCsv, prettyJson } from '../../models/previewModel'
import { useBlobUrl, useFileText } from '../../state/useFileData'
import { Notice, whenReady } from './Notice'

export const recordProp = { record: { type: Object as PropType<ArtifactRecord>, required: true } } as const

export const MarkdownView = defineComponent({
  name: 'PvMarkdown',
  props: recordProp,
  setup(props) {
    const file = useFileText(() => props.record)
    const html = computed(() => {
      const f = file.value
      if (f.state !== 'ready') return ''
      try {
        const clean = DOMPurify.sanitize(marked.parse(f.value, { gfm: true, breaks: true }) as string)
        return clean.replace(/<a /g, '<a target="_blank" rel="noopener noreferrer" ')
      } catch {
        return '<p>这份 Markdown 没能解析，可以下载后查看。</p>'
      }
    })
    return () => whenReady(file.value, props.record, () => <article class="mt-pv-doc mt-pv-md" innerHTML={html.value} />)
  },
})

export const TextView = defineComponent({
  name: 'PvText',
  props: recordProp,
  setup(props) {
    const file = useFileText(() => props.record)
    return () => whenReady(file.value, props.record, text => <pre class="mt-pv-code">{prettyJson(props.record.name, text)}</pre>)
  },
})

export const CsvView = defineComponent({
  name: 'PvCsv',
  props: recordProp,
  setup(props) {
    const file = useFileText(() => props.record)
    const parsed = computed(() => {
      const f = file.value
      return f.state === 'ready' ? parseCsv(f.value, csvDelimiter(props.record.name, f.value)) : { rows: [] as string[][], truncated: false }
    })
    return () => whenReady(file.value, props.record, () => {
      const { rows, truncated } = parsed.value
      if (rows.length === 0) return <Notice kind="info" text="这是一个空表格" />
      const width = rows.reduce((n, r) => Math.max(n, r.length), 0)
      const cells = (row: string[], tag: 'th' | 'td') => Array.from({ length: width }, (_, i) => {
        const Tag = tag
        return <Tag key={i}>{row[i] ?? ''}</Tag>
      })
      return (
        <div class="mt-pv-grid">
          <table class="mt-pv-table">
            <thead><tr>{cells(rows[0], 'th')}</tr></thead>
            <tbody>{rows.slice(1).map((r, i) => <tr key={i}>{cells(r, 'td')}</tr>)}</tbody>
          </table>
          {truncated && <p class="mt-pv-more">只显示了前 {rows.length} 行，完整内容请下载后查看。</p>}
        </div>
      )
    })
  },
})

export const HtmlView = defineComponent({
  name: 'PvHtml',
  props: recordProp,
  setup(props) {
    const file = useFileText(() => props.record)
    // Scripts may run, but in a frame of their own with no access to this app, its storage or its session.
    return () => whenReady(file.value, props.record, text => (
      <iframe class="mt-pv-frame" sandbox="allow-scripts allow-popups" srcdoc={text} title={props.record.name} />
    ))
  },
})

export const ImageView = defineComponent({
  name: 'PvImage',
  props: recordProp,
  setup(props) {
    const src = useBlobUrl(() => props.record)
    const actual = ref(false)
    return () => whenReady(src.value, props.record, url => (
      <div
        class={['mt-pv-image', actual.value && 'actual']}
        title={actual.value ? '点击缩小到适合窗口' : '点击查看原始大小'}
        onClick={() => { actual.value = !actual.value }}
      >
        <img src={url} alt={props.record.name} draggable={false} />
      </div>
    ))
  },
})

export const PdfView = defineComponent({
  name: 'PvPdf',
  props: recordProp,
  setup(props) {
    const src = useBlobUrl(() => props.record)
    return () => whenReady(src.value, props.record, url => <iframe class="mt-pv-frame pdf" src={`${url}#navpanes=0`} title={props.record.name} />)
  },
})

export const MediaView = defineComponent({
  name: 'PvMedia',
  props: { ...recordProp, video: { type: Boolean, default: false } },
  setup(props) {
    const src = useBlobUrl(() => props.record)
    return () => whenReady(src.value, props.record, url => (
      <div class="mt-pv-media">
        {props.video ? <video src={url} controls /> : <audio src={url} controls />}
      </div>
    ))
  },
})
