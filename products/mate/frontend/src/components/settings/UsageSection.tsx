// 用量与诊断: how many tokens the last days used (from the usage each model call reports, kept on this computer),
// and a diagnostics package to hand to whoever is helping when something does not work.
import { computed, defineComponent, onMounted, ref } from 'vue'
import { BarChart3, Check, Copy, Download, LifeBuoy, LoaderCircle, RefreshCw } from 'lucide-vue-next'
import { wailsCall, wailsCallWithTimeout } from '@agentgo/shared/wails'
import { copyToClipboard } from '@agentgo/shared/clipboard'
import { notify } from '@agentgo/shared/ui/notify'
import type { DiagnosticsExport, UsageSummary } from '@agentgo/shared/ipc/types'
import { cacheHint, dayBars, formatBytes, formatPercent, formatTokens, rangeLabel, USAGE_RANGES } from '@agentgo/features/settings/usageModel'
import { SetCard, SetNote } from './atoms'

// What the package holds and leaves out (see internal/bridge ExportDiagnostics): said plainly so people can decide.
const INCLUDED = ['版本、系统与运行方式', '模型连接：地址和模型名（不含密钥）', '运行参数（密钥已隐藏）与功能开关', '插件与工具清单、近 14 天模型用量', '数据库各表的行数与完整性检查', '日志末尾（密钥与用户名已隐藏）', '上次异常退出时的现场记录（如果有）']
const EXCLUDED = ['对话内容与附件', '记忆内容', '工作区里的文件', 'API 密钥与访问令牌']

