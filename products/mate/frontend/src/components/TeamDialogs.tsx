// The two small forms of Work Team: add or edit a member, add or edit a management style.
import { defineComponent, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { LoaderCircle, X } from 'lucide-vue-next'
import { useTeam } from '../state/useTeam'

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
                <label class="mt-field">
                  <span>名字</span>
                  <input value={m.name} maxlength={20} placeholder="例如：文案、数据分析师" onInput={(e: Event) => { m.name = (e.target as HTMLInputElement).value }} />
                </label>
                <label class="mt-field">
                  <span>职责<em class="mt-field-sub">一句话，团队助理按它决定派谁</em></span>
                  <input value={m.role} maxlength={60} placeholder="例如：把材料写成清楚的文字" onInput={(e: Event) => { m.role = (e.target as HTMLInputElement).value }} />
                </label>
                <label class="mt-field">
                  <span>怎么工作<em class="mt-field-sub">这位成员的系统提示</em></span>
                  <textarea rows={7} value={m.prompt} placeholder="你是团队里的……先做什么，交付什么，哪些事不做。" onInput={(e: Event) => { m.prompt = (e.target as HTMLTextAreaElement).value }} />
                </label>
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
