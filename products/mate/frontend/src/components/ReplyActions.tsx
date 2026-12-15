// What sits under an assistant's finished reply: copy (plain + rich HTML) and fork-branch exploration.
import { defineComponent, onBeforeUnmount, ref } from 'vue'
import { Check, Copy, GitBranch } from 'lucide-vue-next'
import { notify } from '@agentgo/shared/ui/notify'
import { wailsCall } from '@agentgo/shared/wails'
import { plainText } from '../models/copyModel'
import { useMateChat, useTaskActions } from '../state/mateChat'

/** The reply as the person sees it, from the row the button sits in, without the buttons the page adds to it. */
function shownHtml(button: Element | null): string {
  const shown = button?.closest('.msg-row')?.querySelector('.evidence-answer > div')
  if (!shown) return ''
  const copy = shown.cloneNode(true) as HTMLElement
  copy.querySelectorAll('button').forEach(el => el.remove())
  return copy.innerHTML.trim()
}

export default defineComponent({
  name: 'MateReplyActions',
  props: {
    /** The reply's own words as written (markdown), without the model's reasoning. */
    text: { type: String, required: true },
  },
  setup(props) {
    const chat = useMateChat()
    const actions = useTaskActions(chat)
    const copied = ref(false)
    const forking = ref(false)
    let timer = 0

    const copy = async (event: MouseEvent) => {
      const plain = plainText(props.text)
      const html = shownHtml(event.currentTarget as Element)
      try {
        try {
          if (!html || typeof ClipboardItem === 'undefined' || !navigator.clipboard.write) throw new Error('plain only')
          await navigator.clipboard.write([new ClipboardItem({
            'text/plain': new Blob([plain], { type: 'text/plain' }),
            'text/html': new Blob([html], { type: 'text/html' }),
          })])
        } catch {
          await navigator.clipboard.writeText(plain)
        }
        copied.value = true
        window.clearTimeout(timer)
        timer = window.setTimeout(() => { copied.value = false }, 1600)
      } catch {
        notify.error('复制失败，请选中文字手动复制')
      }
    }

    const fork = async () => {
      const sid = chat.sessionId.value
      if (!sid || chat.sending.value || forking.value) return
      forking.value = true
      try {
        const res = await wailsCall('ForkSession', sid, '')
        if (res?.busy) {
          notify.warning('当前任务正在运行或等待审批，完成后再分叉')
          return
        }
        const nextId = String(res?.id || res?.session?.id || '')
        if (!res?.success || !nextId) {
          notify.error(String(res?.error || '分叉任务失败'))
          return
        }
        await chat.loadSessions()
        await actions.open(nextId)
        notify.success('已分叉为新任务，可从这里尝试另一条思路')
      } catch (e: any) {
        notify.error(`分叉失败：${e?.message || e}`)
      } finally {
        forking.value = false
      }
    }

    onBeforeUnmount(() => window.clearTimeout(timer))

    return () => (
      <div class="mt-reply-actions">
        <button type="button" class={['mt-reply-btn', copied.value && 'done']} title="复制这条回复" aria-label="复制这条回复" onClick={copy}>
          {copied.value ? <Check size={14} /> : <Copy size={14} />}
          <span>{copied.value ? '已复制' : '复制'}</span>
        </button>
        {Boolean(chat.sessionId.value) && !chat.sending.value && (
          <button type="button" class="mt-reply-btn" title="从当前对话分叉出一条新分支尝试不同做法" aria-label="分叉探索" disabled={forking.value} onClick={() => void fork()}>
            <GitBranch size={14} />
            <span>{forking.value ? '分叉中…' : '分叉探索'}</span>
          </button>
        )}
      </div>
    )
  },
})
