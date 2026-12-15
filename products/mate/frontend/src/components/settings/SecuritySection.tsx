// 安全中心: whether the assistant asks before it changes files or runs commands, the protections that hold in every
// setting, and the record of what it did. The choice is the same one the input box offers; it takes effect at once.
import { defineComponent, ref } from 'vue'
import { permissionById, product, type Permission } from '../../product'
import { usePermission } from '../../state/usePermission'
import RiskDialog from '../RiskDialog'
import AuditList from './AuditList'
import PatternRules from './PatternRules'
import SurfacePolicySection from './SurfacePolicySection'
import { SetCard, SetNote } from './atoms'

// Each line says what the code does (governance/invoke_policy.go), nothing more.
const ALWAYS = [
  '被固定的安全规则禁止的操作，无论选哪一档都不会执行。',
  '批准之后，如果操作的内容被改动过，会被拦下，不会执行。',
  '要动工作文件夹以外的位置、或风险特别高的操作，即使你点过“本会话总是允许”，也会再问你一次。',
  '执行过的、被拦下的、问过你的操作，都会记在下面的“操作记录”里。',
]

export default defineComponent({
  name: 'MateSettingsSecurity',
  setup() {
    const perm = usePermission()
    const riskOpen = ref(false)

    // "Don't ask any more" takes a second look; the other two take effect at once (same as the input box).
    const pick = (p: Permission) => {
      if (p.id === perm.control.value) return
      if (p.id === 'open') riskOpen.value = true
      else void perm.change(p.id)
    }
    const allowOpen = () => { riskOpen.value = false; void perm.change('open') }

    return () => (
      <>
        <SetCard title="操作确认方式" hint="AI 要改文件、删文件、执行命令前，要不要先问你。选好立即生效，输入框下方也能改。">
          <div class="mt-opts" role="radiogroup" aria-label="操作确认方式">
            {product.permissions.map(p => {
              const on = perm.control.value === p.id
              return (
                <button key={p.id} type="button" role="radio" aria-checked={on} class={['mt-opt', on && 'on']} disabled={perm.saving.value} onClick={() => pick(p)}>
                  <span class="mt-opt-dot" aria-hidden="true" />
                  <span class="mt-opt-text"><b>{p.label}</b><small>{p.hint}</small></span>
                </button>
              )
            })}
          </div>
          {perm.control.value === 'open' && (
            <SetNote tone="warn">
              现在是“{permissionById('open').label}”：修改、删除文件和执行命令都会直接进行。请确认重要文件有备份，随时可以改回上面另外两档。
            </SetNote>
          )}
        </SetCard>

        <SetCard title="始终有效的保护">
          <ul class="mt-set-list">{ALWAYS.map(t => <li key={t}>{t}</li>)}</ul>
        </SetCard>

        <SurfacePolicySection />

        <PatternRules />

        <AuditList />

        <RiskDialog open={riskOpen.value} onConfirm={allowOpen} onCancel={() => { riskOpen.value = false }} />
      </>
    )
  },
})