export default defineComponent({
  name: 'MateSettingsUsage',
  setup() {
    const days = ref<number>(7)
    const loading = ref(false)
    const error = ref('')
    const summary = ref<UsageSummary | null>(null)
    let latest = 0 // a slower, older answer must not overwrite the newer one

    const load = async () => {
      const mine = ++latest
      loading.value = true
      error.value = ''
      try {
        const res = await wailsCall('GetUsageSummary', days.value)
        if (mine !== latest) return
        if (res?.success === false || !res?.totals) {
          summary.value = null
          error.value = String(res?.error || '读取用量失败')
        } else {
          summary.value = res as unknown as UsageSummary
        }
      } catch (e) {
        if (mine !== latest) return
        summary.value = null
        error.value = e instanceof Error ? e.message : String(e)
      } finally {
        if (mine === latest) loading.value = false
      }
    }
    onMounted(load)

    const pick = (n: number) => {
      if (days.value === n) return
      days.value = n
      void load()
    }

    const bars = computed(() => dayBars(summary.value?.by_day ?? []))
    const empty = computed(() => !summary.value || summary.value.totals.calls === 0)
    // One day makes a chart pointless; the numbers say it.
    const showChart = computed(() => bars.value.length > 1 && !empty.value)

    const busy = ref(false)
    const diagError = ref('')
    const pack = ref<DiagnosticsExport | null>(null)

    const make = async () => {
      busy.value = true
      diagError.value = ''
      pack.value = null
      try {
        const res = await wailsCallWithTimeout('ExportDiagnostics', 45000)
        if (res?.success === false || !res?.url) diagError.value = String(res?.error || '生成诊断包失败')
        else pack.value = res as unknown as DiagnosticsExport
      } catch (e) {
        diagError.value = e instanceof Error ? e.message : String(e)
      } finally {
        busy.value = false
      }
    }

    const copyPath = async () => {
      if (!pack.value) return
      if (await copyToClipboard(pack.value.path)) notify.success('已复制文件路径')
      else notify.error('无法写入剪贴板，请手动选中路径复制')
    }

    const tile = (label: string, value: string, note?: string) => (
      <div class="mt-tile"><span>{label}</span><strong>{value}</strong>{note && <small>{note}</small>}</div>
    )

    return () => {
      const s = summary.value
      return (
        <>
          <SetCard title="模型用量" hint="按服务商返回的 Token 统计，看哪个模型用得多、缓存有没有起作用。数据只保存在这台电脑上。">{{
            aside: () => (
              <>
                <div class="mt-seg" role="radiogroup" aria-label="统计区间">
                  {USAGE_RANGES.map(r => (
                    <button key={r.days} type="button" role="radio" aria-checked={days.value === r.days} class={days.value === r.days && 'on'} onClick={() => pick(r.days)}>{r.label}</button>
                  ))}
                </div>
                <button type="button" class="mt-icon-btn" disabled={loading.value} title="刷新" aria-label="刷新用量" onClick={() => { void load() }}>
                  <RefreshCw size={15} class={loading.value && 'mt-spin'} />
                </button>
              </>
            ),
            default: () => (
              <>
                {error.value && <SetNote tone="err">{error.value}</SetNote>}
                {!error.value && loading.value && !s && <div class="mt-set-loading"><LoaderCircle class="mt-spin" size={16} />正在读取用量…</div>}
                {s && empty.value && (
                  <div class="mt-set-empty">
                    <BarChart3 size={22} />
                    <strong>{rangeLabel(days.value)}还没有模型调用记录</strong>
                    <span>发起一次对话后，这里会出现调用次数和 Token 用量。</span>
                  </div>
                )}
                {s && !empty.value && (
                  <>
                    <div class="mt-tiles">
                      {tile('调用次数', formatTokens(s.totals.calls))}
                      {tile('输入 Token', formatTokens(s.totals.prompt_tokens))}
                      {tile('缓存命中', formatPercent(s.totals.cache_hit_rate, s.totals.prompt_tokens > 0), s.totals.prompt_tokens > 0 ? `${formatTokens(s.totals.cached_tokens)} 命中` : undefined)}
                      {tile('输出 Token', formatTokens(s.totals.completion_tokens))}
                      {tile('其中推理', formatTokens(s.totals.reasoning_tokens), '含在输出内')}
                    </div>
                    <p class="mt-set-sub">{cacheHint(s.totals.prompt_tokens, s.totals.cached_tokens)}</p>
                    {showChart.value && (
                      <div class="mt-bars" role="img" aria-label={`${rangeLabel(days.value)}每天的 Token 用量`}>
                        {bars.value.map(b => (
                          <div class="mt-bar" key={b.date} title={`${b.date}：${formatTokens(b.total)} Token，${b.calls} 次调用`}>
                            <span class="mt-bar-track"><span class="mt-bar-fill" style={{ height: `${Math.round(b.height * 100)}%` }} /></span>
                            <em>{b.label}</em>
                          </div>
                        ))}
                      </div>
                    )}
                    <div class="mt-table-wrap">
                      <table class="mt-table">
                        <thead><tr><th>模型</th><th>调用</th><th>输入</th><th>缓存命中</th><th>输出</th><th>合计</th></tr></thead>
                        <tbody>
                          {s.by_model.map(m => (
                            <tr key={m.model}>
                              <td title={m.model}>{m.model || '未命名模型'}</td>
                              <td>{formatTokens(m.calls)}</td>
                              <td>{formatTokens(m.prompt_tokens)}</td>
                              <td>{formatPercent(m.cache_hit_rate, m.prompt_tokens > 0)}</td>
                              <td>{formatTokens(m.completion_tokens)}</td>
                              <td>{formatTokens(m.total_tokens)}</td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  </>
                )}
                <p class="mt-set-foot">调用次数包含记忆整理等后台调用；没有返回用量的模型服务按 0 统计。「合计」是输入加输出，推理 Token 已含在输出里。</p>
              </>
            ),
          }}</SetCard>

          <SetCard title="诊断包" hint="打不开、模型连不上、结果不对时，生成一个压缩包发给维护人员，比描述现象更快定位问题。">
            <div class="mt-set-actions">
              <button type="button" class="mt-btn primary" disabled={busy.value} onClick={() => { void make() }}>
                {busy.value ? <><LoaderCircle class="mt-spin" size={13} />正在生成…</> : <><LifeBuoy size={13} />生成诊断包</>}
              </button>
              <span class="mt-set-sub inline">通常几秒钟，最多保留最近 3 个。</span>
            </div>
            {diagError.value && <SetNote tone="err">{diagError.value}</SetNote>}
            {pack.value && (
              <div class="mt-pack" role="status">
                <div class="mt-pack-head"><Check size={15} /><strong>{pack.value.name}</strong><span>{formatBytes(pack.value.size)}</span></div>
                <div class="mt-pack-actions">
                  <a class="mt-btn primary" href={pack.value.url} download={pack.value.name}><Download size={13} />下载诊断包</a>
                  <button type="button" class="mt-btn" onClick={() => { void copyPath() }}><Copy size={13} />复制文件路径</button>
                </div>
                <code class="mt-pack-path" title={pack.value.path}>{pack.value.path}</code>
              </div>
            )}
            <div class="mt-scope">
              <div><b>包含</b><ul>{INCLUDED.map(t => <li key={t}>{t}</li>)}</ul></div>
              <div><b>不含</b><ul>{EXCLUDED.map(t => <li key={t}>{t}</li>)}</ul></div>
            </div>
          </SetCard>
        </>
      )
    }
  },
})
