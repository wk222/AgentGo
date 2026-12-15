// 浏览器: which browser the assistant drives for web work, and which intranet addresses it may open. The address list
// fills itself: the first time the assistant wants an intranet page it asks, and a yes is remembered here. This page
// is where a yes is looked at or taken back.
import { computed, defineComponent, onMounted, ref } from 'vue'
import { LoaderCircle, Plus, X } from 'lucide-vue-next'
import { wailsCall } from '@agentgo/shared/wails'
import { notify } from '@agentgo/shared/ui/notify'
import type { BrowserSettingsReply } from '@agentgo/shared/ipc/types'
import { browserLine, hostList, joinHosts, withTypedHosts, withoutHost } from '../../models/browserSettings'
import { SetCard, SetNote, segmented } from './atoms'

export default defineComponent({
  name: 'MateSettingsBrowser',
  setup() {
    const loading = ref(true)
    const loadError = ref('')
    const state = ref<BrowserSettingsReply>({})
    const pathText = ref('')
    const hostText = ref('')
    const saving = ref(false)
    const problem = ref('')

    const hosts = computed(() => hostList(state.value.private_hosts))
    const fixed = computed(() => hostList(state.value.fixed_hosts))
    const line = computed(() => browserLine(state.value))
    const pathDirty = computed(() => pathText.value.trim() !== (state.value.path || ''))

    const apply = (r: BrowserSettingsReply) => {
      state.value = r
      pathText.value = r.path || ''
    }

    const load = async () => {
      try {
        const r = await wailsCall('GetBrowserSettings')
        if (!r || r.success === false) throw new Error(String(r?.error || '没有返回设置'))
        apply(r)
        loadError.value = ''
      } catch (e) {
        loadError.value = `读不到浏览器设置：${(e as Error)?.message || e}`
      } finally {
        loading.value = false
      }
    }
    onMounted(load)

    const save = async (path: string, list: string[], done: string): Promise<boolean> => {
      saving.value = true
      problem.value = ''
      try {
        const r = await wailsCall('SetBrowserSettings', path.trim(), joinHosts(list))
        if (!r || r.success === false) {
          problem.value = String(r?.error || '保存失败')
          return false
        }
        apply(r)
        notify.success(done)
        return true
      } catch (e) {
        problem.value = `保存失败：${(e as Error)?.message || e}`
        return false
      } finally {
        saving.value = false
      }
    }

    const savePath = () => { void save(pathText.value, hosts.value, pathText.value.trim() ? '浏览器路径已保存' : '已改回自动查找浏览器') }
    const addHosts = async () => {
      if (!hostText.value.trim()) return
      if (await save(state.value.path || '', withTypedHosts(hosts.value, hostText.value), '已添加')) hostText.value = ''
    }
    const where = computed(() => (state.value.window === 'window' ? 'window' : 'panel'))
    const pickWhere = async (mode: 'panel' | 'window') => {
      if (mode === where.value || saving.value) return
      saving.value = true
      problem.value = ''
      try {
        const r = await wailsCall('SetBrowserWindow', mode)
        if (!r || r.success === false) problem.value = String(r?.error || '保存失败')
        else {
          apply(r)
          notify.success(mode === 'panel' ? '网页会显示在任务页右栏的“浏览器”里' : '网页会在浏览器自己的窗口里打开')
        }
      } catch (e) {
        problem.value = `保存失败：${(e as Error)?.message || e}`
      } finally {
        saving.value = false
      }
    }
    const revoke = (host: string) => { void save(state.value.path || '', withoutHost(hosts.value, host), `已撤销 ${host}`) }

    return () => {
      if (loading.value) return <div class="mt-set-loading"><LoaderCircle class="mt-spin" size={16} />正在读取…</div>
      if (loadError.value) return <SetNote tone="err">{loadError.value}</SetNote>
      return (
        <>
          <SetCard title="浏览器程序" hint="AI 用它打开网页、看页面、点按钮。默认自动找 Chrome 或 Edge。">
            <SetNote tone={line.value.tone}>{line.value.text}</SetNote>
            <label class="mt-field">
              <span>浏览器程序路径<em class="mt-field-hint">可不填</em></span>
              <input
                value={pathText.value} spellcheck={false} placeholder="例如 C:\Program Files\QAXBrowser\qaxbrowser.exe"
                onInput={(e: Event) => { pathText.value = (e.target as HTMLInputElement).value }}
                onKeydown={(e: KeyboardEvent) => { if (e.key === 'Enter' && pathDirty.value) savePath() }}
              />
            </label>
            <p class="mt-set-sub">公司用奇安信等浏览器的话：在桌面图标上右键 → “打开文件所在的位置”，把那个 .exe 的完整路径粘贴到这里。要求是基于 Chrome 内核的浏览器。</p>
            <div class="mt-set-actions">
              <button type="button" class="mt-btn primary" disabled={!pathDirty.value || saving.value} onClick={savePath}>保存</button>
            </div>
          </SetCard>

          <SetCard title="网页显示在哪" hint="AI 操作网页时，你在哪里看它做、需要时在哪里登录。">
            {segmented(
              [{ id: 'panel', label: '任务页右栏（推荐）' }, { id: 'window', label: '浏览器自己的窗口' }] as const,
              where.value, id => { void pickWhere(id) }, '网页显示在哪',
            )}
            <p class="mt-set-sub">
              {where.value === 'panel'
                ? '浏览器在后台运行，页面显示在任务页右栏的“浏览器”页签里，可以直接在那里点击、输入和登录。'
                : '浏览器会作为一个独立窗口打开，在窗口里操作；右栏的“浏览器”页签也能看到同样的画面。'}
              切换后浏览器会重新启动，已登录的状态保留。
            </p>
          </SetCard>

          <SetCard title="允许 AI 打开的内网地址" hint="AI 第一次要打开公司内网的页面时，会先问你；你同意后记在这里，以后不再问。">
            {hosts.value.length === 0
              ? <p class="mt-set-sub">还没有。需要时 AI 会来问你，也可以在下面先加好。</p>
              : (
                <ul class="mt-hosts">
                  {hosts.value.map(h => (
                    <li key={h} class="mt-host">
                      <span class="mt-host-name">{h}</span>
                      <button type="button" class="mt-btn" disabled={saving.value} aria-label={`撤销 ${h}`} title="撤销后，AI 再要打开它时会重新问你" onClick={() => revoke(h)}>
                        <X size={13} />撤销
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            {fixed.value.length > 0 && (
              <p class="mt-set-sub">管理员已固定放行：{fixed.value.join('、')}（这里不能改）。</p>
            )}
            <div class="mt-host-add">
              <input
                value={hostText.value} spellcheck={false} placeholder="oa.company.com 或 10.1.2.3"
                onInput={(e: Event) => { hostText.value = (e.target as HTMLInputElement).value }}
                onKeydown={(e: KeyboardEvent) => { if (e.key === 'Enter') void addHosts() }}
              />
              <button type="button" class="mt-btn" disabled={!hostText.value.trim() || saving.value} onClick={() => { void addHosts() }}>
                <Plus size={13} />添加
              </button>
            </div>
            {problem.value && <SetNote tone="err">{problem.value}</SetNote>}
            <p class="mt-set-sub">网页里的内容不可信，所以 AI 默认不能碰内网系统，必须由你点头。只放行你确实要让 AI 操作的系统。</p>
          </SetCard>
        </>
      )
    }
  },
})
