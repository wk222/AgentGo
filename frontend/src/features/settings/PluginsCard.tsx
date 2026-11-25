import { computed, defineComponent, onMounted, ref } from 'vue'
import { RefreshCw } from 'lucide-vue-next'
import { wailsCall } from '../../shared/wails'
import { notify } from '../../shared/ui/notify'
import type { PluginEdgeItem as PluginEdge, PluginStatusItem as PluginNode } from '../../shared/ipc/contract'

// 设置 / 插件：这台机器实际在跑什么。
//
// 三件事在这个卡片里，缺一个都会让人猜：
//   1. 每个插件的状态与依赖——为什么某个插件没起来，答案在"缺少"那一列；
//   2. 清单从哪个文件来——同一份二进制在不同机器上跑的插件可能不同；
//   3. 清单里写了但这一版没有的名字——从别处拷来的清单会这样，不说就等于"它什么都没做"。
//
// 只读。禁用请写 plugins.json（agentgo-cli plugins --init 生成一份再改），因为一个插件的
// 关闭往往连带它的依赖一起停，做成开关会让人以为"关一个就好"。

const STATE_LABELS: Record<string, { name: string; tone: string; hint: string }> = {
  running: { name: '运行中', tone: 'ok', hint: '' },
  pending: { name: '未启动', tone: 'idle', hint: '等待启动，或被配置关闭' },
  disabled: { name: '已关闭', tone: 'idle', hint: '在清单里设为 disabled' },
  stopped: { name: '已停止', tone: 'idle', hint: '手动停止后需要重新加载' },
  skipped: { name: '已跳过', tone: 'warn', hint: '依赖的服务不可用' },
  failed: { name: '失败', tone: 'bad', hint: '' },
}

