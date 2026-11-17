// Right panel, "进度": the agent's to-do list (when it keeps one) and the steps of the current turn.
import { computed, defineComponent } from 'vue'
import { Circle, CircleAlert, CircleCheck, CircleX, ListChecks, LoaderCircle } from 'lucide-vue-next'
import { useChatContext } from '@agentgo/features/chat/chatContext'
import { extractSessionPlanTasks } from '@agentgo/features/chat/planTasks'
import { buildSteps, summarizeSteps, type Step, type StepStatus } from '../models/progressModel'

function stepIcon(status: StepStatus) {
  if (status === 'running') return <LoaderCircle class="mt-spin" size={15} />
  if (status === 'error') return <CircleX size={15} />
  if (status === 'waiting') return <CircleAlert size={15} />
  return <CircleCheck size={15} />
}

export default defineComponent({
  name: 'MateProgress',
  setup() {
    const ctx = useChatContext()
    const todos = computed(() => extractSessionPlanTasks(ctx.messages))
    const steps = computed(() => buildSteps(ctx.messages))
    const sum = computed(() => summarizeSteps(steps.value))
    const todoDone = computed(() => todos.value.filter(t => t.status === 'completed').length)

    const headline = computed(() => {
      const s = sum.value
      if (s.total === 0) return ''
      if (s.waiting > 0) return '在等你确认后继续'
      if (ctx.sending) return `进行中，已完成 ${s.done} 步`
      return s.failed > 0 ? `共 ${s.total} 步，其中 ${s.failed} 步没成功` : `共 ${s.total} 步，已全部完成`
    })

    const renderStep = (s: Step) => (
      <li key={s.key} class={['mt-step', s.status]}>
        <span class="mt-step-icon">{stepIcon(s.status)}</span>
        <div class="mt-step-main">
          <span class="mt-step-label">{s.label}</span>
          {s.detail && <span class="mt-step-detail" title={s.detail}>{s.detail}</span>}
        </div>
      </li>
    )

    return () => {
      if (todos.value.length === 0 && steps.value.length === 0) {
        return (
          <div class="mt-empty">
            <ListChecks size={28} />
            <p>开始任务后，这里会显示进度</p>
            <span>复杂任务会先拆成待办，再一项项做完；每一步做了什么也会列在这里。</span>
          </div>
        )
      }
      return (
        <div class="mt-prog-wrap">
          {todos.value.length > 0 && (
            <section>
              <h3 class="mt-sec">待办<em>{todoDone.value}/{todos.value.length}</em></h3>
              <ul class="mt-todos">
                {todos.value.map(t => (
                  <li key={t.id} class={['mt-todo', t.status]}>
                    <span class="mt-todo-icon">
                      {t.status === 'completed' ? <CircleCheck size={16} /> : t.status === 'in_progress' ? <LoaderCircle class="mt-spin" size={16} /> : <Circle size={16} />}
                    </span>
                    <span class="mt-todo-text">{t.subject}</span>
                  </li>
                ))}
              </ul>
            </section>
          )}
          {steps.value.length > 0 && (
            <section>
              <h3 class="mt-sec">这一轮的步骤<em>{steps.value.length}</em></h3>
              {headline.value && <p class="mt-prog-line">{headline.value}</p>}
              <ul class="mt-steps">{steps.value.map(renderStep)}</ul>
            </section>
          )}
        </div>
      )
    }
  },
})
