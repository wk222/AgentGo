import { computed, defineComponent, onMounted, ref } from 'vue'
import { RefreshCw, ShieldCheck, ShieldAlert } from 'lucide-vue-next'
import { wailsCall } from '../../shared/wails'
import type { PolicyAttestation } from '../../shared/ipc/types'

// 设置 / 协作方式：策略自证。
//
// 档位是一份“声明”（balanced 说改文件要问），运行时策略是“实际生效”的（风险表、
// 插件声明、always-approve 名单合并之后）。两者会漂移：工具被改名、名单不再匹配、
// 声明被别的东西盖过。漂移里真正危险的是“声明要拦、实际没拦”——那是静默放开。
//
// 默认只显示一行结论；有漂移时才展开细节，避免把设置页变成日志。

interface RowProps {
  label: string
  values?: string[]
  tone: 'bad' | 'info' | 'plain'
}

const AttestRow = ({ label, values, tone }: RowProps) =>
  values && values.length > 0 ? (
    <div class={['policy-attest-row', tone]}>
      <span class="policy-attest-label">{label}</span>
      <span class="policy-attest-values">{values.map(v => <code key={v}>{v}</code>)}</span>
    </div>
  ) : null

export default defineComponent({
  name: 'PolicyAttestationCard',
  setup() {
    const loading = ref(false)
    const error = ref('')
    const att = ref<PolicyAttestation | null>(null)
    const expanded = ref(false)

    const load = async () => {
      loading.value = true
      error.value = ''
      try {
        const r = await wailsCall('GetGovernancePolicy')
        if (r?.success === false) throw new Error(String(r.error || '读取策略失败'))
        att.value = (r?.attestation as PolicyAttestation) || null
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
      } finally {
        loading.value = false
      }
    }
    onMounted(load)

    const missing = computed(() => {
      const a = att.value
      if (!a) return 0
      return (a.missing_approval?.length ?? 0) + (a.missing_block?.length ?? 0)
    })
    const extra = computed(() => (att.value?.extra_approval?.length ?? 0) + (att.value?.extra_block?.length ?? 0))
    const ok = computed(() => att.value !== null && missing.value === 0)

    const summary = computed(() => {
      const a = att.value
      if (!a) return '未读取'
      if (missing.value > 0) {
        return `发现 ${missing.value} 处该拦没拦：档位声明要拦下的工具，当前策略没有拦`
      }
      if (extra.value > 0) {
        return `与「${a.mode}」档一致；另有 ${extra.value} 项按风险表额外要求确认，属正常`
      }
      return `与「${a.mode}」档完全一致`
    })

    return () => {
      const a = att.value
      const showDetail = missing.value > 0 || extra.value > 0
      return (
        <section class="settings-surface">
          <div class="settings-surface-heading">
            <div>
              <h3>策略自证</h3>
              <p>把当前档位的“声明”和运行时“实际生效”的策略做双向比差集。出现“该拦没拦”时说明有工具被静默放开，值得查一次。</p>
            </div>
            <button class="settings-icon-button" disabled={loading.value} aria-label="重新检查策略" onClick={load}>
              <RefreshCw size={15} class={loading.value ? 'settings-spin' : ''} />
            </button>
          </div>

          {error.value && <div class="settings-feedback error" role="status">{error.value}</div>}

          {a && (
            <div class={['policy-attest-summary', ok.value ? 'ok' : 'warn']}>
              <span class="policy-attest-icon">{ok.value ? <ShieldCheck size={16} /> : <ShieldAlert size={16} />}</span>
              <span>{summary.value}</span>
              {showDetail && (
                <button class="settings-secondary" onClick={() => (expanded.value = !expanded.value)}>
                  {expanded.value ? '收起' : '看细节'}
                </button>
              )}
            </div>
          )}

          {a && expanded.value && (
            <div class="policy-attest-detail">
              <AttestRow label="该拦没拦（审批）" values={a.missing_approval} tone="bad" />
              <AttestRow label="该拦没拦（禁用）" values={a.missing_block} tone="bad" />
              <AttestRow label="额外要求确认" values={a.extra_approval} tone="info" />
              <AttestRow label="额外禁用" values={a.extra_block} tone="info" />
              <AttestRow label="档位声明要审批" values={a.intent_approval} tone="plain" />
              <AttestRow label="实际会审批" values={a.actual_approval} tone="plain" />
              {a.notes && a.notes.length > 0 && <p class="policy-attest-note">{a.notes.join('；')}</p>}
            </div>
          )}
        </section>
      )
    }
  },
})
