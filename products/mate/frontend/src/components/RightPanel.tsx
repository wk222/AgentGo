// Right column: what this task produced (files), how far it is (progress) and how it runs
// (overview). Shown on the task page; folded away with the button in the task header.
// A delivered file opened from "产物" (or from its card in the conversation) takes the column over as a preview,
// which can be dragged wider or expanded.
import { computed, defineComponent, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Maximize2, Minimize2, PanelRightClose } from 'lucide-vue-next'
import { activePanelTab, panelTabsFor } from '../models/browserPanel'
import { buildSteps } from '../models/progressModel'
import { previewBounds, previewWidth } from '../models/previewModel'
import { panelTabs, useMate, type PanelTab } from '../state/useMate'
import { useChatContext } from '@agentgo/features/chat/chatContext'
import { useOutputs } from '../state/useOutputs'
import ArtifactsTab from './ArtifactsTab'
import BrowserTab from './BrowserTab'
import OverviewTab from './OverviewTab'
import PreviewPane from './PreviewPane'
import ProgressTab from './ProgressTab'

const LABELS: Record<PanelTab, string> = { artifacts: '产物', progress: '进度', browser: '浏览器', overview: '概览' }
/** The sidebar's width (tokens.css --sb-width) and the window width below which it floats over the page instead (shell.css). */
const SIDEBAR = 264
const NARROW = 860

