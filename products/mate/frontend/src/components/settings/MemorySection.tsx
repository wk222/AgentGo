// 设置 → 记忆: what the assistant has kept, so a person can read it, correct a fact, or have it forgotten.
// The rules (what is listed, what can be edited, what "forget" means) are in models/memoryModel.ts.
import { computed, defineComponent, nextTick, onMounted, reactive, ref } from 'vue'
import { LoaderCircle, Pencil, RefreshCw, Search, Trash2 } from 'lucide-vue-next'
import { wailsCall } from '@agentgo/shared/wails'
import { confirmDialog, notify } from '@agentgo/shared/ui/notify'
import {
  canEdit, contentPatch, filterRows, FORGET_CONFIRM, headline, isLong, KIND_FILTERS, kindCounts, kindOf, LIST_LIMIT,
  metaLine, modalityLabel, normalizeRows, previewText, readableText, type KindFilter, type MemoryRow,
} from '../../models/memoryModel'
import '../../theme/memory.css'
import { SetCard, SetNote } from './atoms'

export default defineComponent({
  name: 'MateSettingsMemory',
  setup() {
    const rows = ref<MemoryRow[]>([])
    const loaded = ref(false)
    const loading = ref(false)
    const error = ref('')
    const kind = ref<KindFilter>('all')
    const query = ref('')
    const open = reactive<Record<string, boolean>>({}) // which long memories are shown in full
    const editing = ref('')
    const draft = ref('')
    const editError = ref('')
    const busy = ref('') // the id being saved or forgotten
    let latest = 0 // a slower, older answer must not overwrite the newer one

    const load = async () => {
      const mine = ++latest
      loading.value = true
      try {
        const res = await wailsCall('ListMemories', LIST_LIMIT)
        if (mine !== latest) return
        rows.value = normalizeRows(res as unknown)
        error.value = ''
      } catch (e) {
        if (mine !== latest) return
        error.value = `读取失败：${e instanceof Error ? e.message : String(e)}`
      } finally {
        if (mine === latest) { loading.value = false; loaded.value = true }
      }
    }
    onMounted(load)

    const counts = computed(() => kindCounts(rows.value))
    const shown = computed(() => filterRows(rows.value, kind.value, query.value))

    const forget = async (row: MemoryRow) => {
      if (busy.value) return
      const ok = await confirmDialog(FORGET_CONFIRM.message, { title: FORGET_CONFIRM.title, okText: FORGET_CONFIRM.okText, danger: true })
      if (!ok) return
      busy.value = row.id
      try {
        const res = await wailsCall('MemoryFeedback', row.id, 'disproved')
        if (res?.success === false) throw new Error(String(res.error || '没能忘掉'))
        rows.value = rows.value.filter(r => r.id !== row.id)
        if (editing.value === row.id) editing.value = ''
        notify.success('助理已忘掉这条')
      } catch (e) {
        notify.error(`没能忘掉：${e instanceof Error ? e.message : String(e)}`)
      } finally {
        busy.value = ''
      }
    }

    const startEdit = (row: MemoryRow) => {
      editing.value = row.id
      draft.value = row.content.trim()
      editError.value = ''
      void nextTick(() => document.querySelector<HTMLTextAreaElement>('.mt-mem-edit textarea')?.focus())
    }
    const cancelEdit = () => { editing.value = ''; editError.value = '' }

    const save = async (row: MemoryRow) => {
      if (busy.value) return
      const patch = contentPatch(row, draft.value)
      if ('error' in patch) { editError.value = patch.error; return }
      busy.value = row.id
      editError.value = ''
      try {
        const res = await wailsCall('UpdateMemory', patch.json)
        if (res?.success === false) throw new Error(String(res.error || '保存失败'))
        editing.value = ''
        notify.success('已更新这条记忆')
        await load()
      } catch (e) {
        editError.value = e instanceof Error ? e.message : String(e)
      } finally {
        busy.value = ''
      }
    }

    const onEditKey = (e: KeyboardEvent, row: MemoryRow) => {
      if (e.key === 'Escape') { e.preventDefault(); cancelEdit() } // so the settings dialog does not close with it
      else if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); void save(row) }
    }

    const renderRow = (row: MemoryRow) => {
      const k = kindOf(row.modality)
      const isOpen = !!open[row.id]
      const long = isLong(row.content)
      const isEditing = editing.value === row.id
      const working = busy.value === row.id
      return (
        <li key={row.id} class={['mt-mem-item', working && 'busy']}>
          <div class="mt-mem-head">
            <span class={['mt-mem-tag', k]}>{modalityLabel(row.modality)}</span>
            <span class="mt-mem-meta">{metaLine(row)}</span>
            {row.unverified && <span class="mt-mem-flag" title="这是助理对自己做过什么的描述，没有经过核实">助理自述，未核实</span>}
          </div>
          {isEditing ? (
            <div class="mt-mem-edit">
              <textarea
                class="mt-input" rows={4} value={draft.value} aria-label="记忆内容"
                onInput={(e: Event) => { draft.value = (e.target as HTMLTextAreaElement).value; editError.value = '' }}
                onKeydown={(e: KeyboardEvent) => onEditKey(e, row)}
              />
              {editError.value && <SetNote tone="err">{editError.value}</SetNote>}
              <div class="mt-mem-actions">
                <button type="button" class="mt-btn primary" disabled={working} onClick={() => { void save(row) }}>
                  {working ? <LoaderCircle class="mt-spin" size={13} /> : null}保存
                </button>
                <button type="button" class="mt-btn" disabled={working} onClick={cancelEdit}>取消</button>
                <span class="mt-set-sub inline">Ctrl + Enter 保存</span>
              </div>
            </div>
          ) : (
            <>
              <p class="mt-mem-text">{isOpen || !long ? readableText(row.content) : previewText(row.content)}</p>
              <div class="mt-mem-actions">
                {long && (
                  <button type="button" class="mt-mem-link" onClick={() => { open[row.id] = !isOpen }}>{isOpen ? '收起' : '展开全文'}</button>
                )}
                <span class="mt-mem-grow" />
                {canEdit(row) && (
                  <button type="button" class="mt-btn" disabled={!!busy.value} onClick={() => startEdit(row)}><Pencil size={13} />编辑</button>
                )}
                <button type="button" class="mt-btn danger" disabled={!!busy.value} onClick={() => { void forget(row) }}>
                  {working ? <LoaderCircle class="mt-spin" size={13} /> : <Trash2 size={13} />}忘掉
                </button>
              </div>
            </>
          )}
        </li>
      )
    }

    return () => (
      <>
        <SetNote tone="info">
          每次任务结束后，助理会把自己的回复记成“对话片段”，并从你说的话里提炼值得长期记住的事实；之后的任务开始时，会把相关的带上。
          这些都只保存在这台电脑上。记错了可以改，不想让它留着的可以让它忘掉。
        </SetNote>
        <SetCard title="助理记住了什么" hint={loaded.value && !error.value ? headline(rows.value.length, shown.value.length, LIST_LIMIT) : ''}>{{
          aside: () => (
            <button type="button" class="mt-icon-btn" disabled={loading.value} title="刷新" aria-label="刷新记忆列表" onClick={() => { void load() }}>
              <RefreshCw size={15} class={loading.value && 'mt-spin'} />
            </button>
          ),
          default: () => (
            <>
              {error.value && <SetNote tone="err">{error.value}</SetNote>}
              {!loaded.value && !error.value && <div class="mt-set-loading"><LoaderCircle class="mt-spin" size={16} />正在读取…</div>}
              {loaded.value && !error.value && rows.value.length === 0 && (
                <div class="mt-set-empty">
                  <strong>助理还没有记住什么</strong>
                  <span>完成几次任务后，这里会出现它留下的记录。</span>
                </div>
              )}
              {rows.value.length > 0 && (
                <>
                  <div class="mt-mem-tools">
                    <div class="mt-chips" role="group" aria-label="按类型筛选">
                      {KIND_FILTERS.map(f => (
                        <button key={f.id} type="button" class={['mt-chip', kind.value === f.id && 'on']} aria-pressed={kind.value === f.id} title={f.hint || undefined} onClick={() => { kind.value = f.id }}>
                          {f.label} <em>{counts.value[f.id]}</em>
                        </button>
                      ))}
                    </div>
                    <label class="mt-search mt-mem-search">
                      <Search size={14} />
                      <input value={query.value} placeholder="在记忆里搜索" aria-label="在记忆里搜索" onInput={(e: Event) => { query.value = (e.target as HTMLInputElement).value }} />
                    </label>
                  </div>
                  {shown.value.length === 0
                    ? <div class="mt-set-empty"><strong>没有匹配的记忆</strong><span>换个关键词，或切到“全部”。</span></div>
                    : <ul class="mt-mem-list">{shown.value.map(renderRow)}</ul>}
                </>
              )}
            </>
          ),
        }}</SetCard>
      </>
    )
  },
})
