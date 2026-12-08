// Bottom-right Ambient Toast (?view=toast&id=...) rendered for StageNotify proactive alerts.
// Auto-hides after 8s and pauses countdown on pointer hover.
import { computed, defineComponent, onBeforeUnmount, onMounted, ref } from 'vue'
import { ArrowUpRight, BellRing, Check, Sparkles, X } from 'lucide-vue-next'
import type { ProactiveDelivery } from '@agentgo/shared/ipc/types'
import { wailsCall, wailsCallUrgent } from '@agentgo/shared/wails'
import type { ProactiveItemAction } from '@agentgo/stores/useProactive'
import { bindingMeta, sourceLabel } from '../models/proactiveModel'

const AUTO_HIDE_MS = 8000

export default defineComponent({
  name: 'AmbientToastView',
  setup() {
    const item = ref<ProactiveDelivery | null>(null)
    let timer: ReturnType<typeof setTimeout> | undefined

    const close = () => {
      if (timer !== undefined) clearTimeout(timer)
      void wailsCallUrgent('HideAuxWindow', 2000, 'mate-toast').catch(() => {})
    }

    const armTimer = () => {
      if (timer !== undefined) clearTimeout(timer)
      timer = setTimeout(close, AUTO_HIDE_MS)
    }

    const pauseTimer = () => {
      if (timer !== undefined) {
        clearTimeout(timer)
        timer = undefined
      }
    }

    onMounted(async () => {
      armTimer()
      const params = new URLSearchParams(window.location.search)
      const targetId = params.get('id') || ''
      try {
        const res = await wailsCall('ListProactiveInbox', 20, false)
        const list = Array.isArray(res?.items) ? res.items : []
        item.value = (targetId ? list.find(it => it.id === targetId) : list[0]) || list[0] || null
      } catch {
        item.value = null
      }
    })

    onBeforeUnmount(() => {
      pauseTimer()
    })

    const binding = computed(() => (item.value ? bindingMeta(item.value) : null))

    const act = async (action: ProactiveItemAction) => {
      if (!item.value) return
      await wailsCall('ActOnProactiveItem', item.value.id, action, '')
      close()
    }

    return () => (
      <div class="mt-toast" onMouseenter={pauseTimer} onMouseleave={armTimer}>
        <div class="mt-toast-head">
          <span class="mt-toast-tag">
            <BellRing size={12} />
            {item.value ? sourceLabel(item.value.source) : '主动提醒'}
          </span>
          <button type="button" class="mt-icon-btn" title="关闭提醒" aria-label="关闭提醒" onClick={close}>
            <X size={13} />
          </button>
        </div>

        <div class="mt-toast-title">
          {item.value?.task || '搭档发现了一项值得处理的事项'}
        </div>

        <div class="mt-toast-actions">
          {item.value?.payload?.fork_session_id ? (
            <button type="button" class="mt-btn primary" onClick={() => void act('apply_prepare')}>
              <Sparkles size={12} />合入草稿
            </button>
          ) : binding.value ? (
            <button type="button" class="mt-btn primary" onClick={() => void act(binding.value!.action)}>
              <Sparkles size={12} />{binding.value.label}
            </button>
          ) : (
            <button type="button" class="mt-btn primary" onClick={() => void act('accept')}>
              <Check size={12} />采纳
            </button>
          )}
          <button type="button" class="mt-btn" onClick={() => void act('mute')}>
            静音
          </button>
          <button type="button" class="mt-link" onClick={() => void wailsCallUrgent('FocusMainWindow', 3000, 'proactive')}>
            详情 <ArrowUpRight size={11} />
          </button>
        </div>
      </div>
    )
  },
})