export default defineComponent({
  name: 'MatePanel',
  props: {
    /** On the home screen there is no task: the column offers the browser only. */
    browserOnly: { type: Boolean, default: false },
  },
  setup(props) {
    const mate = useMate()
    const ctx = useChatContext()
    const outputs = useOutputs()
    const running = computed(() => buildSteps(ctx.messages).filter(s => s.status === 'running' || s.status === 'waiting').length)

    const viewport = ref(window.innerWidth)
    const onResize = () => { viewport.value = window.innerWidth }
    onMounted(() => window.addEventListener('resize', onResize))
    onBeforeUnmount(() => window.removeEventListener('resize', onResize))

    const count = (tab: PanelTab): number => {
      if (tab === 'artifacts') return outputs.artifacts.value.filter(a => a.status !== 'removed').length
      if (tab === 'progress') return running.value
      return 0
    }

    // A preview belongs to the task it was opened in, and goes when its file is removed.
    watch(() => ctx.sessionId, () => mate.closePreview())
    watch(() => outputs.artifacts.value, list => {
      const open = mate.ui.preview
      if (open && list.find(a => a.id === open.id)?.status === 'removed') mate.closePreview()
    })

    const sidebarWidth = () => (mate.ui.sidebarOpen && viewport.value > NARROW ? SIDEBAR : 0)
    // A page is drawn small in a narrow column, so on the browser tab the column starts as wide as it goes; dragging its
    // edge sets another width, and going back to the usual one (double-click, Enter) means the widest again.
    const tabs = () => panelTabsFor(panelTabs, props.browserOnly)
    const currentTab = () => activePanelTab(tabs(), mate.ui.panelTab)
    const columnWide = () => mate.ui.previewWide || (currentTab() === 'browser' && mate.ui.previewWidth <= 0)
    const columnWidth = () => previewWidth(mate.ui.previewWidth, columnWide(), viewport.value, sidebarWidth())

    // Dragging the left edge sets the width; double-click puts it back to the usual one.
    const resizing = ref(false)
    const startDrag = (e: PointerEvent) => {
      const { ui } = mate
      const handle = e.currentTarget as HTMLElement
      const bounds = previewBounds(viewport.value, sidebarWidth())
      const startX = e.clientX
      const startW = columnWidth()
      handle.setPointerCapture(e.pointerId)
      resizing.value = true
      const move = (ev: PointerEvent) => {
        ui.previewWide = false
        ui.previewWidth = Math.round(Math.min(bounds.max, Math.max(bounds.min, startW + (startX - ev.clientX))))
      }
      const stop = (ev: PointerEvent) => {
        if (handle.hasPointerCapture(ev.pointerId)) handle.releasePointerCapture(ev.pointerId)
        handle.removeEventListener('pointermove', move)
        handle.removeEventListener('pointerup', stop)
        handle.removeEventListener('pointercancel', stop)
        resizing.value = false
      }
      handle.addEventListener('pointermove', move)
      handle.addEventListener('pointerup', stop)
      handle.addEventListener('pointercancel', stop)
      e.preventDefault()
    }
    const resetWidth = () => {
      mate.ui.previewWidth = 0
      mate.ui.previewWide = false
    }
    // The same from the keyboard (the "window splitter" pattern): ← wider, → narrower (Shift: bigger steps), Home widest,
    // End narrowest, Enter back to the usual width.
    const nudge = (e: KeyboardEvent) => {
      const { ui } = mate
      if (e.key === 'Enter') {
        e.preventDefault()
        resetWidth()
        return
      }
      const bounds = previewBounds(viewport.value, sidebarWidth())
      const now = columnWidth()
      const step = e.shiftKey ? 96 : 24
      const next = e.key === 'ArrowLeft' ? now + step : e.key === 'ArrowRight' ? now - step : e.key === 'Home' ? bounds.max : e.key === 'End' ? bounds.min : null
      if (next === null) return
      e.preventDefault()
      ui.previewWide = false
      ui.previewWidth = Math.round(Math.min(bounds.max, Math.max(bounds.min, next)))
    }

    return () => {
      const { ui } = mate
      const tab = currentTab()
      const previewing = ui.preview !== null && tab === 'artifacts'
      // A web page needs room as much as a preview does: the column widens (and can be dragged) on that tab too.
      const onBrowser = tab === 'browser'
      const wide = previewing || onBrowser
      const maxed = onBrowser && ui.browserMax
      const width = columnWidth()
      const bounds = previewBounds(viewport.value, sidebarWidth())
      return (
        <aside
          class={['mt-panel', wide && 'previewing', maxed && 'maximized', resizing.value && 'resizing']}
          style={wide ? { width: `${width}px` } : undefined}
          aria-label="任务详情"
        >
          {wide && !maxed && (
            <div
              class="mt-resizer"
              role="separator"
              tabindex={0}
              aria-orientation="vertical"
              aria-valuemin={bounds.min}
              aria-valuemax={bounds.max}
              aria-valuenow={width}
              aria-label="调整面板宽度"
              title="拖动调整宽度，双击还原"
              onPointerdown={startDrag}
              onDblclick={resetWidth}
              onKeydown={nudge}
            />
          )}
          <div class="mt-panel-head">
            <div class="mt-tabs" role="tablist">
              {tabs().map(t => (
                <button
                  key={t}
                  type="button"
                  role="tab"
                  aria-selected={tab === t}
                  class={['mt-tab', tab === t && 'active']}
                  onClick={() => { ui.panelTab = t }}
                >
                  {LABELS[t]}
                  {count(t) > 0 && <span class="mt-tab-count">{count(t)}</span>}
                </button>
              ))}
            </div>
            <div class="mt-panel-actions">
              {onBrowser && (
                <button
                  type="button" class="mt-icon-btn" aria-pressed={maxed}
                  title={maxed ? '还原（回到任务旁边）' : '放大到整个窗口，页面更大更清楚'}
                  aria-label={maxed ? '还原浏览器大小' : '放大浏览器'}
                  onClick={() => { ui.browserMax = !ui.browserMax }}
                >
                  {maxed ? <Minimize2 size={16} /> : <Maximize2 size={16} />}
                </button>
              )}
              <button type="button" class="mt-icon-btn" title="收起面板" aria-label="收起面板" onClick={mate.togglePanel}>
                <PanelRightClose size={17} />
              </button>
            </div>
          </div>
          <div class={['mt-panel-body', previewing && 'flush']} role="tabpanel">
            {tab === 'artifacts' && (ui.preview ? <PreviewPane record={ui.preview} /> : <ArtifactsTab outputs={outputs} />)}
            {tab === 'progress' && <ProgressTab />}
            {tab === 'browser' && <BrowserTab />}
            {tab === 'overview' && <OverviewTab />}
          </div>
        </aside>
      )
    }
  },
})
