// The card a turn that went wrong leaves in the conversation (models/errorModel.ts): what happened in plain words,
// what to try first, and the engine's own message kept behind "技术详情" for whoever has to look into it.
import { computed, defineComponent, ref, type PropType } from 'vue'
import { CircleAlert, Copy, MessageSquareDashed, RotateCcw, Settings2, SquarePen } from 'lucide-vue-next'
import { useChatContext } from '@agentgo/features/chat/chatContext'
import { notify } from '@agentgo/shared/ui/notify'
import type { Message } from '@agentgo/stores/useChat'
import { DEGRADED_NOTE, failureOf, lastPrompt, movedOn } from '../models/errorModel'
import { useMate } from '../state/useMate'
import { useMateChat, useTaskActions } from '../state/mateChat'

export default defineComponent({
  name: 'MateErrorCard',
  props: {
    message: { type: Object as PropType<Message>, required: true },
    index: { type: Number, required: true },
    /** The list the transcript is showing: the question the failed turn was an answer to is in it. */
    messages: { type: Array as PropType<Message[]>, required: true },
  },
  setup(props) {
    const ctx = useChatContext()
    const mate = useMate()
    const actions = useTaskActions(useMateChat())
    const copied = ref(false)

    const failure = computed(() => failureOf(props.message))
    const prompt = computed(() => lastPrompt(props.messages, props.index))
    // Once the person has said something after it, the failure is history: its words stay, its buttons go.
    const past = computed(() => movedOn(props.messages, props.index))
    const busy = computed(() => ctx.sending || ctx.sessionLoading)

    const retry = () => {
      const p = prompt.value
      if (!p || busy.value) return
      ctx.send(p.text, p.images)
    }
    const copyDetail = async () => {
      try {
        await navigator.clipboard.writeText(failure.value?.detail ?? '')
        copied.value = true
        setTimeout(() => { copied.value = false }, 1600)
      } catch {
        notify.error('复制失败，请选中文字手动复制')
      }
    }

    return () => {
      const f = failure.value
      if (!f) return null
      const canRetry = prompt.value !== null
      // Nothing is known about why a turn has no reply, so it is told quietly, without the alarm colour.
      const silent = f.kind === 'silent'
      return (
        <div class={['mt-err', past.value && 'past', silent && 'quiet']} role="group" aria-label={silent ? '这一轮没有得到回复' : '任务出错了'}>
          <span class="mt-err-icon">
            {silent ? <MessageSquareDashed size={18} strokeWidth={1.9} /> : <CircleAlert size={18} strokeWidth={1.9} />}
          </span>
          <div class="mt-err-body">
            <p class="mt-err-title">{f.title}</p>
            <p class="mt-err-hint">{f.hint}</p>
            {f.degraded && <p class="mt-err-note">{DEGRADED_NOTE}</p>}
            {!past.value && (
              <div class="mt-err-actions">
                {f.fix === 'new' && (
                  <button type="button" class="mt-btn primary" onClick={actions.startNew}>
                    <SquarePen size={14} />新建任务
                  </button>
                )}
                {f.fix === 'settings' && (
                  <button type="button" class="mt-btn primary" onClick={() => mate.openSettings('model')}>
                    <Settings2 size={14} />检查模型设置
                  </button>
                )}
                {f.fix !== 'new' && canRetry && (
                  <button type="button" class={['mt-btn', f.fix === 'retry' && 'primary']} disabled={busy.value} onClick={retry}>
                    <RotateCcw size={14} />重试
                  </button>
                )}
                {f.fix === 'retry' && !silent && (
                  <button type="button" class="mt-btn" onClick={() => mate.openSettings('model')}>
                    <Settings2 size={14} />模型设置
                  </button>
                )}
              </div>
            )}
            {f.detail && (
              <details class="mt-err-tech">
                <summary>技术详情</summary>
                <pre class="mt-err-detail">{f.detail}</pre>
                <button type="button" class="mt-link" onClick={copyDetail}>
                  <Copy size={12} />{copied.value ? '已复制' : '复制'}
                </button>
              </details>
            )}
          </div>
        </div>
      )
    }
  },
})
