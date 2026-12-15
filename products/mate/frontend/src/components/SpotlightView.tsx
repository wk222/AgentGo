// Compact AlwaysOnTop Spotlight capsule (?view=spotlight) for desktop companion mode.
import { computed, defineComponent, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { ArrowUpRight, BellRing, Check, CornerDownLeft, LayoutGrid, Sparkles, Workflow, X } from 'lucide-vue-next'
import type { ProactiveDelivery } from '@agentgo/shared/ipc/types'
import { wailsCall, wailsCallUrgent } from '@agentgo/shared/wails'
import type { ProactiveItemAction } from '@agentgo/stores/useProactive'
import { bindingMeta, formatRelTime, isHandledItem, sourceLabel } from '../models/proactiveModel'
import BrandMark from './BrandMark'

export default defineComponent({
  name: 'SpotlightView',
  setup() {
    const query = ref('')
    const sending = ref(false)
    const topItem = ref<ProactiveDelivery | null>(null)
    const unread = ref(0)
    const inputEl = ref<HTMLInputElement | null>(null)

    const refresh = async () => {
      try {
        const res = await wailsCall('ListProactiveInbox', 5, false)
        const list = Array.isArray(res?.items) ? res.items.filter(it => !isHandledItem(it)) : []
        topItem.value = list[0] || null
        unread.value = Number(res?.unread ?? list.length)
      } catch {
        topItem.value = null
      }
    }

    const close = () => {
      void wailsCallUrgent('HideAuxWindow', 2000, 'mate-spotlight').catch(() => {})
    }

    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault()
        close()
      }
    }

    onMounted(() => {
      window.addEventListener('keydown', onKey)
      void refresh()
      void nextTick(() => inputEl.value?.focus())
    })
    onBeforeUnmount(() => {
      window.removeEventListener('keydown', onKey)
    })

    const submit = async () => {
      const text = query.value.trim()
      if (!text || sending.value) return
      sending.value = true
      try {
        const created = await wailsCall('NewSession', text.slice(0, 32)) as Record<string, any>
        const sid = String(created?.id || created?.session?.id || '')
        query.value = ''
        if (sid) {
          await wailsCall('StartBackgroundTask', 'wake', sid, text)
          await wailsCallUrgent('FocusMainWindow', 3000, `session:${sid}`)
        } else {
          await wailsCallUrgent('FocusMainWindow', 3000, 'main')
        }
      } finally {
        sending.value = false
      }
    }

    const binding = computed(() => (topItem.value ? bindingMeta(topItem.value) : null))

    const runTop = async (action: ProactiveItemAction) => {
      const it = topItem.value
      if (!it) return
      const res = await wailsCall('ActOnProactiveItem', it.id, action, '')
      if (res?.open_app || res?.session_id || action === 'promote_workflow') {
        await wailsCallUrgent('FocusMainWindow', 3000, res?.session_id ? `session:${res.session_id}` : 'proactive')
        return
      }
      await refresh()
    }

    return () => (
      <div class="mt-spotlight">
        <header class="mt-spot-head">
          <div class="mt-spot-brand">
            <BrandMark size="sm" />
            <strong>Work Partner · 快速胶囊</strong>
          </div>
          <div class="mt-spot-head-actions">
            <span class="mt-spot-hint">Esc 隐藏</span>
            <button type="button" class="mt-icon-btn" title="关闭胶囊" aria-label="关闭胶囊" onClick={close}>
              <X size={14} />
            </button>
          </div>
        </header>

        <div class="mt-spot-input-wrap">
          <Sparkles size={16} />
          <input
            ref={inputEl}
            class="mt-spot-input"
            placeholder="随时下达一句话任务，回车立刻在后台开始并打开主窗口…"
            value={query.value}
            onInput={(e: Event) => { query.value = (e.target as HTMLInputElement).value }}
            onKeydown={(e: KeyboardEvent) => { if (e.key === 'Enter' && !e.isComposing) void submit() }}
          />
          <button type="button" class="mt-btn primary" disabled={!query.value.trim() || sending.value} onClick={() => void submit()}>
            <CornerDownLeft size={13} />{sending.value ? '启动中…' : '执行'}
          </button>
        </div>

        <div class="mt-spot-body">
          {topItem.value ? (
            <div class="mt-spot-card">
              <div class="mt-pro-card-head">
                <div class="mt-pro-badges">
                  <span class="mt-pro-badge prepare">最值得处理</span>
                  <span class="mt-pro-badge">{sourceLabel(topItem.value.source)}</span>
                  {unread.value > 1 && <span class="mt-pro-badge">共 {unread.value} 条待处理</span>}
                </div>
                <span class="mt-pro-time">{formatRelTime(topItem.value.at)}</span>
              </div>
              <div class="mt-spot-task">{topItem.value.task}</div>
              {topItem.value.payload?.draft_text && (
                <pre class="mt-spot-draft">{topItem.value.payload.draft_text.slice(0, 180)}</pre>
              )}
              <div class="mt-spot-actions">
                {topItem.value.payload?.fork_session_id ? (
                  <button type="button" class="mt-btn primary" onClick={() => void runTop('apply_prepare')}>
                    <Sparkles size={13} />合入沙盒草稿
                  </button>
                ) : binding.value ? (
                  <button type="button" class="mt-btn primary" onClick={() => void runTop(binding.value!.action)}>
                    <Sparkles size={13} />{binding.value.label}
                  </button>
                ) : (
                  <button type="button" class="mt-btn primary" onClick={() => void runTop('accept')}>
                    <Check size={13} />采纳
                  </button>
                )}
                <button type="button" class="mt-btn" onClick={() => void runTop('ignore')}>
                  忽略
                </button>
                <button type="button" class="mt-link" onClick={() => void wailsCallUrgent('FocusMainWindow', 3000, 'proactive')}>
                  打开提醒页 <ArrowUpRight size={12} />
                </button>
              </div>
            </div>
          ) : (
            <div class="mt-spot-empty">
              <BellRing size={18} />
              <span>当前没有待拍板的主动建议，一切平静。</span>
            </div>
          )}
        </div>

        <footer class="mt-spot-foot">
          <button type="button" class="mt-spot-jump" onClick={() => void wailsCallUrgent('FocusMainWindow', 3000, 'proactive')}>
            <BellRing size={13} />主动提醒
          </button>
          <button type="button" class="mt-spot-jump" onClick={() => void wailsCallUrgent('FocusMainWindow', 3000, 'schedule')}>
            <Workflow size={13} />自动化
          </button>
          <button type="button" class="mt-spot-jump" onClick={() => void wailsCallUrgent('FocusMainWindow', 3000, 'apps')}>
            <LayoutGrid size={13} />微应用
          </button>
        </footer>
      </div>
    )
  },
})
