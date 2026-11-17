// "Allow full access": the second look before the agent may change files and run commands without asking each time.
// Not the shared confirm box: that one answers Enter wherever the focus is, and this choice should take a tick.
import { Teleport, defineComponent, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ShieldAlert } from 'lucide-vue-next'

export default defineComponent({
  name: 'MateRiskDialog',
  props: {
    open: { type: Boolean, default: false },
  },
  emits: ['confirm', 'cancel'],
  setup(props, { emit }) {
    const agreed = ref(false)
    const cancelButton = ref<HTMLButtonElement>()

    // Opened afresh each time: the tick is not remembered, and the focus starts on the safe button.
    watch(() => props.open, open => {
      agreed.value = false
      if (open) void nextTick(() => cancelButton.value?.focus())
    })

    const onKey = (e: KeyboardEvent) => {
      if (!props.open || e.key !== 'Escape') return
      e.preventDefault()
      e.stopPropagation()
      emit('cancel')
    }
    onMounted(() => window.addEventListener('keydown', onKey, true))
    onBeforeUnmount(() => window.removeEventListener('keydown', onKey, true))

    return () => {
      if (!props.open) return null
      return (
        <Teleport to="body">
          <div class="ui-modal-backdrop" onClick={() => emit('cancel')}>
            <div class="ui-modal mt-risk" role="alertdialog" aria-modal="true" aria-labelledby="mt-risk-title" onClick={(e: MouseEvent) => e.stopPropagation()}>
              <div class="mt-risk-title" id="mt-risk-title">
                <ShieldAlert size={18} />
                <span>确认允许完全访问？</span>
              </div>
              <div class="mt-risk-body">
                <p>开启后，修改和删除文件、执行命令这类操作不会再逐次问你，AI 会直接去做。</p>
                <p>请只在你信任当前任务、重要文件已经备份的时候使用。随时可以在输入框下方改回「有风险再问」。</p>
              </div>
              <label class="mt-risk-agree">
                <input type="checkbox" checked={agreed.value} onChange={(e: Event) => { agreed.value = (e.target as HTMLInputElement).checked }} />
                <span>我已了解风险，并愿意继续</span>
              </label>
              <div class="ui-modal-actions">
                <button ref={cancelButton} type="button" class="ui-btn" onClick={() => emit('cancel')}>取消</button>
                <button type="button" class="ui-btn ui-btn--danger" disabled={!agreed.value} onClick={() => emit('confirm')}>允许完全访问</button>
              </div>
            </div>
          </div>
        </Teleport>
      )
    }
  },
})
