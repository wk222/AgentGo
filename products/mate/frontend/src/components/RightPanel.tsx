// Right column ("Context Dock"): 1-click switcher across Workspace Files, Web Browser, Interactive Terminal,
// Task Artifacts, Progress, and Overview — usable on both the Home screen and inside active tasks.
import { computed, defineAsyncComponent, defineComponent, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  ChevronDown, FolderOpen, Globe, Info, ListTodo, Maximize2, Minimize2, Package, PanelRightClose, SquareTerminal,
} from 'lucide-vue-next'
import { useChatContext } from '@agentgo/features/chat/chatContext'
import { activePanelTab, panelTabsFor } from '../models/browserPanel'
import { previewBounds, previewWidth } from '../models/previewModel'
import { buildSteps } from '../models/progressModel'
import { panelTabs, useMate, type PanelTab } from '../state/useMate'
import { useOutputs } from '../state/useOutputs'
import ArtifactsTab from './ArtifactsTab'
import BrowserTab from './BrowserTab'
import FilesTab from './FilesTab'
import OverviewTab from './OverviewTab'
import { MenuItem, Popover } from './Popover'
import PreviewPane from './PreviewPane'
import ProgressTab from './ProgressTab'

const LazyTerminalTab = defineAsyncComponent(() => import('./TerminalTab'))

const META: Record<PanelTab, { label: string; hint: string; Icon: typeof FolderOpen }> = {
  files: { label: '文件', hint: '浏览工作文件夹、预览文档并 @ 引用', Icon: FolderOpen },
  browser: { label: '浏览器', hint: '实时画面、人工接管与网址访问', Icon: Globe },
  terminal: { label: '终端', hint: '交互式命令行，同步工作目录', Icon: SquareTerminal },
  artifacts: { label: '产物', hint: '本任务交付与修改过的文件', Icon: Package },
  progress: { label: '进度', hint: '执行计划与每一步调用明细', Icon: ListTodo },
  overview: { label: '概览', hint: '当前任务设置与一键撤回改动', Icon: Info },
}

const WORKSPACE_QUICK: PanelTab[] = ['files', 'browser', 'terminal']

/** The sidebar's width (tokens.css --sb-width) and the window width below which it floats over the page instead (shell.css). */
const SIDEBAR = 256
const NARROW = 860

