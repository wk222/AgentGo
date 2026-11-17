// "要不要逐次问我": the engine's control mode (strict / balanced / open), shown in the composer.
// It is a global engine setting, applied to the next tool call straight away.
import { ref } from 'vue'
import { wailsCall } from '@agentgo/shared/wails'
import { notify } from '@agentgo/shared/ui/notify'
import { permissionById, product } from '../product'

type Control = 'strict' | 'balanced' | 'open'

const control = ref<Control>(product.defaults.permission as Control)
const saving = ref(false)

const known = (v: unknown): v is Control => v === 'strict' || v === 'balanced' || v === 'open'

async function load() {
  try {
    const r = await wailsCall('GetGovernancePolicy')
    if (known(r?.control_mode)) control.value = r.control_mode
  } catch {
    // Browser preview or engine not ready: keep the default shown.
  }
}

async function change(id: Control) {
  if (saving.value || id === control.value) return
  const before = control.value
  saving.value = true
  control.value = id
  try {
    const r = await wailsCall('SetGovernanceControlMode', id)
    if (r?.success === false) throw new Error(String(r.error || '保存失败'))
    if (known(r?.control_mode)) control.value = r.control_mode
    notify.success(`已切换为「${permissionById(id).label}」，对之后的操作立即生效`)
  } catch (e) {
    control.value = before
    notify.error(`切换失败：${(e as Error)?.message || e}`)
  } finally {
    saving.value = false
  }
}

export function usePermission() {
  return { control, saving, load, change }
}
