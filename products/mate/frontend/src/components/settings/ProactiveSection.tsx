// 主动搭档: background observation, World State & User Model discovery, sandbox prepare,
// bounded autonomy, tray residency, quiet hours and away IM relay.
import { computed, defineComponent, onMounted, ref } from 'vue'
import { Check, LoaderCircle } from 'lucide-vue-next'
import { notify } from '@agentgo/shared/ui/notify'
import { wailsCall } from '@agentgo/shared/wails'
import type { NotifyPrefs, ProactiveSettings } from '@agentgo/shared/ipc/types'
import { useProactive } from '@agentgo/stores/useProactive'
import { formatPrivacyList, parsePrivacyList } from '../../models/proactiveModel'
import { SetCard, SetNote, SetRow } from './atoms'

const STAGE_OPTIONS = [
  { value: 'record', label: '仅安静记录（不主动展示）' },
  { value: 'digest', label: '轻量摘要（只汇总结果）' },
  { value: 'inbox', label: '主动提醒页（推荐：不打扰，集中拍板）' },
  { value: 'notify', label: '高优通知（重要变化优先提醒）' },
  { value: 'prepare', label: '提前做好草稿（隔离沙盒先跑好等你合并）' },
]

function renderSwitch(on: boolean, label: string, disabled: boolean, toggle: () => void) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={on}
      aria-label={label}
      disabled={disabled}
      class={['mt-switch', on && 'on']}
      onClick={toggle}
    >
      <span />
    </button>
  )
}