export default defineComponent({
  name: 'MatePanel',
  props: {
    /** On the home screen there is no task: offer workspace tabs (files, browser, terminal). */
    browserOnly: { type: Boolean, default: false },
  },
  setup(props) {
    const mate = useMate()
    const ctx = useChatContext()
    const outputs = useOutputs()
    const running = computed(() => buildSteps(ctx.messages).filter(s => s.status === 'running' || s.status === 'waiting').length)
    const menuOpen = ref(false)
    const termMounted = ref(false)

    const viewport = ref(window.innerWidth)
    const onResize = () => { viewport.value = window.innerWidth }
    onMounted(() => window.addEventListener('resize', onResize))
    onBeforeUnmount(() => window.removeEventListener('resize', onResize))

    const count = (tab: PanelTab): number => {
      if (tab === 'artifacts') return outputs.artifacts.value.filter(a => a.status !== 'removed').length
      if (tab === 'progress') return running.value
      return 0
    }

    // Artifact preview belongs to the task it was opened in; workspace filePreview persists across task switches.
    watch(() => ctx.sessionId, () => mate.closePreview())
    watch(() => outputs.artifacts.value, list => {
      const open = mate.ui.preview
      if (open && list.find(a => a.id === open.id)?.status === 'removed') mate.closePreview()
    })

    const tabs = () => panelTabsFor(panelTabs, props.browserOnly)
    const currentTab = () => activePanelTab(tabs(), mate.ui.panelTab)

    watch(currentTab, t => {
      if (t === 'terminal') termMounted.value = true
    }, { immediate: true })

    const sidebarWidth = () => (mate.ui.sidebarOpen && viewport.value > NARROW ? SIDEBAR : 0)
    const columnWide = () => {
      const t = currentTab()
      const filePv = t === 'files' && mate.ui.filePreview !== null
      return mate.ui.previewWide || filePv || ((t === 'browser' || t === 'terminal') && mate.ui.previewWidth <= 0)
    }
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

    const pickTab = (t: PanelTab) => {
      mate.ui.panelTab = t
      menuOpen.value = false
    }

    return () => {
      const { ui } = mate
      const list = tabs()
      const tab = currentTab()
      const meta = META[tab]
      const ActiveIcon = meta.Icon
      const artPreviewing = tab === 'artifacts' && ui.preview !== null
      const filePreviewing = tab === 'files' && ui.filePreview !== null
      const isTerm = tab === 'terminal'
      const flush = artPreviewing || filePreviewing || isTerm
      const canResize = artPreviewing || filePreviewing || tab === 'browser' || tab === 'terminal' || (tab === 'files' && ui.previewWidth > 0)
      const canMax = tab === 'files' || tab === 'browser' || tab === 'terminal'
      const maxed = canMax && ui.browserMax
      const width = columnWidth()
      const bounds = previewBounds(viewport.value, sidebarWidth())
      const quickList = list.filter(t => WORKSPACE_QUICK.includes(t))
      const n = count(tab)

      return (
        <aside
          class={['mt-panel', canResize && 'previewing', maxed && 'maximized', resizing.value && 'resizing']}
          style={canResize ? { width: `${width}px` } : undefined}
          aria-label="随手工作台"
        >
          {!maxed && (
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
            <div class="mt-dock-left">
              <Popover open={menuOpen.value} placement="bottom" align="start" width={248} onClose={() => { menuOpen.value = false }}>
                {{
                  trigger: () => (
                    <button
                      type="button"
                      class={['mt-dock-picker', menuOpen.value && 'open']}
                      aria-haspopup="menu"
                      aria-expanded={menuOpen.value}
                      onClick={() => { menuOpen.value = !menuOpen.value }}
                    >
                      <ActiveIcon size={15} />
                      <span>{meta.label}</span>
                      {n > 0 && <em class="mt-tab-count">{n}</em>}
                      <ChevronDown size={13} class="mt-dock-caret" />
                    </button>
                  ),
                  default: () => (
                    <>
                      {list.map(t => {
                        const m = META[t]
                        const Icon = m.Icon
                        const cnt = count(t)
                        return (
                          <MenuItem
                            key={t}
                            label={cnt > 0 ? `${m.label} (${cnt})` : m.label}
                            hint={m.hint}
                            selected={tab === t}
                            onSelect={() => pickTab(t)}
                          >
                            {{ icon: () => <Icon size={15} /> }}
                          </MenuItem>
                        )
                      })}
                    </>
                  ),
                }}
              </Popover>

              {quickList.length > 1 && (
                <div class="mt-dock-quick" role="group" aria-label="快速切换工具">
                  {quickList.map(t => {
                    const m = META[t]
                    const Icon = m.Icon
                    const on = tab === t
                    return (
                      <button
                        key={t}
                        type="button"
                        class={['mt-dock-qbtn', on && 'on']}
                        title={`切换到${m.label}`}
                        aria-label={`切换到${m.label}`}
                        aria-pressed={on}
                        onClick={() => pickTab(t)}
                      >
                        <Icon size={14} />
                      </button>
                    )
                  })}
                </div>
              )}
            </div>

            <div class="mt-panel-actions">
              {canMax && (
                <button
                  type="button"
                  class="mt-icon-btn"
                  aria-pressed={maxed}
                  title={maxed ? '还原（回到任务旁边）' : `放大${meta.label}视图`}
                  aria-label={maxed ? `还原${meta.label}视图` : `放大${meta.label}视图`}
                  onClick={() => { ui.browserMax = !ui.browserMax }}
                >
                  {maxed ? <Minimize2 size={16} /> : <Maximize2 size={16} />}
                </button>
              )}
              <button type="button" class="mt-icon-btn" title="收起面板 (Ctrl+J)" aria-label="收起面板" onClick={mate.togglePanel}>
                <PanelRightClose size={17} />
              </button>
            </div>
          </div>
          <div class={['mt-panel-body', flush && 'flush']} role="tabpanel">
            {tab === 'files' && <FilesTab />}
            {tab === 'browser' && <BrowserTab />}
            {termMounted.value && (
              <div class="mt-term-keep" v-show={isTerm}>
                <LazyTerminalTab active={isTerm} />
              </div>
            )}
            {tab === 'artifacts' && (ui.preview ? <PreviewPane record={ui.preview} /> : <ArtifactsTab outputs={outputs} />)}
            {tab === 'progress' && <ProgressTab />}
            {tab === 'overview' && <OverviewTab />}
          </div>
        </aside>
      )
    }
  },
})
