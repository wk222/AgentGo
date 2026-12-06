// 记忆中心：查看系统蒸馏并记住的长期偏好/项目事实，支持记忆树刷新与矛盾检测及 AI 裁决纠错。
import { computed, defineComponent, onMounted, ref } from 'vue'
import { Brain, RefreshCw, Scale, Search, Sparkles } from 'lucide-vue-next'
import type { MemoryContradiction, MemoryRecord, MemoryTreeOverview } from '@agentgo/shared/ipc/types'
import { notify } from '@agentgo/shared/ui/notify'
import { wailsCall } from '@agentgo/shared/wails'
import { filterMemories, normalizeMemoryRecords, scopeLabel, type MemoryScopeFilter } from '../models/memoryCenterModel'
import { modalityLabel } from '../models/memoryModel'
import PageTop from './PageTop'

type Tab = 'list' | 'contradictions' | 'qa'

const SCOPES: Array<{ id: MemoryScopeFilter; label: string }> = [
  { id: 'all', label: '全部' },
  { id: 'user', label: '个人偏好' },
  { id: 'project', label: '项目记忆' },
  { id: 'session', label: '会话记忆' },
]

function fmtDate(sec: number): string {
  if (!sec) return ''
  const ms = sec < 1e12 ? sec * 1000 : sec
  const d = new Date(ms)
  if (Number.isNaN(d.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getMonth() + 1}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export default defineComponent({
  name: 'MateMemoryPage',
  setup() {
    const tab = ref<Tab>('list')
    const scope = ref<MemoryScopeFilter>('all')
    const query = ref('')
    const loading = ref(false)
    const distilling = ref(false)
    const records = ref<MemoryRecord[]>([])
    const treeOverview = ref<MemoryTreeOverview | null>(null)

    // Contradiction detector state
    const probeText = ref('')
    const checking = ref(false)
    const conflicts = ref<MemoryContradiction[]>([])
    const resolvingId = ref('')

    const load = async () => {
      loading.value = true
      try {
        const [rawList, treeRes] = await Promise.all([
          wailsCall('ListMemoriesByScope', '', 120).catch(() => []),
          wailsCall('GetMemoryTree', 'all', '').catch(() => null),
        ])
        records.value = normalizeMemoryRecords(rawList)
        treeOverview.value = treeRes?.overview || null
      } finally {
        loading.value = false
      }
    }

    onMounted(() => { void load() })

    // Memory Recall QA state
    const qaQuery = ref('')
    const qaLoading = ref(false)
    const qaPrompt = ref('')
    const qaRecords = ref<Array<MemoryRecord & { rank?: number; estimated_score?: number; why?: string }>>([])

    const runRecallQA = async () => {
      const q = qaQuery.value.trim()
      if (!q || qaLoading.value) return
      qaLoading.value = true
      try {
        const res = await wailsCall('MemoryRecallQA', q, 'all', '', 8)
        if (res?.success === false) {
          notify.error(res.error || '记忆检索失败')
          return
        }
        qaPrompt.value = String(res?.prompt || '')
        qaRecords.value = Array.isArray(res?.records) ? res.records : []
      } catch (e: any) {
        notify.error(`记忆问答失败：${e?.message || e}`)
      } finally {
        qaLoading.value = false
      }
    }

    const shown = computed(() => filterMemories(records.value, scope.value, query.value))

    const runDistill = async () => {
      if (distilling.value) return
      distilling.value = true
      try {
        await wailsCall('MemoryDistill', 'all')
        await wailsCall('RefreshMemoryTree', 'all').catch(() => null)
        notify.success('已完成记忆蒸馏与记忆树刷新')
        await load()
      } catch (e: any) {
        notify.error(`蒸馏失败：${e?.message || e}`)
      } finally {
        distilling.value = false
      }
    }

    const checkConflict = async () => {
      const fact = probeText.value.trim()
      if (!fact || checking.value) return
      checking.value = true
      try {
        const res = await wailsCall('DetectMemoryContradictions', fact, 'all')
        conflicts.value = Array.isArray(res) ? res : []
        if (conflicts.value.length === 0) {
          notify.info('未检测到与现有长期记忆存在冲突')
        }
      } catch (e: any) {
        notify.error(`冲突检测失败：${e?.message || e}`)
      } finally {
        checking.value = false
      }
    }

    const resolveConflict = async (existingId: string) => {
      if (resolvingId.value) return
      resolvingId.value = existingId
      try {
        const other = records.value.find(r => r.id !== existingId)?.id || existingId
        const res = await wailsCall('ResolveAndApplyMemoryTruth', existingId, other)
        if (res?.success === false) {
          notify.error(String(res.error || '裁决失败'))
        } else {
          notify.success('已完成 AI 真相裁决并更新长期记忆')
          conflicts.value = conflicts.value.filter(c => c.existing_id !== existingId)
          await load()
        }
      } catch (e: any) {
        notify.error(`裁决失败：${e?.message || e}`)
      } finally {
        resolvingId.value = ''
      }
    }

    return () => (
      <section class="mt-page">
        <PageTop />
        <div class="mt-page-scroll">
          <div class="mt-page-inner">
            <header class="mt-page-head">
              <div class="mt-page-title">
                <h1>记忆中心</h1>
                <p>查看与管理智能体沉淀的长期偏好、项目上下文，并在信息冲突时做一致性纠错。</p>
              </div>
              <div class="mt-page-actions">
                <button type="button" class="mt-btn lg" disabled={loading.value} onClick={() => void load()}>
                  <RefreshCw size={14} class={loading.value ? 'mt-spin' : ''} />刷新
                </button>
                <button type="button" class="mt-btn primary lg" disabled={distilling.value} onClick={() => void runDistill()}>
                  <Sparkles size={14} />{distilling.value ? '蒸馏中…' : '立即蒸馏'}
                </button>
              </div>
            </header>

            {treeOverview.value && (
              <div class="mt-mem-summary">
                <span>记忆条目：<strong>{treeOverview.value.records}</strong></span>
                <span>树摘要节点：<strong>{treeOverview.value.nodes}</strong>（{treeOverview.value.levels} 层）</span>
                <span>状态：<strong>{treeOverview.value.ready ? (treeOverview.value.stale ? '待刷新' : '已同步') : '尚未构建'}</strong></span>
              </div>
            )}

            <div class="mt-toolbar">
              <div class="mt-tabs" role="tablist">
                <button type="button" role="tab" aria-selected={tab.value === 'list'} class={['mt-tab', tab.value === 'list' && 'active']} onClick={() => { tab.value = 'list' }}>
                  <Brain size={14} />记忆条目<em>{records.value.length}</em>
                </button>
                <button type="button" role="tab" aria-selected={tab.value === 'contradictions'} class={['mt-tab', tab.value === 'contradictions' && 'active']} onClick={() => { tab.value = 'contradictions' }}>
                  <Scale size={14} />矛盾纠错<em>{conflicts.value.length}</em>
                </button>
                <button type="button" role="tab" aria-selected={tab.value === 'qa'} class={['mt-tab', tab.value === 'qa' && 'active']} onClick={() => { tab.value = 'qa' }}>
                  <Search size={14} />记忆问答
                </button>
              </div>

              {tab.value === 'list' && (
                <label class="mt-page-search">
                  <Search size={14} />
                  <input value={query.value} placeholder="搜索记忆内容或标签" aria-label="搜索记忆" onInput={(e: Event) => { query.value = (e.target as HTMLInputElement).value }} />
                </label>
              )}
            </div>

            {tab.value === 'list' ? (
              <>
                <div class="mt-chips">
                  {SCOPES.map(s => (
                    <button key={s.id} type="button" class={['mt-chip', scope.value === s.id && 'on']} onClick={() => { scope.value = s.id }}>
                      {s.label}
                    </button>
                  ))}
                </div>

                {shown.value.length === 0 ? (
                  <div class="mt-empty wide">
                    <Brain size={28} strokeWidth={1.5} />
                    <p>暂无匹配的长期记忆</p>
                    <span>对话结束后或点击右上角「立即蒸馏」，工作偏好与项目事实会自动沉淀到这里。</span>
                  </div>
                ) : (
                  <div class="mt-mem-list">
                    {shown.value.map(rec => (
                      <article key={rec.id} class="mt-mem-card">
                        <div class="mt-mem-head">
                          <span class="mt-tag">{scopeLabel(rec.scope)}</span>
                          {rec.modality && <span class="mt-tag soft">{modalityLabel(rec.modality)}</span>}
                          {rec.is_canonical && <span class="mt-pro-badge ok">权威事实</span>}
                          <span class="mt-mem-time">{fmtDate(rec.updated_at || rec.created_at)}</span>
                        </div>
                        <p class="mt-mem-body">{rec.content}</p>
                      </article>
                    ))}
                  </div>
                )}
              </>
            ) : tab.value === 'contradictions' ? (
              <div class="mt-mem-conflict-box">
                <div class="mt-mem-probe">
                  <input
                    value={probeText.value}
                    placeholder="输入一条新的事实或偏好（例如：新服务端口已改成 9090），检测与已有记忆是否冲突…"
                    aria-label="输入待检测事实"
                    onInput={(e: Event) => { probeText.value = (e.target as HTMLInputElement).value }}
                  />
                  <button type="button" class="mt-btn primary lg" disabled={checking.value || !probeText.value.trim()} onClick={() => void checkConflict()}>
                    {checking.value ? '检测中…' : '检测冲突'}
                  </button>
                </div>

                {conflicts.value.length > 0 && (
                  <div class="mt-mem-list">
                    {conflicts.value.map(c => {
                      const rec = records.value.find(r => r.id === c.existing_id)
                      return (
                        <article key={c.existing_id} class="mt-mem-card">
                          <div class="mt-mem-head">
                            <span class="mt-pro-badge warn">检测到矛盾</span>
                            <code class="mt-ext-id">{c.existing_id}</code>
                            <button
                              type="button"
                              class="mt-btn"
                              disabled={resolvingId.value === c.existing_id}
                              onClick={() => void resolveConflict(c.existing_id)}
                            >
                              {resolvingId.value === c.existing_id ? '裁决中…' : 'AI 裁决并应用真相'}
                            </button>
                          </div>
                          <p class="mt-mem-body">{c.explanation}</p>
                          {rec && <p class="mt-field-note">原记忆内容：{rec.content}</p>}
                        </article>
                      )
                    })}
                  </div>
                )}
              </div>
            ) : (
              <div class="mt-mem-conflict-box">
                <div class="mt-mem-probe">
                  <input
                    value={qaQuery.value}
                    placeholder="提问验证智能体记住了什么（例如：我的部署规范、代码风格偏好或项目端口）…"
                    aria-label="提问长期记忆"
                    onInput={(e: Event) => { qaQuery.value = (e.target as HTMLInputElement).value }}
                    onKeydown={(e: KeyboardEvent) => { if (e.key === 'Enter') void runRecallQA() }}
                  />
                  <button type="button" class="mt-btn primary lg" disabled={qaLoading.value || !qaQuery.value.trim()} onClick={() => void runRecallQA()}>
                    {qaLoading.value ? '检索中…' : '检验召回'}
                  </button>
                </div>

                {qaPrompt.value && (
                  <div class="mt-durable-diag">
                    <div><strong>模型实际注入上下文预览：</strong></div>
                    <pre class="mt-wf-output">{qaPrompt.value}</pre>
                  </div>
                )}

                {qaRecords.value.length > 0 && (
                  <div class="mt-mem-list">
                    {qaRecords.value.map(rec => (
                      <article key={rec.id} class="mt-mem-card">
                        <div class="mt-mem-head">
                          {rec.rank != null && <span class="mt-pro-badge ok">#{rec.rank}</span>}
                          <span class="mt-tag">{scopeLabel(rec.scope)}</span>
                          {rec.estimated_score != null && <span class="mt-mem-time">相关度 {rec.estimated_score}</span>}
                        </div>
                        <p class="mt-mem-body">{rec.content}</p>
                        {rec.why && <p class="mt-field-note">{rec.why}</p>}
                      </article>
                    ))}
                  </div>
                )}
              </div>
            )}
          </div>
        </div>
      </section>
    )
  },
})
