import { computed, defineComponent, onMounted, ref } from 'vue'
import { wailsCall } from '../../shared/wails'
import { confirmDialog, notify } from '../../shared/ui/notify'
import {
  draftFrom, emptyDraft, isBuiltin, missingBuiltins, sortSubagents, subagentsHeadline, toPayload, validateDraft,
  type SubagentDef, type SubagentDraft,
} from './subagentsModel'
import './subagents.css'

// 扩展 / 子智能体：增删改、启停、补齐内置。
//
// 以前只能改数据库。这里每一步都走后端的校验：名字和系统提示必填；
// 同名在界面拦住，因为删除是按名字匹配的，同名的会一起消失。
export default defineComponent({
  name: 'SubagentsPanel',
  setup() {
    const list = ref<SubagentDef[]>([])
    const loading = ref(false)
    const error = ref('')
    const busy = ref('')
    const draft = ref<SubagentDraft | null>(null)
    const draftError = ref('')

    const load = async () => {
      loading.value = true
      error.value = ''
      try {
        list.value = sortSubagents(await wailsCall('ListSubagents', 200))
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
      } finally {
        loading.value = false
      }
    }
    onMounted(() => { void load() })

    const headline = computed(() => subagentsHeadline(list.value))
    const missing = computed(() => missingBuiltins(list.value))

    const upsert = async (d: SubagentDraft, original?: SubagentDef): Promise<boolean> => {
      const r = await wailsCall('UpsertSubagent', toPayload(d, original))
      if (r?.success === false) throw new Error(String(r.error || '保存失败'))
      return true
    }

    const save = async () => {
      const d = draft.value
      if (!d || busy.value) return
      const err = validateDraft(d, list.value)
      if (err) { draftError.value = err; return }
      busy.value = 'save'
      try {
        await upsert(d, list.value.find(x => x.id === d.id))
        draft.value = null
        draftError.value = ''
        await load()
      } catch (e) {
        draftError.value = e instanceof Error ? e.message : String(e)
      } finally {
        busy.value = ''
      }
    }

    const toggle = async (d: SubagentDef) => {
      if (busy.value) return
      busy.value = d.id
      try {
        await upsert({ ...draftFrom(d), enabled: !d.enabled }, d)
        await load()
      } catch (e) {
        notify.error('切换失败：' + (e instanceof Error ? e.message : String(e)))
      } finally {
        busy.value = ''
      }
    }

    const remove = async (d: SubagentDef) => {
      if (busy.value) return
      const tip = isBuiltin(d.name) ? '这是内置的子智能体，之后可以用“补齐内置”再加回来（内容会恢复成默认）。' : '删除后无法恢复。'
      const ok = await confirmDialog(tip, { title: `删除子智能体「${d.name}」`, okText: '删除', danger: true })
      if (!ok) return
      busy.value = d.id
      try {
        // 按 id 删：名字可能和别的重名（旧数据），id 一定唯一。
        const r = await wailsCall('DeleteSubagent', d.id)
        if (r?.success === false) throw new Error(String(r.error || '删除失败'))
        await load()
      } catch (e) {
        notify.error('删除失败：' + (e instanceof Error ? e.message : String(e)))
      } finally {
        busy.value = ''
      }
    }

    const seed = async () => {
      if (busy.value) return
      busy.value = 'seed'
      try {
        const r = await wailsCall('SeedSubagents')
        if (r?.success === false) throw new Error(String(r.error || '补齐失败'))
        notify.success(`补回了 ${Number(r?.seeded ?? 0)} 个内置子智能体`)
        await load()
      } catch (e) {
        notify.error('补齐失败：' + (e instanceof Error ? e.message : String(e)))
      } finally {
        busy.value = ''
      }
    }

    const field = (key: 'name' | 'role' | 'model_hint', label: string, placeholder = '') => (
      <label class="sub-field">
        <span>{label}</span>
        <input
          class="sub-input"
          value={draft.value![key]}
          placeholder={placeholder}
          onInput={(e: Event) => { draft.value![key] = (e.target as HTMLInputElement).value }}
        />
      </label>
    )

    return () => (
      <div class="sub-panel">
        <div class="sub-head">
          <div class="sub-head-text">
            <h3>子智能体</h3>
            <p>{headline.value}</p>
          </div>
          <div class="sub-head-actions">
            {missing.value.length > 0 && (
              <button class="sub-btn" disabled={!!busy.value} onClick={() => void seed()}
                title={'缺：' + missing.value.join('、')}>补齐内置（缺 {missing.value.length}）</button>
            )}
            <button class="sub-btn" disabled={loading.value} onClick={() => void load()}>刷新</button>
            <button class="sub-btn primary" disabled={!!draft.value} onClick={() => { draft.value = emptyDraft(); draftError.value = '' }}>新建</button>
          </div>
        </div>
        {error.value && <div class="sub-error">读取失败：{error.value}</div>}

        {draft.value && (
          <div class="sub-form">
            <div class="sub-form-title">{draft.value.id ? '编辑子智能体' : '新建子智能体'}</div>
            <div class="sub-form-row">
              {field('name', '名字', '例如 reviewer')}
              {field('role', '角色（可选）', '例如 代码评审')}
              {field('model_hint', '模型提示（可选）', '留空 = 用当前模型')}
            </div>
            <label class="sub-field">
              <span>系统提示</span>
              <textarea
                class="sub-input sub-textarea"
                rows={5}
                value={draft.value.system_prompt}
                placeholder="告诉它扮演什么角色、怎么做事、不要做什么。"
                onInput={(e: Event) => { draft.value!.system_prompt = (e.target as HTMLTextAreaElement).value }}
              />
            </label>
            <label class="sub-check">
              <input type="checkbox" checked={draft.value.enabled}
                onChange={(e: Event) => { draft.value!.enabled = (e.target as HTMLInputElement).checked }} />
              启用
            </label>
            {draftError.value && <div class="sub-error">{draftError.value}</div>}
            <div class="sub-form-actions">
              <button class="sub-btn" onClick={() => { draft.value = null; draftError.value = '' }}>取消</button>
              <button class="sub-btn primary" disabled={busy.value === 'save'} onClick={() => void save()}>保存</button>
            </div>
          </div>
        )}

        {list.value.map(d => (
          <div key={d.id} class={['sub-row', d.enabled ? '' : 'off']}>
            <div class="sub-row-main">
              <div class="sub-row-title">
                <strong>{d.name}</strong>
                {d.role && <span class="sub-role">{d.role}</span>}
                {isBuiltin(d.name) && <span class="sub-tag">内置</span>}
                {d.model_hint && <span class="sub-tag" title="模型提示">{d.model_hint}</span>}
              </div>
              <div class="sub-prompt" title={d.system_prompt}>{d.system_prompt}</div>
            </div>
            <div class="sub-row-actions">
              <label class="sub-check" title={d.enabled ? '点一下停用' : '点一下启用'}>
                <input type="checkbox" checked={d.enabled} disabled={!!busy.value} onChange={() => void toggle(d)} />
                启用
              </label>
              <button class="sub-btn" disabled={!!busy.value} onClick={() => { draft.value = draftFrom(d); draftError.value = '' }}>编辑</button>
              <button class="sub-btn danger" disabled={!!busy.value} onClick={() => void remove(d)}>删除</button>
            </div>
          </div>
        ))}
      </div>
    )
  },
})
