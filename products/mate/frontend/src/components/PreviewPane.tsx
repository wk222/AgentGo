// A delivered file shown in the right panel: a bar with its name and what can be done with it, and the file itself,
// drawn by the viewer for its kind (preview/). Files the panel cannot draw, or that are too large to read into the
// page, say so and offer the download.
import { computed, defineComponent, type PropType, type VNode } from 'vue'
import { ArrowLeft, AtSign, Copy, Download, Maximize2, Minimize2 } from 'lucide-vue-next'
import { copyToClipboard } from '@agentgo/shared/clipboard'
import { notify } from '@agentgo/shared/ui/notify'
import { formatBytes } from '@agentgo/features/settings/usageModel'
import type { ArtifactRecord } from '@agentgo/shared/ipc/types'
import { fileKind } from '../models/artifactsModel'
import { previewKind, previewLimit, tooLarge } from '../models/previewModel'
import { useMate } from '../state/useMate'
import { downloadAction, Notice } from './preview/Notice'
import { DocxView, PptxView } from './preview/OfficeViews'
import { CsvView, HtmlView, ImageView, MarkdownView, MediaView, PdfView, TextView } from './preview/SimpleViews'
import XlsxView from './preview/XlsxView'

export default defineComponent({
  name: 'MatePreview',
  props: {
    record: { type: Object as PropType<ArtifactRecord>, required: true },
    onBack: { type: Function as PropType<() => void>, default: undefined },
    onReference: { type: Function as PropType<() => void>, default: undefined },
  },
  setup(props) {
    const mate = useMate()
    const kind = computed(() => previewKind(props.record.name))
    const tag = computed(() => fileKind(props.record.name))

    const copyPath = async () => {
      if (await copyToClipboard(props.record.path)) notify.success('已复制路径')
      else notify.error('复制失败')
    }

    const body = (): VNode => {
      const r = props.record
      const k = kind.value
      if (k === 'none') return <Notice text="暂时不能在这里预览这种文件" detail="下载后可以用对应的软件打开。">{downloadAction(r)}</Notice>
      if (tooLarge(k, r.size)) {
        return (
          <Notice text={`文件有 ${formatBytes(r.size)}，超过了预览上限（${formatBytes(previewLimit(k))}）`} detail="下载后可以用对应的软件查看。">
            {downloadAction(r)}
          </Notice>
        )
      }
      // The key makes a different file start from a clean viewer.
      const key = `${r.id}|${r.url}`
      switch (k) {
        case 'markdown': return <MarkdownView key={key} record={r} />
        case 'text': return <TextView key={key} record={r} />
        case 'csv': return <CsvView key={key} record={r} />
        case 'html': return <HtmlView key={key} record={r} />
        case 'image': return <ImageView key={key} record={r} />
        case 'pdf': return <PdfView key={key} record={r} />
        case 'docx': return <DocxView key={key} record={r} />
        case 'xlsx': return <XlsxView key={key} record={r} />
        case 'pptx': return <PptxView key={key} record={r} />
        case 'audio': return <MediaView key={key} record={r} />
        default: return <MediaView key={key} record={r} video />
      }
    }

    return () => {
      const r = props.record
      const { ui } = mate
      const isWorkspace = r.url.startsWith('workspace:')
      return (
        <section class="mt-pv" aria-label={`预览：${r.title || r.name}`}>
          <header class="mt-pv-bar">
            <button type="button" class="mt-icon-btn" title="返回文件列表" aria-label="返回文件列表" onClick={() => (props.onBack ? props.onBack() : mate.closePreview())}>
              <ArrowLeft size={17} />
            </button>
            <span class={['mt-ftype', 'sm', tag.value.kind]} aria-hidden="true">{tag.value.label}</span>
            <div class="mt-pv-title">
              <strong title={r.path}>{r.title || r.name}</strong>
              <span>{r.title && r.title !== r.name ? `${r.name} · ` : ''}{formatBytes(r.size)}</span>
            </div>
            {props.onReference && (
              <button type="button" class="mt-btn" title="引用到输入框让搭档处理" onClick={() => props.onReference?.()}>
                <AtSign size={12} />引用
              </button>
            )}
            <button type="button" class="mt-icon-btn" title="复制路径" aria-label="复制路径" onClick={() => { void copyPath() }}>
              <Copy size={16} />
            </button>
            {!isWorkspace && (
              <a class="mt-icon-btn" title="下载" aria-label="下载" href={r.url} download={r.name} target="_blank" rel="noopener">
                <Download size={16} />
              </a>
            )}
            <button
              type="button"
              class={['mt-icon-btn', ui.previewWide && 'on']}
              title={ui.previewWide ? '还原宽度' : '放大'}
              aria-label={ui.previewWide ? '还原宽度' : '放大'}
              onClick={() => { ui.previewWide = !ui.previewWide }}
            >
              {ui.previewWide ? <Minimize2 size={16} /> : <Maximize2 size={16} />}
            </button>
          </header>
          <div class="mt-pv-body">{body()}</div>
        </section>
      )
    }
  },
})
