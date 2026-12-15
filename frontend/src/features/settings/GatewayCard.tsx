import { defineComponent, onMounted, ref } from 'vue'
import { LoaderCircle, RefreshCw } from 'lucide-vue-next'
import { wailsCall } from '../../shared/wails'
import { notify } from '../../shared/ui/notify'
import {
  GATEWAY_ENABLE_HINT, gatewayHeadline, inventoryChips, normalizeGateway, type GatewayView,
} from './gatewayModel'
import './gateway-card.css'

// 设置 / 网关与能力清单：外部程序能不能连进来、AgentGo 对外说自己有什么。
//
// 开关不在这里：网关由环境变量决定，界面里点一下改不了一个已经启动的监听地址，
// 做成开关会是假的。这里只如实显示现状，并告诉你怎么开。
export default defineComponent({
  name: 'GatewayCard',
  setup() {
    const view = ref<GatewayView>(normalizeGateway(null))
    const counts = ref<Record<string, number>>({})
    const loading = ref(true)
    const error = ref('')

    const load = async () => {
      loading.value = true
      error.value = ''
      // 两项分开取：清单失败不该让网关状态也看不见。
      const problems: string[] = []
      try {
        view.value = normalizeGateway(await wailsCall('GetGatewayStatus'))
      } catch (e) {
        problems.push('网关：' + (e instanceof Error ? e.message : String(e)))
      }
      try {
        const r = await wailsCall('GetCapabilityInventory', 'json', false)
        if (r?.success === false) throw new Error(String(r.error || '读取失败'))
        counts.value = (r?.counts as Record<string, number> | undefined) || {}
      } catch (e) {
        problems.push('能力清单：' + (e instanceof Error ? e.message : String(e)))
      }
      error.value = problems.join('；')
      loading.value = false
    }
    onMounted(() => { void load() })

    const copy = async (text: string) => {
      try {
        await navigator.clipboard.writeText(text)
        notify.success('已复制')
      } catch {
        notify.error('复制失败')
      }
    }

    return () => (
      <section class="settings-surface gateway-card">
        <div class="settings-surface-heading">
          <div>
            <h3>网关与能力清单</h3>
            <p>{gatewayHeadline(view.value)}</p>
          </div>
          <button type="button" class="settings-icon-button" aria-label="刷新" disabled={loading.value} onClick={() => void load()}>
            {loading.value ? <LoaderCircle size={15} class="settings-spin" /> : <RefreshCw size={15} />}
          </button>
        </div>

        {error.value && <div class="settings-feedback error" role="status">读取不完整：{error.value}</div>}

        {!view.value.enabled && <p class="gateway-hint">{GATEWAY_ENABLE_HINT}</p>}
        {view.value.enabled && !view.value.loopbackOnly && (
          <p class="gateway-warn">监听地址不是本机回环。除非你有意让其他机器访问，建议改回 127.0.0.1。</p>
        )}

        {view.value.enabled && (
          <div class="gateway-endpoints">
            {view.value.endpoints.map(e => (
              <div key={e.url} class="gateway-endpoint">
                <span class="gateway-endpoint-label">{e.label || '接口'}</span>
                <code class="gateway-endpoint-path" title={e.url}>{e.path}</code>
                <button type="button" class="settings-secondary" onClick={() => void copy(e.url)}>复制</button>
              </div>
            ))}
          </div>
        )}

        <div class="gateway-inventory">
          <div class="gateway-inventory-title">能力清单（对外描述有什么，不授予权限）</div>
          <div class="gateway-chips">
            {inventoryChips(counts.value).map(c => (
              <span key={c.kind} class={['gateway-chip', c.count === 0 ? 'zero' : '']}>
                {c.label}<b>{c.count}</b>
              </span>
            ))}
          </div>
        </div>
      </section>
    )
  },
})
