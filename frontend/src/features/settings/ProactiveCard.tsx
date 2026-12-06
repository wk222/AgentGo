import { defineComponent, onMounted, ref } from 'vue'
import { BellRing, Check, LoaderCircle } from 'lucide-vue-next'
import { wailsCall } from '../../shared/wails'
import { notify } from '../../shared/ui/notify'
import type { NotifyPrefs, ProactiveSettings } from '../../shared/ipc/types'
import { useProactive } from '../../stores/useProactive'
import './proactive-card.css'

const STAGE_OPTIONS = [
  { value: 'record', label: '仅影子记录（不展示卡片）' },
  { value: 'digest', label: '轻量摘要（只汇总结果）' },
  { value: 'inbox', label: '主动收件箱（推荐：不弹窗，供查看拍板）' },
  { value: 'notify', label: '优先提醒（允许高优直达通知）' },
  { value: 'prepare', label: '沙盒预做（可逆改动先在隔离区跑出草稿）' },
]

export default defineComponent({
  name: 'ProactiveCard',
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

    const load = async () => {
      try {
        const res = await wailsCall('GetProactiveSettings')
        if (res?.settings) {
          form.value = { ...form.value, ...res.settings }
          privacyText.value = Array.isArray(res.settings.privacy_blocklist) ? res.settings.privacy_blocklist.join(', ') : ''
        }
        if (res?.notify_prefs) prefs.value = { ...res.notify_prefs }
        imRunning.value = Array.isArray(res?.im_running) ? res.im_running : []
        imLastSession.value = res?.im_last_session || ''
      } catch (e: any) {
        notify.error(`读取主动式设置失败：${e?.message || e}`)
      } finally {
        loading.value = false
      }
    }

    onMounted(() => { void load() })

    const save = async () => {
      saving.value = true
      try {
        const payload = JSON.stringify({
          ...form.value,
          away_minutes: Math.max(1, Number(form.value.away_minutes) || 10),
          max_autonomous_per_day: Math.max(1, Number(form.value.max_autonomous_per_day) || 5),
          privacy_blocklist: privacyText.value.split(/[,，]/).map(s => s.trim()).filter(Boolean),
          quiet_start: prefs.value.quiet_start || '',
          quiet_end: prefs.value.quiet_end || '',
          note: prefs.value.note || '',
        })
        const res = await wailsCall('SaveProactiveSettings', payload)
        if (res?.success === false) {
          notify.error(res.error || '保存失败')
          return
        }
        if (res?.settings) form.value = { ...form.value, ...res.settings }
        if (res?.notify_prefs) prefs.value = { ...res.notify_prefs }
        void proactiveStore.refresh()
        notify.success('主动式智能体配置已保存')
      } catch (e: any) {
        notify.error(`保存失败：${e?.message || e}`)
      } finally {
        saving.value = false
      }
    }

    return () => (
      <section class="settings-surface proactive-card">
        <div class="settings-surface-heading">
          <div>
            <h3><BellRing size={15} style={{ verticalAlign: 'middle', marginRight: '6px' }} />主动式智能体与注意力路由</h3>
            <p>控制后台观察、未闭环待办提取、沙盒预做，以及离座时向手机 IM 转发高优确认。</p>
          </div>
          <button class="settings-primary" disabled={loading.value || saving.value} onClick={save}>
            {saving.value ? <LoaderCircle size={14} class="settings-spin" /> : <Check size={14} />}
            {saving.value ? '保存中' : '保存主动式设置'}
          </button>
        </div>

        <div class="proactive-grid">
          <label class="proactive-toggle">
            <input type="checkbox" checked={form.value.enabled} onChange={(e: any) => { form.value.enabled = e.target.checked }} />
            <span>
              <strong>启用主动式观察与收件箱</strong>
              <small>自动收集对话纠偏、工具拒批与后台信号，经 Can/Want 效用门槛过滤。</small>
            </span>
          </label>

          <label class="proactive-toggle">
            <input type="checkbox" checked={form.value.open_loops_enabled} onChange={(e: any) => { form.value.open_loops_enabled = e.target.checked }} />
            <span>
              <strong>自动提取未闭环待办到 GOAL.md</strong>
              <small>识别对话中的“明天提醒我 / 稍后核对”等延后约定并同步至目标列表。</small>
            </span>
          </label>

          <label class="proactive-toggle">
            <input type="checkbox" checked={form.value.prepare_enabled} onChange={(e: any) => { form.value.prepare_enabled = e.target.checked }} />
            <span>
              <strong>可逆事项隔离沙盒预做</strong>
              <small>规则补丁或可逆代码修改在 CoW 隔离分叉中跑出预览，等待一键合并。</small>
            </span>
          </label>

          <label class="proactive-toggle">
            <input type="checkbox" checked={form.value.tray_resident} onChange={(e: any) => { form.value.tray_resident = e.target.checked }} />
            <span>
              <strong>关闭窗口时最小化到系统托盘</strong>
              <small>保持定时唤醒、文件/日志触发器和 IM 机器人常驻运行（右键托盘可彻底退出）。</small>
            </span>
          </label>

          <label class="proactive-toggle">
            <input type="checkbox" checked={form.value.llm_enabled} onChange={(e: any) => { form.value.llm_enabled = e.target.checked }} />
            <span>
              <strong>模型辅助观察与任务发现</strong>
              <small>按冷却预算调用模型推理潜在任务并更新 User Model，无显著变化不耗 Token。</small>
            </span>
          </label>

          <label class="proactive-toggle">
            <input type="checkbox" checked={!!form.value.screen_observer_enabled} onChange={(e: any) => { form.value.screen_observer_enabled = e.target.checked }} />
            <span>
              <strong>启用前台窗口与 UIA 状态感知</strong>
              <small>低开销感知活跃窗口切换、OS 空闲与可见文本摘要（自动避开隐私窗口）。</small>
            </span>
          </label>

          <label class="proactive-toggle">
            <input type="checkbox" checked={!!form.value.screen_ocr_enabled} onChange={(e: any) => { form.value.screen_ocr_enabled = e.target.checked }} />
            <span>
              <strong>启用变化截屏 VLM OCR（可选）</strong>
              <small>仅在画面变化且间隔 ≥60s 时识别报错与上下文（需视觉模型支持）。</small>
            </span>
          </label>

          <label class="proactive-toggle">
            <input type="checkbox" checked={!!form.value.state_discovery_enabled} onChange={(e: any) => { form.value.state_discovery_enabled = e.target.checked }} />
            <span>
              <strong>状态驱动 Task Discovery</strong>
              <small>基于 World State 与 User Model 自主发现未明说的任务，而非只等提问。</small>
            </span>
          </label>

          <label class="proactive-toggle">
            <input type="checkbox" checked={!!form.value.autonomous_enabled} onChange={(e: any) => { form.value.autonomous_enabled = e.target.checked }} />
            <span>
              <strong>允许低风险可逆任务自主执行</strong>
              <small>置信度 ≥0.85 且可逆时无需审批即可在后台完成，并将结果与撤销入口放入收件箱。</small>
            </span>
          </label>

          <label class="proactive-toggle">
            <input type="checkbox" checked={form.value.im_relay_enabled} onChange={(e: any) => { form.value.im_relay_enabled = e.target.checked }} />
            <span>
              <strong>离座时高优事件与审批转发手机 IM</strong>
              <small>仅在桌面无操作超过阈值且处于非免打扰时段时触发，支持在手机直接回复 /approve。</small>
            </span>
          </label>
        </div>

        <div class="proactive-row">
          <label class="settings-field">
            <span>每日自主执行上限（次）</span>
            <input
              type="number"
              min={1}
              max={50}
              value={form.value.max_autonomous_per_day ?? 5}
              onInput={(e: any) => { form.value.max_autonomous_per_day = Number(e.target.value) || 5 }}
            />
          </label>
          <label class="settings-field">
            <span>隐私窗口屏蔽关键词（逗号分隔）</span>
            <input
              value={privacyText.value}
              placeholder="1password, bitwarden, incognito, 无痕, 密码, 网银"
              onInput={(e: any) => { privacyText.value = e.target.value }}
            />
          </label>
        </div>

        <div class="proactive-row">
          <label class="settings-field">
            <span>最大主动干预阶梯</span>
            <select value={form.value.max_stage} onChange={(e: any) => { form.value.max_stage = e.target.value }}>
              {STAGE_OPTIONS.map(o => <option key={o.value} value={o.value}>{o.label}</option>)}
            </select>
          </label>
          <label class="settings-field">
            <span>判定离座超时（分钟）</span>
            <input
              type="number"
              min={1}
              max={240}
              value={form.value.away_minutes}
              onInput={(e: any) => { form.value.away_minutes = Number(e.target.value) || 10 }}
            />
          </label>
        </div>

        <div class="proactive-row">
          <label class="settings-field">
            <span>免打扰开始时间（24小时制）</span>
            <input
              value={prefs.value.quiet_start || ''}
              placeholder="例如 23:00"
              onInput={(e: any) => { prefs.value.quiet_start = e.target.value }}
            />
          </label>
          <label class="settings-field">
            <span>免打扰结束时间</span>
            <input
              value={prefs.value.quiet_end || ''}
              placeholder="例如 07:30"
              onInput={(e: any) => { prefs.value.quiet_end = e.target.value }}
            />
          </label>
        </div>

        <div class="proactive-row">
          <label class="settings-field">
            <span>离座推送目标 IM 会话 ID（可选）</span>
            <input
              value={form.value.im_target_session}
              placeholder={imLastSession.value || '留空自动使用最近一次活跃 IM 会话'}
              onInput={(e: any) => { form.value.im_target_session = e.target.value }}
            />
          </label>
          <label class="settings-field">
            <span>推送过滤偏好说明</span>
            <input
              value={prefs.value.note || ''}
              placeholder="例如：仅推周报和报错，不推天气"
              onInput={(e: any) => { prefs.value.note = e.target.value }}
            />
          </label>
        </div>

        <div class="proactive-note">
          当前已连接的 IM 机器人：{imRunning.value.length > 0 ? imRunning.value.join(', ') : '暂无（可在下方「聊天软件」卡片接入微信/飞书/钉钉/Telegram）'}
          {imLastSession.value ? ` · 最近活跃会话：${imLastSession.value}` : ''}
        </div>
      </section>
    )
  },
})
