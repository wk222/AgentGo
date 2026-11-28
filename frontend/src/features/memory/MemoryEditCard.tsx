import { defineComponent, ref, type PropType } from 'vue'
import { wailsCall } from '../../shared/wails'
import {
  MODALITIES, RELATION_SUGGESTIONS, buildPatch, draftFromRecord, linkCandidates, validateEdit, validateLink,
  type MemoryEditDraft, type MemoryLike,
} from './memoryEditModel'
import './memory-edit.css'

// 记忆 / 编辑一条或把它关联到另一条。
//
// 只发改过的字段：后端只覆盖非零字段，整条重发既没必要，也可能把别处刚更新的值写回去。
// 关联的目标只能从列表里选：后端不检查 id 是否存在，手填一个错的 id 会留下一条指向空气的边。
export default defineComponent({
  name: 'MemoryEditCard',
  props: {
    mode: { type: String as PropType<'edit' | 'link'>, required: true },
    record: { type: Object as PropType<MemoryLike>, required: true },
    /** 能被选作关联目标的记忆（来自当前列表）。 */
    all: { type: Array as PropType<MemoryLike[]>, default: () => [] },
  },
  emits: ['close', 'saved'],
  setup(props, { emit }) {
    const draft = ref<MemoryEditDraft>(draftFromRecord(props.record))
    const target = ref('')
    const relation = ref('related')
    const error = ref('')
    const busy = ref(false)

    const candidates = () => linkCandidates(props.all, props.record.id)
    const clip = (s: string, n = 48) => (s.length > n ? s.slice(0, n) + '…' : s)

    const saveEdit = async () => {
      const err = validateEdit(draft.value)
      if (err) { error.value = err; return }
      const patch = buildPatch(props.record, draft.value)
      if (!patch) { error.value = '没有改动'; return }
      busy.value = true
      try {
        const r = await wailsCall('UpdateMemory', patch.json)
        if (r?.success === false) throw new Error(String(r.error || '保存失败'))
        emit('saved', `已更新${patch.changed.join('、')}`)
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
      } finally {
        busy.value = false
      }
    }

    const saveLink = async () => {
      const ids = candidates().map(c => c.id)
      const err = validateLink(props.record.id, target.value, relation.value, ids)
      if (err) { error.value = err; return }
      busy.value = true
      try {
        const r = await wailsCall('LinkMemories', props.record.id, target.value, relation.value.trim())
        if (r?.success === false) throw new Error(String(r.error || '关联失败'))
        emit('saved', '已建立关联')
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
      } finally {
        busy.value = false
      }
    }

    return () => (
      <div class="memedit">
        <div class="memedit-title">
          {props.mode === 'edit' ? '编辑记忆' : '关联到另一条记忆'}
          <code class="memedit-id">{props.record.id}</code>
        </div>

        {props.mode === 'edit' ? (
          <>
            <label class="memedit-field">
              <span>内容</span>
              <textarea
                class="memedit-input memedit-textarea"
                rows={4}
                value={draft.value.content}
                onInput={(e: Event) => { draft.value.content = (e.target as HTMLTextAreaElement).value }}
              />
            </label>
            <div class="memedit-row">
              <label class="memedit-field">
                <span>类型</span>
                <select
                  class="memedit-input"
                  value={draft.value.modality}
                  onChange={(e: Event) => { draft.value.modality = (e.target as HTMLSelectElement).value }}
                >
                  {[...new Set([draft.value.modality, ...MODALITIES])].map(x => <option key={x} value={x}>{x}</option>)}
                </select>
              </label>
              <label class="memedit-field">
                <span>重要度（0–1）</span>
                <input
                  class="memedit-input"
                  type="number" min="0.01" max="1" step="0.05"
                  value={draft.value.importance}
                  onInput={(e: Event) => { draft.value.importance = (e.target as HTMLInputElement).value }}
                />
              </label>
            </div>
          </>
        ) : (
          <>
            <label class="memedit-field">
              <span>关联到</span>
              <select
                class="memedit-input"
                value={target.value}
                onChange={(e: Event) => { target.value = (e.target as HTMLSelectElement).value }}
              >
                <option value="">请选择…</option>
                {candidates().map(c => <option key={c.id} value={c.id}>{clip(c.content || c.id)}</option>)}
              </select>
            </label>
            <label class="memedit-field">
              <span>关联类型</span>
              <input
                class="memedit-input"
                list="memedit-relations"
                value={relation.value}
                onInput={(e: Event) => { relation.value = (e.target as HTMLInputElement).value }}
              />
              <datalist id="memedit-relations">
                {RELATION_SUGGESTIONS.map(r => <option key={r} value={r} />)}
              </datalist>
            </label>
            <p class="memedit-note">同一对记忆重复关联不会新增，只会加权并换成新的类型。</p>
          </>
        )}

        {error.value && <div class="memedit-error">{error.value}</div>}
        <div class="memedit-actions">
          <button class="memedit-btn" onClick={() => emit('close')}>取消</button>
          <button class="memedit-btn primary" disabled={busy.value} onClick={() => void (props.mode === 'edit' ? saveEdit() : saveLink())}>
            {busy.value ? '保存中…' : '保存'}
          </button>
        </div>
      </div>
    )
  },
})
