// The two small forms of Work Team: add or edit a member, add or edit a management style.
import { defineComponent, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { LoaderCircle, X } from 'lucide-vue-next'
import type { MemberDraft } from '../models/teamModel'
import { useTeam, type AppChoice } from '../state/useTeam'

export default defineComponent({
  name: 'MateTeamDialogs',
  setup() {
    const team = useTeam()
    const { dialogs } = team
    const error = ref('')
    const busy = ref(false)

    // A form opened again starts without the last one's complaint.
    watch(() => [dialogs.member === null, dialogs.style === null], () => { error.value = '' })

    const closeMember = () => { if (!busy.value) dialogs.member = null }
    const closeStyle = () => { if (!busy.value) dialogs.style = null }

    const submit = async (run: () => Promise<string>, done: () => void) => {
      if (busy.value) return
      busy.value = true
      error.value = ''
      try {
        const problem = await run()
        if (problem) error.value = problem
        else done()
      } catch (e) {
        error.value = (e as Error)?.message || '没能保存'
      } finally {
        busy.value = false
      }
    }

    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      if (dialogs.style) closeStyle()
      else if (dialogs.member) closeMember()
    }
    onMounted(() => document.addEventListener('keydown', onKey))
    onBeforeUnmount(() => document.removeEventListener('keydown', onKey))

    // The apps an app member can call: read once, the first time the form is switched to "应用".
    const choices = ref<AppChoice[]>([])
    const choicesState = ref<'idle' | 'loading' | 'ready'>('idle')
    const choicesProblem = ref('')
    const pickApp = (m: MemberDraft) => {
      m.kind = 'app'
      if (choicesState.value !== 'idle') return
      choicesState.value = 'loading'
      void team.loadAppChoices().then(r => {
        choices.value = r.apps
        choicesProblem.value = r.problem
        choicesState.value = 'ready'
      })
    }
    // The tools a tool member can call: read once, the first time the form is switched to "工具".
    const toolNames = ref<string[]>([])
    const toolsState = ref<'idle' | 'loading' | 'ready'>('idle')
    const toolsProblem = ref('')
    const pickTool = (m: MemberDraft) => {
      m.kind = 'tool'
      if (toolsState.value !== 'idle') return
      toolsState.value = 'loading'
      void team.loadToolNames().then(r => {
        toolNames.value = r.names
        toolsProblem.value = r.problem
        toolsState.value = 'ready'
      })
    }
    const argsField = (m: MemberDraft) => (
      <label class="mt-field">
        <span>默认参数<em class="mt-field-sub">可不写；JSON 对象，派活时 task 里的同名字段优先</em></span>
        <textarea rows={3} value={m.args ?? ''} placeholder={'{"unit":"all"}'} onInput={(e: Event) => { m.args = (e.target as HTMLTextAreaElement).value }} />
      </label>
    )
    const toolFields = (m: MemberDraft) => {
      if (toolsState.value !== 'ready') return <p class="mt-field-sub">正在读取工具…</p>
      if (toolNames.value.length === 0) return <p class="mt-field-sub">{toolsProblem.value}</p>
      return (
        <>
          <label class="mt-field">
            <span>工具<em class="mt-field-sub">这位成员每次被派活，就调用它（会改东西的工具，调用时要你批准）</em></span>
            <input list="mt-tool-names" value={m.tool ?? ''} placeholder="例如：data_fetch" onInput={(e: Event) => { m.tool = (e.target as HTMLInputElement).value }} />
            <datalist id="mt-tool-names">
              {toolNames.value.map(n => <option key={n} value={n} />)}
            </datalist>
          </label>
          {argsField(m)}
        </>
      )
    }
    const actionsOf = (app: string) => choices.value.find(a => a.name === app)?.actions ?? []

    const appFields = (m: MemberDraft) => {
      if (choicesState.value !== 'ready') return <p class="mt-field-sub">正在读取应用…</p>
      if (choices.value.length === 0) {
        return <p class="mt-field-sub">{choicesProblem.value || '还没有可用的应用：让团队助理用「建应用」做一个，或在应用页注册后再来。'}</p>
      }
      const chosen = actionsOf(m.app ?? '').find(a => a.name === m.action)
      return (
        <>
          <label class="mt-field">
            <span>应用</span>
            <select value={m.app ?? ''} onChange={(e: Event) => { m.app = (e.target as HTMLSelectElement).value; m.action = '' }}>
              <option value="">选一个应用</option>
              {choices.value.map(a => <option key={a.name} value={a.name}>{a.name}</option>)}
            </select>
          </label>
          <label class="mt-field">
            <span>动作<em class="mt-field-sub">这位成员每次被派活，就调用它</em></span>
            <select value={m.action ?? ''} disabled={!m.app} onChange={(e: Event) => { m.action = (e.target as HTMLSelectElement).value }}>
              <option value="">选一个动作</option>
              {actionsOf(m.app ?? '').map(a => <option key={a.name} value={a.name}>{a.mutating ? `${a.name}（会改东西，调用时要你批准）` : a.name}</option>)}
            </select>
            {chosen?.description && <em class="mt-field-sub">{chosen.description}</em>}
          </label>
          {argsField(m)}
        </>
      )
    }

    const shell = (title: string, close: () => void, body: () => any, save: () => void, saveText: string) => (
      <div class="mt-modal-backdrop" onMousedown={(e: MouseEvent) => { if (e.target === e.currentTarget) close() }}>
        <div class="mt-modal sm" role="dialog" aria-modal="true" aria-label={title}>
          <header class="mt-dlg-head">
            <h2>{title}</h2>
            <button type="button" class="mt-icon-btn" title="关闭 (Esc)" aria-label="关闭" onClick={close}><X size={17} /></button>
          </header>
          <div class="mt-dlg-body">
            {body()}
            {error.value && <p class="mt-field-error" role="alert">{error.value}</p>}
          </div>
          <footer class="mt-dlg-foot">
            <button type="button" class="mt-btn lg" disabled={busy.value} onClick={close}>取消</button>
            <button type="button" class="mt-btn primary lg" disabled={busy.value} onClick={save}>
              {busy.value && <LoaderCircle size={14} class="mt-spin" />}{saveText}
            </button>
          </footer>
        </div>
      </div>
    )

    return () => {
      const m = dialogs.member
      const s = dialogs.style
      return (
        <>
          {m && shell(
            m.id ? `编辑成员「${m.name || ''}」` : '添加成员',
            closeMember,
            () => (
              <>
                {!m.id && (
                  <div class="mt-seg" role="group" aria-label="成员类型">
                    <button type="button" class={m.kind !== 'app' && 'on'} aria-pressed={m.kind !== 'app'} onClick={() => { m.kind = undefined }}>智能体</button>
                    <button type="button" class={m.kind === 'app' && 'on'} aria-pressed={m.kind === 'app'} onClick={() => pickApp(m)}>应用</button>
                    <button type="button" class={m.kind === 'tool' && 'on'} aria-pressed={m.kind === 'tool'} onClick={() => pickTool(m)}>工具</button>
                  </div>
                )}
                <label class="mt-field">
                  <span>名字</span>
                  <input value={m.name} maxlength={20} placeholder={m.kind ? '例如：取数员' : '例如：文案、数据分析师'} onInput={(e: Event) => { m.name = (e.target as HTMLInputElement).value }} />
                </label>
                <label class="mt-field">
                  <span>职责<em class="mt-field-sub">一句话，团队助理按它决定派谁</em></span>
                  <input value={m.role} maxlength={60} placeholder={m.kind ? '例如：按日期取当天数据' : '例如：把材料写成清楚的文字'} onInput={(e: Event) => { m.role = (e.target as HTMLInputElement).value }} />
                </label>
                {m.kind === 'app' ? appFields(m) : m.kind === 'tool' ? toolFields(m) : (
                  <label class="mt-field">
                    <span>怎么工作<em class="mt-field-sub">这位成员的系统提示</em></span>
                    <textarea rows={7} value={m.prompt} placeholder="你是团队里的……先做什么，交付什么，哪些事不做。" onInput={(e: Event) => { m.prompt = (e.target as HTMLTextAreaElement).value }} />
                  </label>
                )}
              </>
            ),
            () => { void submit(() => team.saveMember(m), () => { dialogs.member = null }) },
            m.id ? '保存' : '添加',
          )}
          {s && shell(
            s.id ? `编辑风格「${s.name || ''}」` : '新建风格',
            closeStyle,
            () => (
              <>
                <label class="mt-field">
                  <span>名字</span>
                  <input value={s.name} maxlength={20} placeholder="例如：快速迭代" onInput={(e: Event) => { s.name = (e.target as HTMLInputElement).value }} />
                </label>
                <label class="mt-field">
                  <span>一句话说明<em class="mt-field-sub">可不写</em></span>
                  <input value={s.tagline} maxlength={40} placeholder="例如：先出粗稿，再逐轮打磨" onInput={(e: Event) => { s.tagline = (e.target as HTMLInputElement).value }} />
                </label>
                <label class="mt-field">
                  <span>怎么管理团队<em class="mt-field-sub">原样告诉团队助理，一行一条</em></span>
                  <textarea
                    rows={8}
                    value={s.rules}
                    placeholder={'- 开工前先……\n- 同时派出的成员不超过……\n- 交付前必须……'}
                    onInput={(e: Event) => { s.rules = (e.target as HTMLTextAreaElement).value }}
                  />
                </label>
              </>
            ),
            () => { void submit(() => team.saveStyle(s), () => { dialogs.style = null }) },
            s.id ? '保存' : '创建并使用',
          )}
        </>
      )
    }
  },
})
