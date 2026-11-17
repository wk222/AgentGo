// What the person can do with a plan: let the work start, say what to change, or leave plan mode without one.
import { reactive, ref } from 'vue'
import { useChatContext } from '@agentgo/features/chat/chatContext'
import type { Message } from '@agentgo/stores/useChat'
import { useSessionMode } from '@agentgo/stores/useSessionMode'
import { product } from '../product'
import { APPROVE_ANSWER, executeMessage, planOf } from '../models/planModel'
import { useMateChat } from './mateChat'
import { useComposer } from './useComposer'

// What the person wrote to ask for changes, by plan, so the plan card can show it once the plan has been answered. It
// lasts as long as the page: the agent has the words in its own history, the transcript has no row for them.
const said = reactive<Record<string, string>>({})
const planKey = (m: Message) => String(m.interactId || m.approval_id || '')

/** What the person asked to change in this plan, or ''. */
export function feedbackOn(m: Message): string {
  return said[planKey(m)] || ''
}

export function usePlanActions() {
  const ctx = useChatContext()
  const chat = useMateChat()
  const sessionMode = useSessionMode()
  const composer = useComposer()
  const busy = ref(false)
  // Between the click on "批准" and the work starting, the card already counts as approved.
  const approving = ref(false)

  // Leave the read-only mode for the product's default one. The run that follows has to start in the doing mode, so
  // wait until the switch is saved and read it back from the engine. If it did not take (the failed save already said
  // why), nothing else happens.
  const toDefaultMode = async (): Promise<boolean> => {
    const target = product.modes.find(m => m.id === product.defaults.mode)
    const sid = ctx.sessionId
    if (!target || !sid) return false
    await sessionMode.change(sid, target.profile, target.canvas)
    await sessionMode.load(sid)
    return sessionMode.canvas.value === target.canvas
  }

  const guarded = async (work: () => Promise<void>) => {
    if (busy.value || ctx.sending) return
    busy.value = true
    try {
      await work()
    } finally {
      busy.value = false
    }
  }

  /**
   * Approve the plan: answer the paused run (it reads the approval and ends with a short line), then switch to the
   * default mode and start the work as a new turn that carries the plan. If the pause is gone (an old task, an expired
   * checkpoint) the answer finds nobody, and nothing is lost: the message that starts the work has the plan in it.
   */
  const approve = (message: Message, index: number) => guarded(async () => {
    const plan = planOf(message)
    if (!plan) return
    approving.value = true
    try {
      await chat.submitQuestion(message, APPROVE_ANSWER, index, { sendOnFail: false })
      if (await toDefaultMode()) ctx.send(executeMessage(plan))
    } finally {
      approving.value = false
    }
  })

  /** Leave plan mode without starting anything: the person goes on in the default mode, the plan stays open. */
  const leave = () => guarded(async () => {
    await toDefaultMode()
  })

  /** What to change is typed in the box under the conversation. */
  const revise = () => composer.focus()

  /** The person's words about a plan, sent as the answer to it: the agent revises and hands over a new one. */
  const feedback = (message: Message, index: number, text: string) => {
    said[planKey(message)] = text.trim()
    return chat.submitQuestion(message, text, index)
  }

  return { busy, approving, approve, leave, revise, feedback }
}