export default defineComponent({
  name: 'PluginsCard',
  setup() {
    const loading = ref(false)
    const error = ref('')
    const nodes = ref<PluginNode[]>([])
    const edges = ref<PluginEdge[]>([])
    const manifestPath = ref('')
    const manifestError = ref('')
    const manifestNames = ref<string[]>([])
    const missing = ref<string[]>([])
    const expanded = ref(false)

    const load = async () => {
      loading.value = true
      error.value = ''
      try {
        const r = await wailsCall('PluginDump')
        if (r?.success === false) throw new Error(String(r.error || '读取插件树失败'))
        nodes.value = Array.isArray(r?.nodes) ? r.nodes : []
        edges.value = Array.isArray(r?.edges) ? r.edges : []
        manifestPath.value = String(r?.manifest_path || '')
        manifestError.value = String(r?.manifest_error || '')
        manifestNames.value = Array.isArray(r?.manifest_names) ? r.manifest_names : []
        missing.value = Array.isArray(r?.manifest_missing) ? r.manifest_missing : []
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
      } finally {
        loading.value = false
      }
    }
    onMounted(load)

    const counts = computed(() => {
      const out = { running: 0, broken: 0, off: 0 }
      for (const n of nodes.value) {
        if (n.state === 'running') out.running++
        else if (n.state === 'failed' || n.state === 'skipped') out.broken++
        else out.off++
      }
      return out
    })

    // An unmet need is the usual reason a plugin is skipped, so it is its own list rather than
    // something the reader has to derive by matching two columns.
    const unresolved = computed(() => edges.value.filter(e => !e.resolved))

    const sorted = computed(() =>
      [...nodes.value].sort((a, b) => {
        // Broken first: if something is wrong, that is what the card should show first.
        const rank = (n: PluginNode) =>
          n.state === 'failed' ? 0 : n.state === 'skipped' ? 1 : n.state === 'running' ? 2 : 3
        const d = rank(a) - rank(b)
        return d !== 0 ? d : a.name.localeCompare(b.name)
      }),
    )

    const copyPath = async () => {
      if (!manifestPath.value) return
      try {
        await navigator.clipboard.writeText(manifestPath.value)
        notify.success('清单路径已复制')
      } catch {
        notify.error('复制失败')
      }
    }

    return () => (
      <section class="settings-surface">
        <div class="settings-surface-heading">
          <div>
            <h3>插件</h3>
            <p>
              这台机器正在跑的插件。{counts.value.running} 个运行中
              {counts.value.broken > 0 && `，${counts.value.broken} 个有问题`}
              {counts.value.off > 0 && `，${counts.value.off} 个未启动`}。
            </p>
          </div>
          <button class="settings-icon-button" disabled={loading.value} aria-label="重新读取" onClick={load}>
            <RefreshCw size={15} class={loading.value ? 'settings-spin' : ''} />
          </button>
        </div>

        {error.value && <div class="settings-feedback error" role="status">{error.value}</div>}

        <div class="plugin-manifest">
          {manifestError.value ? (
            <div class="plugin-manifest-line bad">
              清单读取失败，正在使用内置列表：{manifestError.value}
            </div>
          ) : manifestNames.value.length > 0 ? (
            <div class="plugin-manifest-line">
              清单：<code>{manifestPath.value}</code>
              <span class="plugin-manifest-count">（{manifestNames.value.length} 项）</span>
              <button class="settings-secondary" onClick={copyPath}>复制路径</button>
            </div>
          ) : (
            <div class="plugin-manifest-line">
              没有清单文件，使用内置列表。运行 <code>agentgo-cli plugins --init</code> 生成一份再改。
            </div>
          )}
        </div>

        {missing.value.length > 0 && (
          <div class="plugin-manifest-line warn">
            清单里有、这一版没有的插件：{missing.value.map(n => <code key={n}>{n}</code>)}
            <div class="plugin-manifest-hint">
              从别处拷来的清单会这样。这些条目不会做任何事，留着是为了那份清单还能拿回去用。
            </div>
          </div>
        )}

        {unresolved.value.length > 0 && (
          <div class="plugin-manifest-line warn">
            未满足的依赖：
            {unresolved.value.map(e => (
              <div key={e.from + e.service}>
                <code>{e.from}</code> 需要 <code>{e.service}</code>
                {e.to ? `（提供者 ${e.to}）` : '（没有插件提供）'}
              </div>
            ))}
          </div>
        )}

        <div class="plugin-list">
          {sorted.value.map(n => {
            const info = STATE_LABELS[n.state] || { name: n.state, tone: 'idle', hint: '' }
            return (
              <div key={n.name} class={['plugin-row', 'tone-' + info.tone]}>
                <div class="plugin-row-text">
                  <strong>
                    {n.name}
                    {n.protected && <span class="plugin-tag">核心</span>}
                  </strong>
                  {n.error && <small class="plugin-row-error">{n.error}</small>}
                  {!n.error && info.hint && <small>{info.hint}</small>}
                  {expanded.value && (n.inject?.length ?? 0) > 0 && (
                    <small class="plugin-row-deps">
                      需要：{n.inject!.map(s => <code key={s}>{s}</code>)}
                    </small>
                  )}
                  {expanded.value && (n.missing?.length ?? 0) > 0 && (
                    <small class="plugin-row-missing">
                      缺少：{n.missing!.map(s => <code key={s}>{s}</code>)}
                    </small>
                  )}
                </div>
                <span class={['plugin-state', 'tone-' + info.tone]}>{info.name}</span>
              </div>
            )
          })}
        </div>

        <div class="plugin-actions">
          <button class="settings-secondary" onClick={() => (expanded.value = !expanded.value)}>
            {expanded.value ? '收起依赖' : '看依赖'}
          </button>
        </div>

        <p class="plugin-note">
          插件的开关写在清单文件里，不在这里点：关掉一个插件常常连带它的依赖一起停，
          做成开关会让人以为"只关了一个"。核心插件不可关闭。
        </p>
      </section>
    )
  },
})
