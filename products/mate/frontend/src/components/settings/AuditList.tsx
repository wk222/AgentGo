// 安全中心 → 操作记录: what the assistant did with files and commands, what it asked about, what was refused.
// The engine keeps one audit line per tool call; models/auditModel.ts says them in plain words. "重点" shows the
// lines worth a look (asked, approved, refused, blocked, failed, risky), "全部" every one.
import { computed, defineComponent, onMounted, ref, watch } from 'vue'
import { Ban, Check, ChevronRight, CircleAlert, CircleHelp, Copy, Download, Info, LoaderCircle, RefreshCw, Search, X } from 'lucide-vue-next'
import { wailsCall } from '@agentgo/shared/wails'
import { copyToClipboard } from '@agentgo/shared/clipboard'
import { notify } from '@agentgo/shared/ui/notify'
import { sessionIdOf, sessionTitle } from '@agentgo/stores/useChat'
import {
  OUTCOME_LABEL, RANGES, RISK_LABEL, bareSession, describeAll, exportName, filterRows, fullTime, groupByDay, sinceFor,
  summarize, tableOf, timeOf, toCsv, toTsv, type AuditRow, type Range, type Scope,
} from '../../models/auditModel'
import { useMateChat, useTaskActions } from '../../state/mateChat'
import { useMate } from '../../state/useMate'
import { SetCard, SetNote, segmented } from './atoms'

const LIMIT = 1000 // the engine caps a page at 2000
const PAGE = 200 // rows drawn at a time

const SCOPES: Array<{ id: Scope; label: string }> = [{ id: 'notable', label: '重点' }, { id: 'all', label: '全部' }]

function iconOf(r: AuditRow) {
  if (r.outcome === 'blocked') return <Ban size={14} />
  if (r.outcome === 'asked') return <CircleHelp size={14} />
  if (r.outcome === 'rejected') return <X size={14} />
  if (r.outcome === 'failed' || r.failed) return <CircleAlert size={14} />
  if (r.outcome === 'note') return <Info size={14} />
  return <Check size={14} />
}

/** Hand the text to the browser as a file. A byte-order mark makes Excel read the Chinese correctly. */
function saveFile(name: string, text: string) {
  const url = URL.createObjectURL(new Blob(['\ufeff', text], { type: 'text/csv;charset=utf-8' }))
  const a = document.createElement('a')
  a.href = url
  a.download = name
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 10_000)
}

