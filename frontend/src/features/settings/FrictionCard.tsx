import { defineComponent, onMounted, ref } from 'vue'
import { LoaderCircle, RefreshCw } from 'lucide-vue-next'
import { wailsCall } from '../../shared/wails'
import type { DiagnosticsSnapshot } from '../../shared/ipc/types'
import {
  frictionHeadline, frictionLevel, frictionLevelLabel, formatWait,
  outcomeBreakdown, promptsPerSession, topFrictionTools, windowLabel,
  type FrictionReport,
} from './frictionModel'
import './friction-card.css'

/** 观察期默认看最近 30 天：太短会被一两次任务带偏，太长看不出最近的策略改动。 */
const DEFAULT_DAYS = 30

// 设置 / 审批摩擦：这个人有多经常被停下来点同意，点的时候等了多久。
//
// 策略在纸面上可以很宽松却仍然每次编辑都打断，所以这里看的是"每会话问了几次"，
// 不是"有多少工具标了需要审批"。它也是判断一次策略改动有没有用的依据。
export default defineComponent({
  name: 'FrictionCard',
  setup() {
    const report = ref<FrictionReport | null>(null)
    const loading = ref(true)
    const error = ref('')
    const days = ref(DEFAULT_DAYS)
    // 存哪了：直接读，不用打诊断包。出错不影响摩擦统计。
    const where = ref<DiagnosticsSnapshot | null>(null)

    const load = async (): Promise<void> => {
      loading.value = true
      try {
        const since = days.value > 0 ? Math.floor(Date.now() / 1000) - days.value * 86400 : 0
        const next = await wailsCall('GetApprovalFriction', since)
        if (!next || typeof next !== 'object') throw new Error('后端没有返回摩擦报告，可能需要更新到新版本。')
        if (next.success === false) throw new Error(String(next.error || '读取失败'))
        report.value = next.report as FrictionReport
        error.value = ''
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
        report.value = null
      } finally {
        loading.value = false
      }
      try {
        where.value = await wailsCall('GetDiagnostics')
      } catch {
        where.value = null
      }
    }

    onMounted(() => { void load() })

    const pick = (d: number) => {
      if (days.value === d) return
      days.value = d
      void load()
    }

    return () => {
      const r = report.value
      const level = frictionLevel(r)
      const items = topFrictionTools(r)
      const o = outcomeBreakdown(r)
      const per = promptsPerSession(r)
      return (
        <section class="settings-surface friction-card">
          <div class="settings-surface-heading">
            <div>
              <h3>审批摩擦</h3>
              <p>
                这段时间里运行时打断你几次、每次你等了多久。数字偏高说明策略太紧，
                偏低或大量没人答复说明请求没送到你会看的界面上。
              </p>
            </div>
            <div class="friction-actions">
              {[7, 30, 0].map(d => (
                <button
                  key={d}
                  type="button"
                  class={['friction-range', days.value === d && 'active']}
                  onClick={() => pick(d)}
                >
                  {d === 0 ? '全部' : `${d} 天`}
                </button>
              ))}
              <button type="button" class="friction-refresh" onClick={() => void load()} disabled={loading.value}>
                {loading.value ? <LoaderCircle size={14} class="spin" /> : <RefreshCw size={14} />}
                重新统计
              </button>
            </div>
          </div>

          {error.value && <div class="friction-error">读取失败：{error.value}</div>}

          {!error.value && loading.value && !r && (
            <div class="friction-loading"><LoaderCircle size={16} class="spin" /> 正在统计…</div>
          )}

          {!error.value && r && (
            <>
              <div class={['friction-summary', `level-${level}`]}>
                <div class="friction-level">
                  <span class="friction-level-tag">摩擦 {frictionLevelLabel(level)}</span>
                  <span class="friction-level-window">{windowLabel(r)}</span>
                </div>
                <p class="friction-headline">{frictionHeadline(r)}</p>
              </div>

              <div class="friction-stats">
                <div class="friction-stat">
                  <div class="friction-stat-value">{r.sessions}</div>
                  <div class="friction-stat-label">会话</div>
                </div>
                <div class="friction-stat">
                  <div class="friction-stat-value">{r.prompts}</div>
                  <div class="friction-stat-label">审批请求</div>
                </div>
                <div class="friction-stat">
                  <div class="friction-stat-value">{per === null ? '—' : per.toFixed(1).replace(/\.0$/, '')}</div>
                  <div class="friction-stat-label">每会话</div>
                </div>
                <div class="friction-stat">
                  <div class="friction-stat-value">{formatWait(r.waited_ms)}</div>
                  <div class="friction-stat-label">累计等待</div>
                </div>
                <div class="friction-stat">
                  <div class="friction-stat-value">{formatWait(r.waited_ms && r.answered_prompts ? r.waited_ms / r.answered_prompts : 0)}</div>
                  <div class="friction-stat-label">每次平均</div>
                </div>
              </div>

              {(o.approved || o.rejected || o.remembered || o.denied || o.unanswered) && (
                <div class="friction-outcomes">
                  {o.approved > 0 && <span class="friction-outcome ok">同意 {o.approved}</span>}
                  {o.remembered > 0 && <span class="friction-outcome ok">记住 {o.remembered}</span>}
                  {o.rejected > 0 && <span class="friction-outcome no">拒绝 {o.rejected}</span>}
                  {o.denied > 0 && <span class="friction-outcome no">策略拦截 {o.denied}</span>}
                  {o.unanswered > 0 && <span class="friction-outcome stuck">没人答复 {o.unanswered}</span>}
                </div>
              )}

              {items.length > 0 && (
                <table class="friction-table">
                  <thead>
                    <tr><th>工具</th><th>问了</th><th>同意</th><th>拒绝</th><th>中位等待</th></tr>
                  </thead>
                  <tbody>
                    {items.map(t => (
                      <tr key={t.tool}>
                        <td class="friction-tool">{t.tool}</td>
                        <td>{t.asked}</td>
                        <td>{t.approved}</td>
                        <td>{t.rejected > 0 ? t.rejected : '—'}</td>
                        <td>{formatWait(t.median_wait_ms)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}

              {r.notes && r.notes.length > 0 && (
                <ul class="friction-notes">
                  {r.notes.map((n, i) => <li key={i}>{n}</li>)}
                </ul>
              )}
            </>
          )}

          {where.value && (
            <div class="friction-where">
              <div class="friction-where-title">东西存在哪</div>
              <dl class="friction-where-list">
                {where.value.session_count !== undefined && (
                  <div><dt>会话数</dt><dd>{where.value.session_count}</dd></div>
                )}
                {where.value.data_dir && (
                  <div><dt>数据目录</dt><dd class="mono" title={where.value.data_dir}>{where.value.data_dir}</dd></div>
                )}
                {where.value.db_path && (
                  <div><dt>数据库</dt><dd class="mono" title={where.value.db_path}>{where.value.db_path}</dd></div>
                )}
                {where.value.log_file && (
                  <div><dt>日志</dt><dd class="mono" title={where.value.log_file}>{where.value.log_file}</dd></div>
                )}
              </dl>
              {where.value.sessions_error && (
                <div class="friction-error">读会话列表失败：{where.value.sessions_error}</div>
              )}
            </div>
          )}
        </section>
      )
    }
  },
})
