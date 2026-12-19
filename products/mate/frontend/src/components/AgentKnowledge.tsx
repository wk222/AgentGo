// One agent's knowledge base in the AGENT MATRIX panel: the reference material the project owner wrote for it
// (how to analyse, which rules to apply, what the leader asked for). The agent reads it when it works; see
// teamModel.knowledgeSection for how it reaches the agent.
import { computed, defineComponent, ref } from 'vue'
import { BookOpen, Pencil, Plus, Trash2 } from 'lucide-vue-next'
import { confirmDialog } from '@agentgo/shared/ui/notify'
import { MAX_KNOWLEDGE_BODY_RUNES, MAX_KNOWLEDGE_ITEMS, MAX_KNOWLEDGE_TITLE_RUNES } from '../models/teamModel'
import { useTeam } from '../state/useTeam'

interface Draft { id: string; title: string; body: string }

export default defineComponent({
  name: 'MateAgentKnowledge',
  props: { agentKey: { type: String, required: true } },
  setup(props) {
    const team = useTeam()
    const items = computed(() => team.state.saved.knowledge[props.agentKey] ?? [])
    const draft = ref<Draft | null>(null)
    const error = ref('')
    const saving = ref(false)
    const open = ref<string | null>(null)

    const save = async () => {
      if (!draft.value || saving.value) return
      saving.value = true
      error.value = ''
      try {
        const problem = await team.saveKnowledge(props.agentKey, draft.value)
        if (problem) error.value = problem
        else draft.value = null
      } finally {
        saving.value = false
      }
    }
    const remove = async (id: string, title: string) => {
      if (!(await confirmDialog(`删除知识「${title}」？`, { title: '删除知识', okText: '删除', danger: true }))) return
      const problem = await team.removeKnowledge(props.agentKey, id)
      if (problem) error.value = problem
    }

    return () => (
      <section class="mt-matrix-sec mt-kb">
        <h3>知识库{items.value.length > 0 ? ` · ${items.value.length}` : ''}</h3>
        <p class="mt-matrix-note">写给它的参考资料：分析口径、调度办法、领导的要求。它工作时会照着办；放不下的条目只留标题，用到时再读全文。</p>
        {items.value.length === 0 && draft.value === null && <p class="mt-matrix-empty">还没有。</p>}
        <ul class="mt-matrix-list">
          {items.value.map(it => (
            <li key={it.id} class="mt-kb-item">
              <div class="mt-kb-head">
                <button type="button" class="mt-matrix-row" title="展开或收起" aria-expanded={open.value === it.id} onClick={() => { open.value = open.value === it.id ? null : it.id }}>
                  <BookOpen size={14} />
                  <span>{it.title}</span>
                </button>
                <button type="button" class="member-tool-delete" title="编辑" aria-label={`编辑 ${it.title}`} onClick={() => { draft.value = { ...it }; error.value = '' }}><Pencil size={13} /></button>
                <button type="button" class="member-tool-delete" title="删除" aria-label={`删除 ${it.title}`} onClick={() => { void remove(it.id, it.title) }}><Trash2 size={13} /></button>
              </div>
              {open.value === it.id && <p class="mt-matrix-text mt-kb-body">{it.body}</p>}
            </li>
          ))}
        </ul>
        {draft.value === null ? (
          <button type="button" class="mt-btn" disabled={items.value.length >= MAX_KNOWLEDGE_ITEMS} onClick={() => { draft.value = { id: '', title: '', body: '' }; error.value = '' }}>
            <Plus size={14} />添加
          </button>
        ) : (
          <div class="mt-kb-form">
            <input
              class="mt-input"
              maxlength={MAX_KNOWLEDGE_TITLE_RUNES}
              placeholder="标题，例如：怎么分析进度、怎么点名"
              value={draft.value.title}
              aria-label="知识标题"
              onInput={(e: Event) => { draft.value = { ...draft.value!, title: (e.target as HTMLInputElement).value } }}
            />
            <textarea
              class="mt-matrix-edit"
              rows={8}
              maxlength={MAX_KNOWLEDGE_BODY_RUNES}
              placeholder="内容"
              value={draft.value.body}
              aria-label="知识内容"
              onInput={(e: Event) => { draft.value = { ...draft.value!, body: (e.target as HTMLTextAreaElement).value } }}
            />
            <div class="mt-matrix-actions">
              <button type="button" class="mt-btn" disabled={saving.value} onClick={() => { draft.value = null; error.value = '' }}>取消</button>
              <button type="button" class="mt-btn primary" disabled={saving.value} onClick={() => { void save() }}>保存</button>
            </div>
          </div>
        )}
        {error.value && <p class="mt-field-error" role="alert">{error.value}</p>}
      </section>
    )
  },
})