export default defineComponent({
  name: 'MateAuditList',
  setup() {
    const chat = useMateChat()
    const mate = useMate()
    const actions = useTaskActions(chat)

    const range = ref<Range>('7d')
    const scope = ref<Scope>('notable')
    const query = ref('')
    const rows = ref<AuditRow[]>([])
    const truncated = ref(false)
    const loading = ref(false)
    const loaded = ref(false)
    const error = ref('')
    const opened = ref<string[]>([])
    const shown = ref(PAGE)
    const now = ref(new Date())
    let latest = 0 // a slower, older answer must not overwrite the newer one

    const titles = computed(() => {
      const map = new Map<string, string>()
      for (const s of chat.sessions.value) map.set(bareSession(sessionIdOf(s)), sessionTitle(s))
      return map
    })
    const titleOf = (session: string) => titles.value.get(session) ?? ''

    const load = async () => {
      const mine = ++latest
      loading.value = true
      error.value = ''
      try {
        const at = new Date()
        const r = await wailsCall('ListGovernanceAudit', LIMIT, sinceFor(range.value, at))
        if (mine !== latest) return
        if (r?.success === false) {
          rows.value = []
          truncated.value = false
          error.value = String(r.error || '读取操作记录失败')
          return
        }
        now.value = at
        rows.value = describeAll(r?.entries)
        truncated.value = r?.truncated === true
        opened.value = []
        shown.value = PAGE
        loaded.value = true
      } catch (e) {
        if (mine !== latest) return
        rows.value = []
        error.value = `读取操作记录失败：${(e as Error)?.message || e}`
      } finally {
        if (mine === latest) loading.value = false
      }
    }
    onMounted(load)
    watch(range, () => { void load() })
    watch([scope, query], () => { shown.value = PAGE })

    const filtered = computed(() => filterRows(rows.value, scope.value, query.value, titleOf))
    const stats = computed(() => summarize(rows.value))
    const groups = computed(() => groupByDay(filtered.value.slice(0, shown.value), now.value))
    const rangeLabel = computed(() => RANGES.find(r => r.id === range.value)?.label ?? '')

    const toggle = (id: string) => {
      opened.value = opened.value.includes(id) ? opened.value.filter(x => x !== id) : [...opened.value, id]
    }

    const openTask = (session: string) => {
      mate.closeSettings()
      void actions.open(session)
    }

    const copyTable = async () => {
      const n = filtered.value.length
      if (n === 0) return
      if (await copyToClipboard(toTsv(tableOf(filtered.value, titleOf)))) notify.success(`已复制 ${n} 条记录，可以直接粘贴到 Excel`)
      else notify.error('无法写入剪贴板')
    }
    const download = () => {
      if (filtered.value.length === 0) return
      saveFile(exportName(new Date()), toCsv(tableOf(filtered.value, titleOf)))
    }

    const detailBox = (r: AuditRow) => {
      const title = titleOf(r.session)
      return (
        <dl class="mt-audit-box">
          <div><dt>时间</dt><dd>{fullTime(r.at)}</dd></div>
          {r.session && (
            <div>
              <dt>任务</dt>
              <dd>
                {title
                  ? <button type="button" class="mt-link" onClick={() => openTask(r.session)}>{title}<ChevronRight size={12} /></button>
                  : '这个任务已经删除'}
              </dd>
            </div>
          )}
          {r.tool && <div><dt>内部名称</dt><dd class="mono">{r.tool}</dd></div>}
          {r.result && <div><dt>记录的结果</dt><dd class="mono">{r.result}</dd></div>}
          {r.args && <div class="wide"><dt>参数</dt><dd><pre>{r.args}</pre></dd></div>}
        </dl>
      )
    }

    const row = (r: AuditRow) => {
      const isOpen = opened.value.includes(r.id)
      return (
        <li key={r.id} class={['mt-audit-row', isOpen && 'open']}>
          <button type="button" class="mt-audit-main" aria-expanded={isOpen} onClick={() => toggle(r.id)}>
            <time title={fullTime(r.at)}>{timeOf(r.at)}</time>
            <span class={['mt-audit-icon', r.outcome, r.failed && 'failed']}>{iconOf(r)}</span>
            <span class="mt-audit-text">
              <span class="mt-audit-line">
                <b>{r.what}</b>
                {r.detail && <span class="mt-audit-obj" title={r.detail}>{r.detail}</span>}
              </span>
              {r.why && <small>{r.why}</small>}
            </span>
            <span class="mt-audit-tags">
              <i class={['mt-pill', r.outcome]}>{OUTCOME_LABEL[r.outcome]}</i>
              {r.failed && r.outcome !== 'failed' && <i class="mt-pill failed">出错</i>}
              {r.risk && <i class={['mt-pill', 'risk', r.risk]}>{RISK_LABEL[r.risk]}</i>}
            </span>
            <ChevronRight class="mt-audit-caret" size={14} />
          </button>
          {isOpen && detailBox(r)}
        </li>
      )
    }

    const empty = () => {
      if (rows.value.length === 0) {
        return (
          <div class="mt-set-empty">
            <strong>{rangeLabel.value}没有操作记录</strong>
            <span>AI 改文件、执行命令这类操作，都会记在这里。</span>
          </div>
        )
      }
      if (query.value.trim()) {
        return <div class="mt-set-empty"><strong>没有匹配「{query.value.trim()}」的记录</strong><span>换个词，或把范围改成“全部”再找找。</span></div>
      }
      return (
        <div class="mt-set-empty">
          <strong>{rangeLabel.value}没有需要留意的操作</strong>
          <span>共 {rows.value.length} 条记录，都是正常执行的常规操作。</span>
          <button type="button" class="mt-btn" onClick={() => { scope.value = 'all' }}>查看全部 {rows.value.length} 条</button>
        </div>
      )
    }

    return () => (
      <SetCard title="操作记录" hint="AI 做过什么、问过你什么、什么被拦下。记录保存在这台电脑上。">{{
        aside: () => (
          <>
            <button type="button" class="mt-btn" disabled={filtered.value.length === 0} title="复制当前列表，粘贴到 Excel" onClick={() => { void copyTable() }}>
              <Copy size={13} />复制
            </button>
            <button type="button" class="mt-btn" disabled={filtered.value.length === 0} title="把当前列表下载为 CSV 文件" onClick={download}>
              <Download size={13} />导出
            </button>
          </>
        ),
        default: () => (
          <>
            <div class="mt-audit-bar">
              {segmented(SCOPES, scope.value, id => { scope.value = id }, '显示范围')}
              {segmented(RANGES, range.value, id => { range.value = id }, '时间范围')}
              <label class="mt-audit-search">
                <Search size={14} />
                <input
                  type="search" value={query.value} placeholder="搜索操作、文件或任务" aria-label="搜索操作记录"
                  onInput={(e: Event) => { query.value = (e.target as HTMLInputElement).value }}
                />
              </label>
              <button type="button" class="mt-icon-btn" disabled={loading.value} title="刷新" aria-label="刷新操作记录" onClick={() => { void load() }}>
                <RefreshCw size={15} class={loading.value && 'mt-spin'} />
              </button>
            </div>

            {error.value && <SetNote tone="err">{error.value}</SetNote>}
            {!error.value && !loaded.value && loading.value && <div class="mt-set-loading"><LoaderCircle class="mt-spin" size={16} />正在读取…</div>}

            {loaded.value && !error.value && (
              <>
                <p class="mt-audit-sum">
                  {rangeLabel.value}共 {stats.value.total} 条
                  <span>问过你 {stats.value.asked} 次</span>
                  <span>拦下 {stats.value.blocked} 次</span>
                  <span>出错 {stats.value.failed} 次</span>
                </p>
                {filtered.value.length === 0
                  ? empty()
                  : groups.value.map(g => (
                    <section key={g.key} class="mt-audit-day">
                      <h4>{g.label}</h4>
                      <ul>{g.rows.map(row)}</ul>
                    </section>
                  ))}
                {filtered.value.length > shown.value && (
                  <div class="mt-audit-more">
                    <button type="button" class="mt-btn" onClick={() => { shown.value += PAGE }}>
                      再显示 {Math.min(PAGE, filtered.value.length - shown.value)} 条（还有 {filtered.value.length - shown.value} 条）
                    </button>
                  </div>
                )}
                {truncated.value && (
                  <SetNote>只列出了最近的 {rows.value.length} 条，更早的记录还在，但没有显示。缩小时间范围可以看得更细。</SetNote>
                )}
              </>
            )}
          </>
        ),
      }}</SetCard>
    )
  },
})
