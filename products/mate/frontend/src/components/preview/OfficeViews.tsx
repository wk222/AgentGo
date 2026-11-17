// Viewers for Word and PowerPoint files. The renderers (docx-preview, pptx-preview) are large, so each is loaded the first
// time a file of its kind is opened. Pages are laid out at their own size and shrunk to the panel's width, never magnified.
import { defineComponent, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { blankChartTitle, isChartPart } from '../../models/pptxModel'
import { fitZoom } from '../../models/previewModel'
import { useFileBytes } from '../../state/useFileData'
import { downloadAction, failedNotice, Notice } from './Notice'
import { recordProp } from './SimpleViews'

/** Room left clear beside a page, in px. */
const PAGE_PAD = 28

/** The deck with a blank title on every chart that has none (the previewer would head each "图表标题"). Decks without
 * such a chart are passed through untouched, without being unzipped twice. */
async function withoutPlaceholderTitles(bytes: ArrayBuffer): Promise<ArrayBuffer> {
  const { default: Zip } = await import('jszip')
  const zip = await Zip.loadAsync(bytes)
  let changed = false
  for (const path of Object.keys(zip.files).filter(isChartPart)) {
    const xml = await zip.file(path)!.async('string')
    const fixed = blankChartTitle(xml)
    if (fixed !== xml) {
      zip.file(path, fixed)
      changed = true
    }
  }
  return changed ? zip.generateAsync({ type: 'arraybuffer' }) : bytes
}

/** Calls `fn` after the element's width changes, at most once per frame. */
function onWidthChange(el: () => HTMLElement | null, fn: () => void) {
  let watcher: ResizeObserver | null = null
  let frame = 0
  onMounted(() => {
    const target = el()
    if (!target || typeof ResizeObserver === 'undefined') return
    let last = target.clientWidth
    watcher = new ResizeObserver(() => {
      if (Math.abs(target.clientWidth - last) < 2) return
      last = target.clientWidth
      cancelAnimationFrame(frame)
      frame = requestAnimationFrame(fn)
    })
    watcher.observe(target)
  })
  onBeforeUnmount(() => {
    watcher?.disconnect()
    cancelAnimationFrame(frame)
  })
}

export const DocxView = defineComponent({
  name: 'PvDocx',
  props: recordProp,
  setup(props) {
    const file = useFileBytes(() => props.record)
    const box = ref<HTMLElement | null>(null)
    const host = ref<HTMLElement | null>(null)
    const styles = ref<HTMLElement | null>(null)
    const drawing = ref(false)
    const failed = ref('')
    let natural = 0

    const refit = () => {
      if (!box.value || !host.value || natural <= 0) return
      host.value.style.zoom = String(fitZoom(natural, box.value.clientWidth - PAGE_PAD))
    }

    const draw = async (bytes: ArrayBuffer) => {
      await nextTick()
      const el = host.value
      if (!el) return
      drawing.value = true
      failed.value = ''
      try {
        const { renderAsync } = await import('docx-preview')
        el.style.zoom = '1'
        el.innerHTML = ''
        await renderAsync(bytes, el, styles.value || undefined, {
          className: 'docx', inWrapper: true, breakPages: true, ignoreLastRenderedPageBreak: true,
          renderHeaders: true, renderFooters: true, renderFootnotes: true, renderEndnotes: true, useBase64URL: true,
        })
        natural = el.querySelector<HTMLElement>('section.docx')?.offsetWidth || 0
        refit()
      } catch (e) {
        failed.value = String((e as Error)?.message || e)
      } finally {
        drawing.value = false
      }
    }

    watch(() => file.value, f => { if (f.state === 'ready') void draw(f.value) }, { immediate: true })
    onWidthChange(() => box.value, refit)

    return () => {
      const f = file.value
      return (
        <div class="mt-pv-office" ref={box}>
          <div class="mt-pv-hidden" ref={styles} />
          <div class="mt-pv-docx" ref={host} />
          {(f.state === 'loading' || drawing.value) && <Notice kind="loading" text={f.state === 'loading' ? '正在打开…' : '正在排版…'} />}
          {f.state === 'error' && <Notice kind="error" text="没能打开这个文件" detail={f.message}>{downloadAction(props.record)}</Notice>}
          {failed.value && failedNotice(props.record, '这份文档没能显示出来', ' Word 文档', failed.value)}
        </div>
      )
    }
  },
})

export const PptxView = defineComponent({
  name: 'PvPptx',
  props: recordProp,
  setup(props) {
    const file = useFileBytes(() => props.record)
    const box = ref<HTMLElement | null>(null)
    const host = ref<HTMLElement | null>(null)
    const drawing = ref(false)
    const failed = ref('')
    let previewer: { destroy?: () => void } | null = null
    let repairedFrom: ArrayBuffer | null = null
    let repaired: ArrayBuffer | null = null
    let seq = 0

    const draw = async () => {
      const f = file.value
      if (f.state !== 'ready') return
      await nextTick()
      const el = host.value
      const area = box.value
      if (!el || !area) return
      const mine = ++seq
      drawing.value = true
      failed.value = ''
      try {
        const { init } = await import('pptx-preview')
        if (mine !== seq) return
        previewer?.destroy?.()
        el.innerHTML = ''
        // The renderer fixes its own width, so a resized panel draws the deck again.
        const p = init(el, { width: Math.max(260, Math.round(area.clientWidth - PAGE_PAD)), mode: 'list' })
        previewer = p
        // Repaired once per file: a resized panel draws the same deck again.
        if (repairedFrom !== f.value) {
          repaired = await withoutPlaceholderTitles(f.value)
          repairedFrom = f.value
        }
        if (mine !== seq || !repaired) return
        await p.preview(repaired)
      } catch (e) {
        if (mine === seq) failed.value = String((e as Error)?.message || e)
      } finally {
        if (mine === seq) drawing.value = false
      }
    }

    watch(() => file.value, () => { void draw() }, { immediate: true })
    onWidthChange(() => box.value, () => { void draw() })
    onBeforeUnmount(() => { seq++; previewer?.destroy?.() })

    return () => {
      const f = file.value
      return (
        <div class="mt-pv-office" ref={box}>
          <div class="mt-pv-pptx" ref={host} />
          {(f.state === 'loading' || drawing.value) && <Notice kind="loading" text={f.state === 'loading' ? '正在打开…' : '正在排版…'} />}
          {f.state === 'error' && <Notice kind="error" text="没能打开这个文件" detail={f.message}>{downloadAction(props.record)}</Notice>}
          {failed.value && failedNotice(props.record, '这份演示文稿没能显示出来', '演示文稿', failed.value)}
        </div>
      )
    }
  },
})
