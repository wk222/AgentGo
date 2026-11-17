// What sits under an assistant's finished reply, shown while the pointer is over the message: for now, copy it.
//
// Copy puts two things on the clipboard: the formatted reply as HTML (Word, WeCom docs and mail keep the headings,
// lists and tables) and the same words as plain text (a chat box gets no asterisks, and a table pastes into Excel as
// cells). See models/copyModel.ts.
import { defineComponent, onBeforeUnmount, ref } from 'vue'
import { Check, Copy } from 'lucide-vue-next'
import { notify } from '@agentgo/shared/ui/notify'
import { plainText } from '../models/copyModel'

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
    const copied = ref(false)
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
          // Some webviews refuse the formatted flavour; the words alone are still worth having.
          await navigator.clipboard.writeText(plain)
        }
        copied.value = true
        window.clearTimeout(timer)
        timer = window.setTimeout(() => { copied.value = false }, 1600)
      } catch {
        notify.error('复制失败，请选中文字手动复制')
      }
    }
    onBeforeUnmount(() => window.clearTimeout(timer))

    return () => (
      <div class="mt-reply-actions">
        <button type="button" class={['mt-reply-btn', copied.value && 'done']} title="复制这条回复" aria-label="复制这条回复" onClick={copy}>
          {copied.value ? <Check size={14} /> : <Copy size={14} />}
          <span>{copied.value ? '已复制' : '复制'}</span>
        </button>
      </div>
    )
  },
})
