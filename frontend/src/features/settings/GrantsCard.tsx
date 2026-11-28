import { defineComponent, onMounted, ref } from 'vue'
import { LoaderCircle, RefreshCw, Trash2 } from 'lucide-vue-next'
import { wailsCall } from '../../shared/wails'
import { confirmDialog, notify } from '../../shared/ui/notify'
import {
  createdLabel, grantsHeadline, groupGrantsByWorkspace, persistenceLabel, persistenceOf,
  shortenPath, sortPatternRules, sortRememberedTools,
  type PathGrant, type PatternRule,
} from './grantsModel'
import './grants-card.css'

/** 当前会话的 id：记住的"这个工具不再问"是按会话存的，拿不到就只显示跨会话的那两类。 */
function currentSessionID(): string {
  try {
    return String(localStorage.getItem('agentgo.activeSession') || '').trim()
  } catch {
    return ''
  }
}

// 设置 / 已授权的权限：本会话记住的工具、工作区级命令规则、工作区外目录。
//
// 这是「审批摩擦」的另一半。摩擦高说明你被问烦了；这里回答"那我到底放开了什么"。
// 三类权限的持久程度不同，必须分开显示——会话级的明天就没了，磁盘上的重启还在。
export default defineComponent({
  name: 'GrantsCard',
  setup() {
    const tools = ref<string[]>([])
    const rules = ref<PatternRule[]>([])
    const grants = ref<PathGrant[]>([])
    const loading = ref(true)
    const error = ref('')
    const busyKey = ref('')

    const load = async (): Promise<void> => {
      loading.value = true
      const sid = currentSessionID()
      // 三类分开取：一类失败不该让另外两类也看不见。
      const problems: string[] = []
      if (sid) {
        try {
          tools.value = sortRememberedTools(await wailsCall('ListRememberedTools', sid))
        } catch (e) {
          problems.push('记住的工具：' + (e instanceof Error ? e.message : String(e)))
          tools.value = []
        }
      } else {
        tools.value = []
      }
      try {
        rules.value = sortPatternRules(await wailsCall('ListPatternRules'))
      } catch (e) {
        problems.push('命令规则：' + (e instanceof Error ? e.message : String(e)))
        rules.value = []
      }
      try {
        const res = await wailsCall('ListPathGrants', '')
        grants.value = Array.isArray(res?.grants) ? res.grants : []
      } catch (e) {
        problems.push('目录授权：' + (e instanceof Error ? e.message : String(e)))
        grants.value = []
      }
      error.value = problems.join('；')
      loading.value = false
    }

    onMounted(() => { void load() })

    const revokeRule = async (r: PatternRule) => {
      const key = `rule:${r.tool}:${r.prefix}`
      if (busyKey.value) return
      const ok = await confirmDialog(`以后「${r.tool}」里以「${r.prefix || '（全部）'}」开头的命令会重新询问。`, {
        title: '收回这条规则',
        okText: '收回',
        danger: true,
      })
      if (!ok) return
      busyKey.value = key
      try {
        const res = await wailsCall('RemovePatternRule', r.tool, r.prefix)
        if (res?.success === false) throw new Error(String(res.error || '收回失败'))
        await load()
      } catch (e) {
        notify.error('收回失败：' + (e instanceof Error ? e.message : String(e)))
      } finally {
        busyKey.value = ''
      }
    }

    const revokeGrant = async (g: PathGrant) => {
      if (busyKey.value) return
      const ok = await confirmDialog(`以后再用到 ${g.path} 时会重新询问。工作区自己的文件不受影响。`, {
        title: '收回目录授权',
        okText: '收回',
        danger: true,
      })
      if (!ok) return
      busyKey.value = 'grant:' + g.path
      try {
        const res = await wailsCall('RevokePathGrant', g.workspace, g.path)
        if (res?.success === false) throw new Error(String(res.error || '收回失败'))
        await load()
      } catch (e) {
        notify.error('收回失败：' + (e instanceof Error ? e.message : String(e)))
      } finally {
        busyKey.value = ''
      }
    }

    const revokeAllGrants = async (workspace: string) => {
      if (busyKey.value) return
      const ok = await confirmDialog('这个工作区下批准过的所有目录都会被收回，之后再次使用会重新询问。', {
        title: '收回这个工作区的全部目录授权',
        okText: '全部收回',
        danger: true,
      })
      if (!ok) return
      busyKey.value = 'all:' + workspace
      try {
        const res = await wailsCall('RevokeAllPathGrants', workspace)
        if (res?.success === false) throw new Error(String(res.error || '收回失败'))
        await load()
      } catch (e) {
        notify.error('收回失败：' + (e instanceof Error ? e.message : String(e)))
      } finally {
        busyKey.value = ''
      }
    }

    return () => {
      const groups = groupGrantsByWorkspace(grants.value)
      return (
        <section class="settings-surface grants-card">
          <div class="settings-surface-heading">
            <div>
              <h3>已授权的权限</h3>
              <p>
                你点过“同意”或“总是允许”之后留下来的东西。三类权限的持续时间不同，
                分开放是为了让“这条什么时候会失效”一眼看得见。
              </p>
            </div>
            <button type="button" class="grants-refresh" onClick={() => void load()} disabled={loading.value}>
              {loading.value ? <LoaderCircle size={14} class="spin" /> : <RefreshCw size={14} />}
              刷新
            </button>
          </div>

          {error.value && <div class="grants-error">读取不完整：{error.value}</div>}

          {loading.value && !tools.value.length && !grants.value.length && (
            <div class="grants-loading"><LoaderCircle size={16} class="spin" /> 正在读取…</div>
          )}

          <p class="grants-headline">
            {grantsHeadline(tools.value, rules.value, grants.value)}
          </p>

          {/* 1. 本会话记住的工具 */}
          <div class="grants-group">
            <div class="grants-group-head">
              <span class="grants-group-title">本会话不再询问的工具</span>
              <span class="grants-ttl ttl-session">{persistenceLabel(persistenceOf('tool'))}</span>
              <span class="grants-count">{tools.value.length}</span>
            </div>
            {tools.value.length === 0 ? (
              <p class="grants-empty">这个会话还没有记住任何工具。</p>
            ) : (
              <div class="grants-chips">
                {tools.value.map(t => (
                  <span key={t} class="grants-chip mono" title={`${t}：这个会话里不再询问`}>{t}</span>
                ))}
              </div>
            )}
          </div>

          {/* 2. 工作区级命令规则 */}
          <div class="grants-group">
            <div class="grants-group-head">
              <span class="grants-group-title">放开的命令规则</span>
              <span class="grants-ttl ttl-workspace">{persistenceLabel(persistenceOf('pattern'))}</span>
              <span class="grants-count">{rules.value.length}</span>
            </div>
            {rules.value.length === 0 ? (
              <p class="grants-empty">没有“这类命令可以”的规则。</p>
            ) : (
              <table class="grants-table">
                <thead><tr><th>工具</th><th>命令开头</th><th>建立于</th><th /></tr></thead>
                <tbody>
                  {rules.value.map(r => {
                    const key = `rule:${r.tool}:${r.prefix}`
                    return (
                      <tr key={key}>
                        <td class="mono">{r.tool}</td>
                        <td class="mono grants-prefix">{r.prefix || '（全部）'}</td>
                        <td class="grants-when">{createdLabel(r.created_at) || '—'}</td>
                        <td class="grants-actions">
                          <button
                            type="button"
                            class="grants-revoke"
                            disabled={!!busyKey.value}
                            title="收回：以后重新询问"
                            onClick={() => void revokeRule(r)}
                          >
                            {busyKey.value === key ? <LoaderCircle size={12} class="spin" /> : <Trash2 size={12} />}
                            收回
                          </button>
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            )}
          </div>

          {/* 3. 工作区外目录 */}
          <div class="grants-group">
            <div class="grants-group-head">
              <span class="grants-group-title">工作区外的目录</span>
              <span class="grants-ttl ttl-disk">{persistenceLabel(persistenceOf('path'))}</span>
              <span class="grants-count">{grants.value.length}</span>
            </div>
            {groups.length === 0 ? (
              <p class="grants-empty">没有放开工作区外的任何目录。</p>
            ) : (
              groups.map(g => (
                <div key={g.workspace || '(unknown)'} class="grants-workspace">
                  <div class="grants-workspace-head">
                    <span class="grants-workspace-name mono" title={g.workspace}>
                      {g.workspace ? shortenPath(g.workspace, 2) : '（未知工作区）'}
                    </span>
                    <button
                      type="button"
                      class="grants-revoke"
                      disabled={!!busyKey.value}
                      onClick={() => void revokeAllGrants(g.workspace)}
                    >
                      全部收回
                    </button>
                  </div>
                  <ul class="grants-paths">
                    {g.paths.map(p => (
                      <li key={p}>
                        <span class="mono" title={p}>{shortenPath(p, 3)}</span>
                        <button
                          type="button"
                          class="grants-revoke"
                          disabled={!!busyKey.value}
                          onClick={() => void revokeGrant({ workspace: g.workspace, path: p })}
                        >
                          收回
                        </button>
                      </li>
                    ))}
                  </ul>
                </div>
              ))
            )}
          </div>
        </section>
      )
    }
  },
})