export default defineComponent({
  name: 'MateSettingsProactive',
  setup() {
    const proactiveStore = useProactive()
    const loading = ref(true)
    const saving = ref(false)
    const imRunning = ref<string[]>([])
    const imLastSession = ref('')

    const form = ref<ProactiveSettings>({
      enabled: false,
      llm_enabled: false,
      max_stage: 'inbox',
      open_loops_enabled: true,
      workspace_signals: true,
      prepare_enabled: true,
      screen_observer_enabled: false,
      screen_ocr_enabled: false,
      state_discovery_enabled: true,
      autonomous_enabled: false,
      max_autonomous_per_day: 5,
      privacy_blocklist: ['1password', 'bitwarden', 'keepass', 'inprivate', 'incognito', '无痕', '密码', '登录', '网银'],
      away_minutes: 10,
      im_relay_enabled: false,
      im_target_session: '',
      tray_resident: false,
    })
    const privacyText = ref('')
    const prefs = ref<NotifyPrefs>({ quiet_start: '', quiet_end: '', note: '' })
    const baseline = ref('')

    const snapshot = () => JSON.stringify({
      ...form.value,
      privacyText: privacyText.value,
      quiet_start: prefs.value.quiet_start || '',
      quiet_end: prefs.value.quiet_end || '',
      note: prefs.value.note || '',
    })

    const dirty = computed(() => !loading.value && snapshot() !== baseline.value)

    const load = async () => {
      try {
        const res = await wailsCall('GetProactiveSettings')
        if (res?.settings) {
          form.value = { ...form.value, ...res.settings }
          privacyText.value = formatPrivacyList(res.settings.privacy_blocklist)
        }
        if (res?.notify_prefs) prefs.value = { ...res.notify_prefs }
        imRunning.value = Array.isArray(res?.im_running) ? res.im_running : []
        imLastSession.value = res?.im_last_session || ''
        baseline.value = snapshot()
      } catch (e: any) {
        notify.error(`读取主动搭档设置失败：${e?.message || e}`)
      } finally {
        loading.value = false
      }
    }

    onMounted(() => { void load() })

    const save = async () => {
      if (saving.value) return
      saving.value = true
      try {
        const payload = JSON.stringify({
          ...form.value,
          away_minutes: Math.max(1, Number(form.value.away_minutes) || 10),
          max_autonomous_per_day: Math.min(50, Math.max(1, Number(form.value.max_autonomous_per_day) || 5)),
          privacy_blocklist: parsePrivacyList(privacyText.value),
          quiet_start: (prefs.value.quiet_start || '').trim(),
          quiet_end: (prefs.value.quiet_end || '').trim(),
          note: (prefs.value.note || '').trim(),
        })
        const res = await wailsCall('SaveProactiveSettings', payload)
        if (res?.success === false) {
          notify.error(res.error || '保存失败')
          return
        }
        if (res?.settings) {
          form.value = { ...form.value, ...res.settings }
          privacyText.value = formatPrivacyList(res.settings.privacy_blocklist)
        }
        if (res?.notify_prefs) prefs.value = { ...res.notify_prefs }
        baseline.value = snapshot()
        void proactiveStore.refresh()
        notify.success('主动搭档设置已保存')
      } catch (e: any) {
        notify.error(`保存失败：${e?.message || e}`)
      } finally {
        saving.value = false
      }
    }

    return () => (
      <>
        <SetCard
          title="基本模式"
          hint="开启后，搭档会在后台整理未完待办、状态变化和有价值的建议，全部先经效用门槛过滤。"
        >
          {{
            aside: () => (
              <div class="mt-set-actions">
                {dirty.value && <span class="mt-unsaved">有未保存的改动</span>}
                <button type="button" class="mt-btn primary" disabled={loading.value || saving.value} onClick={() => void save()}>
                  {saving.value ? <LoaderCircle size={13} class="mt-spin" /> : <Check size={13} />}
                  {saving.value ? '保存中' : '保存设置'}
                </button>
              </div>
            ),
            default: () => (
              <>
                <SetRow label="启用主动提醒" hint="识别对话纠偏、未完承诺与后台信号，把高价值事项放进「主动提醒」页。">
                  {renderSwitch(form.value.enabled, '启用主动提醒', loading.value, () => {
                    form.value.enabled = !form.value.enabled
                  })}
                </SetRow>

                <SetRow label="最多主动到哪一步" hint="决定搭档发现事项后可以展示、提醒还是先在沙盒做好草稿。">
                  <select
                    class="mt-pro-select"
                    aria-label="最多主动到哪一步"
                    disabled={loading.value}
                    value={form.value.max_stage}
                    onChange={(e: Event) => { form.value.max_stage = (e.target as HTMLSelectElement).value }}
                  >
                    {STAGE_OPTIONS.map(o => <option key={o.value} value={o.value}>{o.label}</option>)}
                  </select>
                </SetRow>

                <SetRow label="AI 深度观察与任务发现" hint="按冷却预算调用模型推断潜在任务并更新搭档画像，状态无明显变化时不消耗额度。">
                  {renderSwitch(form.value.llm_enabled, 'AI 深度观察与任务发现', loading.value, () => {
                    form.value.llm_enabled = !form.value.llm_enabled
                  })}
                </SetRow>
              </>
            ),
          }}
        </SetCard>

        <SetCard
          title="感知与隐私护栏"
          hint="控制搭档参考哪些上下文，以及遇到哪些窗口标题时自动跳过。"
        >
          <SetRow label="自动整理对话中的未完待办" hint="把“明天提醒我 / 稍后核对”等口头约定同步进待跟进列表。">
            {renderSwitch(form.value.open_loops_enabled, '自动整理对话中的未完待办', loading.value, () => {
              form.value.open_loops_enabled = !form.value.open_loops_enabled
            })}
          </SetRow>

          <SetRow label="留意工作文件夹变化" hint="观察工作区新增文档、改动堆积与 git 状态异常。">
            {renderSwitch(form.value.workspace_signals, '留意工作文件夹变化', loading.value, () => {
              form.value.workspace_signals = !form.value.workspace_signals
            })}
          </SetRow>

          <SetRow label="状态驱动任务发现" hint="当世界状态与用户画像出现新变化时主动推导出待办，不只等提问。">
            {renderSwitch(Boolean(form.value.state_discovery_enabled), '状态驱动任务发现', loading.value, () => {
              form.value.state_discovery_enabled = !form.value.state_discovery_enabled
            })}
          </SetRow>

          <SetRow label="感知当前活跃窗口（桌面焦点）" hint="低开销读取当前切窗与空闲时长，全屏专注或匹配隐私词时自动避开。">
            {renderSwitch(Boolean(form.value.screen_observer_enabled), '感知当前活跃窗口', loading.value, () => {
              const next = !form.value.screen_observer_enabled
              form.value.screen_observer_enabled = next
              if (!next) form.value.screen_ocr_enabled = false
            })}
          </SetRow>

          <SetRow label="画面变化时识别屏幕文字（OCR）" hint="仅在开启窗口感知后可用；画面变化且间隔 ≥60 秒时用视觉模型读取报错上下文。">
            {renderSwitch(Boolean(form.value.screen_ocr_enabled), '画面变化时识别屏幕文字', loading.value || !form.value.screen_observer_enabled, () => {
              form.value.screen_ocr_enabled = !form.value.screen_ocr_enabled
            })}
          </SetRow>

          <label class="mt-field">
            <span>隐私窗口屏蔽词（逗号分隔，命中则跳过感知与截图）</span>
            <input
              value={privacyText.value}
              placeholder="1password, bitwarden, incognito, 无痕, 密码, 网银"
              onInput={(e: Event) => { privacyText.value = (e.target as HTMLInputElement).value }}
            />
          </label>
        </SetCard>

        <SetCard
          title="草稿预做与自主执行"
          hint="高置信且可逆的事项可以先在隔离区完成，随时一键撤销。"
        >
          <SetRow label="隔离沙盒预做草稿" hint="对规则补丁或可逆修改先在 CoW 分叉里做好预览，等你点头再合并。">
            {renderSwitch(form.value.prepare_enabled, '隔离沙盒预做草稿', loading.value, () => {
              form.value.prepare_enabled = !form.value.prepare_enabled
            })}
          </SetRow>

          <SetRow label="允许低风险事项自主完成" hint="把握度 ≥0.85 且可逆时无需审批在后台做好，结果和撤销按钮放进主动提醒页。">
            {renderSwitch(Boolean(form.value.autonomous_enabled), '允许低风险事项自主完成', loading.value, () => {
              form.value.autonomous_enabled = !form.value.autonomous_enabled
            })}
          </SetRow>

          {form.value.autonomous_enabled && (
            <SetNote tone="warn">
              自主执行受「每日上限」与「可逆检查」保护；所有已完成操作都会展示在「主动提醒 → 已自主完成」里供随时撤销。
            </SetNote>
          )}

          <div class="mt-pro-fields">
            <label class="mt-field">
              <span>每日自主执行上限（次）</span>
              <input
                type="number"
                min={1}
                max={50}
                value={form.value.max_autonomous_per_day ?? 5}
                onInput={(e: Event) => { form.value.max_autonomous_per_day = Number((e.target as HTMLInputElement).value) || 5 }}
              />
            </label>
            <label class="mt-field">
              <span>判定离开电脑（分钟无操作）</span>
              <input
                type="number"
                min={1}
                max={240}
                value={form.value.away_minutes}
                onInput={(e: Event) => { form.value.away_minutes = Number((e.target as HTMLInputElement).value) || 10 }}
              />
            </label>
          </div>
        </SetCard>

        <SetCard
          title="后台常驻与离座手机提醒"
          hint="离开工位时让重要确认转发到你的聊天软件，回到电脑前继续处理。"
        >
          <SetRow label="关闭窗口时最小化到系统托盘" hint="保持定时任务、文件触发和手机转发在后台继续工作；右键托盘可彻底退出。">
            {renderSwitch(form.value.tray_resident, '关闭窗口时最小化到系统托盘', loading.value, () => {
              form.value.tray_resident = !form.value.tray_resident
            })}
          </SetRow>

          <SetRow label="离座时把重要审批转发到手机 IM" hint="仅在离开电脑超过设定分钟且不在免打扰时段时推送。">
            {renderSwitch(form.value.im_relay_enabled, '离座时转发手机 IM', loading.value, () => {
              form.value.im_relay_enabled = !form.value.im_relay_enabled
            })}
          </SetRow>

          <div class="mt-pro-fields">
            <label class="mt-field">
              <span>免打扰开始（24 小时制）</span>
              <input
                value={prefs.value.quiet_start || ''}
                placeholder="例如 23:00"
                onInput={(e: Event) => { prefs.value.quiet_start = (e.target as HTMLInputElement).value }}
              />
            </label>
            <label class="mt-field">
              <span>免打扰结束</span>
              <input
                value={prefs.value.quiet_end || ''}
                placeholder="例如 07:30"
                onInput={(e: Event) => { prefs.value.quiet_end = (e.target as HTMLInputElement).value }}
              />
            </label>
          </div>

          <div class="mt-pro-fields">
            <label class="mt-field">
              <span>目标 IM 会话 ID（留空自动选最近会话）</span>
              <input
                value={form.value.im_target_session}
                placeholder={imLastSession.value || '自动使用最近一次活跃会话'}
                onInput={(e: Event) => { form.value.im_target_session = (e.target as HTMLInputElement).value }}
              />
            </label>
            <label class="mt-field">
              <span>推送过滤说明（可选）</span>
              <input
                value={prefs.value.note || ''}
                placeholder="例如：只转发报错和审批请求"
                onInput={(e: Event) => { prefs.value.note = (e.target as HTMLInputElement).value }}
              />
            </label>
          </div>

          <p class="mt-set-foot">
            已连接的聊天软件：{imRunning.value.length > 0 ? imRunning.value.join('、') : '暂无（可在左侧「连接器」接入微信 / 飞书 / 钉钉 / Telegram）'}
            {imLastSession.value ? ` · 最近活跃会话：${imLastSession.value}` : ''}
          </p>
        </SetCard>
      </>
    )
  },
})
