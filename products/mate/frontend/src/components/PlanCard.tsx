// The plan the agent hands over in plan mode, as a card in the conversation: read it, then let the work start, ask for
// changes, or leave plan mode. A plan that has been dealt with (approved, answered, replaced) folds up to its title.
import { computed, defineComponent, ref, type PropType } from 'vue'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import { Check, ChevronDown, ClipboardList, FileText, Pencil } from 'lucide-vue-next'
import type { Message } from '@agentgo/stores/useChat'
import { useChatContext } from '@agentgo/features/chat/chatContext'
import { planOf, planStatus, type PlanStatus } from '../models/planModel'
import { modeForPreset } from '../product'
import { feedbackOn, usePlanActions } from '../state/planActions'

const STATE_TEXT: Record<PlanStatus, string> = {
  pending: '等你确认',
  approved: '已批准',
  revised: '已回复，未批准',
  superseded: '已被新版本取代',
}

const toHtml = (markdown: string) => DOMPurify.sanitize(marked(markdown) as string, { USE_PROFILES: { html: true } })

export default defineComponent({
  name: 'MatePlanCard',
  props: {
    message: { type: Object as PropType<Message>, required: true },
    index: { type: Number, required: true },
    // The list the transcript shows, so "what came after this plan" is read from the same place the cards are.
    messages: { type: Array as PropType<Message[]>, required: true },
  },
  setup(props) {
    const ctx = useChatContext()
    const actions = usePlanActions()

    const plan = computed(() => planOf(props.message))
    const status = computed<PlanStatus>(() => (actions.approving.value ? 'approved' : planStatus(props.messages, props.index)))
    const inPlanMode = computed(() => modeForPreset(ctx.modeProfile, ctx.modeCanvas)?.readOnly === true)
    const body = computed(() => (plan.value ? toHtml(plan.value.body) : ''))

    // A plan still waiting is shown open; one that has been dealt with folds up. Opening or closing it is the reader's call.
    const folded = ref<boolean | null>(null)
    const open = computed(() => (folded.value === null ? status.value === 'pending' : !folded.value))

    return () => {
      const p = plan.value
      if (!p) return null
      const st = status.value
      // The buttons are live once the agent has finished speaking: a click while it is still writing would race it.
      const canAct = st === 'pending' && !ctx.sending && !ctx.sessionLoading && !actions.busy.value
      const said = st === 'pending' ? '' : feedbackOn(props.message)
      return (
        <div class={['mt-plan', st]}>
          <button type="button" class="mt-plan-head" aria-expanded={open.value} onClick={() => { folded.value = open.value }}>
            <ClipboardList size={16} />
            <span class="mt-plan-title" title={p.title}>{p.title}</span>
            <span class={['mt-plan-state', st]}>{STATE_TEXT[st]}</span>
            <ChevronDown class="mt-plan-chev" size={15} />
          </button>
          {said && <div class="mt-plan-said" title={said}><Pencil size={12} />你的意见：{said}</div>}
          {open.value && (
            <>
              <div class="mt-plan-body" innerHTML={body.value} />
              {p.files.length > 0 && (
                <div class="mt-plan-files">
                  <span>涉及的文件</span>
                  {p.files.map(f => (
                    <span key={f} class="mt-plan-file" title={f}><FileText size={12} />{f}</span>
                  ))}
                </div>
              )}
            </>
          )}
          {st === 'pending' && (
            <div class="mt-plan-actions">
              <button type="button" class="primary" disabled={!canAct} onClick={() => { void actions.approve(props.message, props.index) }}>
                <Check size={14} />批准并开始执行
              </button>
              <button type="button" disabled={!canAct} onClick={actions.revise}>
                <Pencil size={14} />我想改改
              </button>
              {inPlanMode.value && (
                <button type="button" class="quiet" disabled={!canAct} title="回到标准模式，不执行这份计划" onClick={() => { void actions.leave() }}>
                  退出计划模式
                </button>
              )}
            </div>
          )}
        </div>
      )
    }
  },
})
