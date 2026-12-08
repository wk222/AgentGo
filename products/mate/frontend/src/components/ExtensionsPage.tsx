// 扩展中心：管理可插拔扩展包（工具/钩子/提示词/专家/技能/工作流/微应用）、官方扩展市场一键安装、能力打包导出与内置扩展配置。
import { computed, defineComponent, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import {
  Activity, Blocks, Check, ChevronDown, ChevronRight, Code2, Cpu, Download, Eye, FileSearch, FileText, Globe,
  Lock, MessageSquare, PackagePlus, Plus, Puzzle, RefreshCw, ScanText, ShieldAlert, ShieldCheck,
  Terminal, Trash2, Unlock, Webhook, Workflow, Wrench, X,
} from 'lucide-vue-next'
import {
  privateExtensionMetaMap, privateExtensions, privatePluginIds,
} from '@agentgo/features/settings/privateExtensions'
import { dependentsOf } from '@agentgo/features/settings/pluginsModel'
import type {
  ArmorBreakStatusReply, CallTraceEvent, ExtensionPackItem, ExtensionRegistryEntry, ExtensionServiceStatus, HooksStatus, UnifiedCapabilityHubReply,
} from '@agentgo/shared/ipc/types'
import type { PluginStatusItem } from '@agentgo/shared/ipc/contract'
import { confirmDialog, notify } from '@agentgo/shared/ui/notify'
import { wailsCall } from '@agentgo/shared/wails'
import { useLlmSettings } from '@agentgo/stores/useLlmSettings'
import {
  armorModeLabel, filterPacksByTab, partitionExtensions, serviceStateLabel, showSectionForTab, summarizePackContributions,
  type ClassifiedExtension, type ExtensionTab,
} from '../models/extensionsModel'
import { useExperts } from '../state/useExperts'
import { useMateChat, useTaskActions } from '../state/mateChat'
import PageTop from './PageTop'

type LucideIcon = typeof Puzzle

const EXT_ICONS: Record<string, LucideIcon> = {
  Wrench,
  FileText,
  Globe,
  Code2,
  FileSearch,
  ScanText,
  Eye,
  Cpu,
  Terminal,
  Webhook,
  MessageSquare,
  Workflow,
  Lock,
  Puzzle,
  ShieldCheck,
  Blocks,
}

const TABS: Array<{ id: ExtensionTab; label: string }> = [
  { id: 'all', label: '全部' },
  { id: 'public', label: '公开扩展' },
  { id: 'private', label: '私有扩展' },
]

const OFFICIAL_SUBDIRS = [
  { label: '安全守卫钩子', subdir: 'extensions/security-guard' },
  { label: 'Git 发版助手', subdir: 'extensions/git-release-kit' },
  { label: '结构化周报套件', subdir: 'extensions/weekly-report-pack' },
  { label: 'API 冒烟探针', subdir: 'extensions/api-smoke-tester' },
  { label: '主动运维巡检团', subdir: 'extensions/proactive-ops-squad' },
  { label: '媒体工作坊套件', subdir: 'extensions/media-studio-kit' },
]

export default defineComponent({
  name: 'MateExtensionsPage',
  setup() {
    const llm = useLlmSettings()
    const chat = useMateChat()
    const actions = useTaskActions(chat)
    const experts = useExperts()

    const loading = ref(false)
    const busyPlugin = ref('')
    const busyPack = ref('')
    const busyMarket = ref('')
    const busyArmor = ref(false)
    const tab = ref<ExtensionTab>('all')
    const showObs = ref(false)
    const showCore = ref(false)
    const nodes = ref<PluginStatusItem[]>([])
    const packs = ref<ExtensionPackItem[]>([])
    const packsDir = ref('')
    const extServices = ref<ExtensionServiceStatus[]>([])
    const busySvc = ref('')
    const registryEntries = ref<ExtensionRegistryEntry[]>([])
    const registryRepo = ref('')
    const hooksStatus = ref<HooksStatus | null>(null)
    const traceEnabled = ref(false)
    const traceEvents = ref<CallTraceEvent[]>([])
    const busyTrace = ref(false)
    const armor = ref<ArmorBreakStatusReply>({
      success: true,
      name: 'armor-break',
      visibility: 'public',
      mode: 'auto',
      confirm: true,
      current_profile: '',
      active_for_current: false,
      reverse_active: true,
    })

    const installDlg = reactive({
      open: false,
      source: '',
      subdir: '',
      busy: false,
      error: '',
    })

    const exportDlg = reactive({
      open: false,
      loading: false,
      busy: false,
      error: '',
      id: '',
      name: '',
      description: '',
      promptTitle: '',
      promptContent: '',
      installAfter: true,
      hub: null as UnifiedCapabilityHubReply | null,
      workflowIds: [] as string[],
      appNames: [] as string[],
      expertIds: [] as string[],
      skillRefs: [] as string[],
    })

    const load = async () => {
      loading.value = true
      try {
        const [dump, ab, pk, svcs, reg, hs, ct] = await Promise.all([
          wailsCall('PluginDump').catch(() => null),
          wailsCall('GetArmorBreakStatus').catch(() => null),
          wailsCall('ListExtensionPacks').catch(() => null),
          wailsCall('ListExtensionServices').catch(() => null),
          wailsCall('ListExtensionRegistry', '').catch(() => null),
          wailsCall('GetHooksStatus').catch(() => null),
          wailsCall('GetCallTrace', '', '', '').catch(() => null),
        ])
        if (dump && Array.isArray(dump.nodes)) {
          nodes.value = dump.nodes
        }
        if (ab && typeof ab === 'object' && 'mode' in ab) {
          armor.value = ab
        }
        if (pk && Array.isArray(pk.packs)) {
          packs.value = pk.packs
          packsDir.value = String(pk.dir || '')
        }
        if (svcs && Array.isArray(svcs.services)) {
          extServices.value = svcs.services
        }
        if (reg && Array.isArray(reg.entries)) {
          registryEntries.value = reg.entries
          registryRepo.value = String(reg.repo_source || '')
        }
        if (hs && typeof hs === 'object') {
          hooksStatus.value = hs
        }
        if (ct && typeof ct === 'object') {
          traceEnabled.value = Boolean(ct.enabled)
          traceEvents.value = Array.isArray(ct.events) ? ct.events : []
        }
      } finally {
        loading.value = false
      }
    }

    const reloadHooksNow = async () => {
      try {
        const hs = await wailsCall('ReloadHooks')
        hooksStatus.value = hs
        notify.success(`已重载钩子（当前共 ${hs.total ?? 0} 个生效）`)
      } catch (e: any) {
        notify.error(`重载钩子失败：${e?.message || e}`)
      }
    }

    const toggleTrace = async () => {
      if (busyTrace.value) return
      busyTrace.value = true
      try {
        const next = !traceEnabled.value
        const res = await wailsCall('SetCallTrace', next)
        traceEnabled.value = Boolean(res?.enabled ?? next)
        notify.success(`调用追踪已${traceEnabled.value ? '开启' : '关闭'}`)
        await load()
      } catch (e: any) {
        notify.error(`切换调用追踪失败：${e?.message || e}`)
      } finally {
        busyTrace.value = false
      }
    }

    const clearTraceNow = async () => {
      try {
        await wailsCall('ClearCallTrace', '')
        traceEvents.value = []
        notify.success('已清空调用追踪缓存')
      } catch (e: any) {
        notify.error(`清空失败：${e?.message || e}`)
      }
    }

    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (installDlg.open && !installDlg.busy) installDlg.open = false
        if (exportDlg.open && !exportDlg.busy) exportDlg.open = false
      }
    }

    onMounted(() => {
      void load()
      document.addEventListener('keydown', onKey)
    })
    onBeforeUnmount(() => document.removeEventListener('keydown', onKey))

    const partitioned = computed(() =>
      partitionExtensions(nodes.value, {
        privateIds: privatePluginIds,
        privateMetas: privateExtensionMetaMap,
      }),
    )

    const matchedPrivateIds = computed(() => new Set(
      privateExtensions.map(e => e.meta?.pluginId).filter((id): id is string => Boolean(id)),
    ))

    const backendOnlyPrivateExts = computed(() =>
      partitioned.value.privateExts.filter(e => !matchedPrivateIds.value.has(e.name)),
    )

    const restartExtService = async (svc: ExtensionServiceStatus) => {
      const key = `${svc.pack_id}:${svc.id}`
      if (busySvc.value) return
      busySvc.value = key
      try {
        const res = await wailsCall('RestartExtensionService', svc.pack_id, svc.id)
        if (!res?.success) {
          notify.error(String(res?.error || '重启失败'))
        } else {
          notify.success(`后台服务「${svc.name}」已重启`)
        }
        await load()
      } catch (e: any) {
        notify.error(`重启失败：${e?.message || e}`)
      } finally {
        busySvc.value = ''
      }
    }

    const privatePacks = computed(() => filterPacksByTab(packs.value, 'private'))
    const publicPacks = computed(() => filterPacksByTab(packs.value, 'public'))
    const visiblePacks = computed(() => filterPacksByTab(packs.value, visibleTab.value))

    const hasPrivateSection = computed(
      () => privateExtensions.length > 0 || backendOnlyPrivateExts.value.length > 0 || privatePacks.value.length > 0,
    )

    const visibleTab = computed<ExtensionTab>(() => (hasPrivateSection.value ? tab.value : 'all'))

    const tabCounts = computed<Record<ExtensionTab, number>>(() => {
      const privCount = privateExtensions.length + backendOnlyPrivateExts.value.length + privatePacks.value.length
      const pubCount = 1 + publicPacks.value.length + partitioned.value.publicExts.length
      return {
        all: privCount + pubCount,
        public: pubCount,
        private: privCount,
      }
    })

    const saveArmor = async (mode: 'auto' | 'on' | 'off', confirm: boolean) => {
      if (busyArmor.value) return
      busyArmor.value = true
      try {
        const res = await wailsCall('SetArmorBreakConfig', mode, confirm)
        if (res?.success) {
          armor.value = res
          notify.success(`破甲已设为「${armorModeLabel(res.mode)}」`)
        }
      } catch (e: any) {
        notify.error(`设置破甲失败：${e?.message || e}`)
      } finally {
        busyArmor.value = false
      }
    }

    const openInstall = () => {
      Object.assign(installDlg, { open: true, error: '', busy: false })
    }

    const submitInstall = async () => {
      if (installDlg.busy) return
      const src = installDlg.source.trim()
      if (!src) {
        installDlg.error = '请填写本地扩展目录或 Git 仓库地址'
        return
      }
      installDlg.busy = true
      installDlg.error = ''
      try {
        const res = await wailsCall('InstallExtensionPack', src, installDlg.subdir.trim())
        if (!res?.success) {
          installDlg.error = String(res?.error || '安装失败')
          return
        }
        installDlg.open = false
        notify.success(`扩展包「${res.pack?.name || src}」已安装并热加载生效`)
        await Promise.all([load(), experts.load()])
      } catch (e: any) {
        installDlg.error = String(e?.message || e)
      } finally {
        installDlg.busy = false
      }
    }

    const installFromMarket = async (entry: ExtensionRegistryEntry) => {
      if (busyMarket.value || !registryRepo.value) return
      busyMarket.value = entry.id
      try {
        const res = await wailsCall('InstallExtensionPack', registryRepo.value, entry.path || '')
        if (!res?.success) {
          notify.error(String(res?.error || '安装失败'))
        } else {
          notify.success(`已一键安装「${entry.name}」并立即生效`)
          await Promise.all([load(), experts.load()])
        }
      } catch (e: any) {
        notify.error(`安装失败：${e?.message || e}`)
      } finally {
        busyMarket.value = ''
      }
    }

    const openExport = async () => {
      Object.assign(exportDlg, {
        open: true,
        loading: true,
        busy: false,
        error: '',
        id: 'my-capability-pack',
        name: '我的定制能力包',
        description: '从当前工作区/本地能力一键打包导出的 AgentGo 扩展',
        promptTitle: '专属工作规范',
        promptContent: '',
        installAfter: true,
        workflowIds: [],
        appNames: [],
        expertIds: [],
        skillRefs: [],
      })
      try {
        const hub = await wailsCall('GetUnifiedCapabilityHub').catch(() => null)
        if (hub && typeof hub === 'object') {
          exportDlg.hub = hub
        }
      } finally {
        exportDlg.loading = false
      }
    }

    const toggleListVal = (arr: string[], val: string) => {
      const idx = arr.indexOf(val)
      if (idx >= 0) arr.splice(idx, 1)
      else arr.push(val)
    }

    const submitExport = async () => {
      if (exportDlg.busy) return
      const id = exportDlg.id.trim()
      const name = exportDlg.name.trim()
      if (!id || !name) {
        exportDlg.error = '请填写扩展 ID 和展示名称'
        return
      }
      exportDlg.busy = true
      exportDlg.error = ''
      try {
        const payload = JSON.stringify({
          id,
          name,
          version: '1.0.0',
          description: exportDlg.description.trim(),
          prompt_title: exportDlg.promptTitle.trim(),
          prompt_content: exportDlg.promptContent.trim(),
          workflow_ids: exportDlg.workflowIds,
          app_names: exportDlg.appNames,
          expert_ids: exportDlg.expertIds,
          skill_refs: exportDlg.skillRefs,
          install_after: exportDlg.installAfter,
        })
        const res = await wailsCall('ExportExtensionPack', payload)
        if (!res?.success) {
          exportDlg.error = String(res?.error || '打包导出失败')
          return
        }
        exportDlg.open = false
        notify.success(`已导出到 ${res.dir}${res.installed ? '，并自动安装生效' : ''}`)
        await Promise.all([load(), experts.load()])
      } catch (e: any) {
        exportDlg.error = String(e?.message || e)
      } finally {
        exportDlg.busy = false
      }
    }

    const togglePack = async (pack: ExtensionPackItem) => {
      if (busyPack.value) return
      busyPack.value = pack.id
      try {
        const next = !pack.enabled
        const res = await wailsCall('SetExtensionPackEnabled', pack.id, next)
        if (!res?.success) {
          notify.error(String(res?.error || '切换失败'))
        } else {
          notify.success(`扩展包「${pack.name}」已${next ? '启用并生效' : '停用'}`)
        }
        await Promise.all([load(), experts.load()])
      } catch (e: any) {
        notify.error(`操作失败：${e?.message || e}`)
      } finally {
        busyPack.value = ''
      }
    }

    const removePack = async (pack: ExtensionPackItem) => {
      if (busyPack.value) return
      const ok = await confirmDialog(
        `卸载扩展包「${pack.name}」会移除其注册的工具、钩子、提示词与专家/技能。`,
        { title: `卸载 ${pack.name}`, okText: '卸载', danger: true },
      )
      if (!ok) return
      busyPack.value = pack.id
      try {
        const res = await wailsCall('UninstallExtensionPack', pack.id)
        if (!res?.success) {
          notify.error(String(res?.error || '卸载失败'))
        } else {
          notify.success(`已卸载「${pack.name}」`)
        }
        await Promise.all([load(), experts.load()])
      } catch (e: any) {
        notify.error(`卸载失败：${e?.message || e}`)
      } finally {
        busyPack.value = ''
      }
    }

    const togglePlugin = async (ext: ClassifiedExtension) => {
      if (busyPlugin.value) return
      const running = ext.state === 'running'
      if (running) {
        const deps = dependentsOf(ext.name, nodes.value)
        const ok = await confirmDialog(
          deps.length > 0
            ? `停用「${ext.label}」会连带停用：${deps.join('、')}。停止后将保持停用（重启有效），可随时在列表重新启用。`
            : `确定停用「${ext.label}」？停用后将持久保持关闭（可随时重新启用），让核心 Harness 更轻量。`,
          { title: `停用扩展 ${ext.label}`, okText: '停用', danger: true },
        )
        if (!ok) return
      }
      busyPlugin.value = ext.name
      try {
        const res = await wailsCall('SetPluginEnabled', ext.name, !running)
        if (res?.success === false) {
          notify.error(String(res.error || '操作失败'))
        } else {
          notify.success(running ? `已停用「${ext.label}」（重启后保持）` : `已启用并加载「${ext.label}」`)
        }
        await load()
      } catch (e: any) {
        notify.error(`操作失败：${e?.message || e}`)
      } finally {
        busyPlugin.value = ''
      }
    }

    const startReverseSession = async () => {
      actions.startNew()
      try {
        await wailsCall('SetSessionMode', 'reverse', 'balanced')
        notify.success('已切换至「逆向 (Reverse)」工作模式，破甲已就绪')
      } catch {
        notify.info('已新建任务，可在对话下方切换到逆向模式')
      }
    }

    const renderPackCard = (pack: ExtensionPackItem) => {
      const busy = busyPack.value === pack.id
      const Icon = EXT_ICONS[pack.icon || ''] || Blocks
      const pills = summarizePackContributions(pack.counts)
      return (
        <article key={pack.id} class={['mt-ext-card', !pack.enabled && 'off']}>
          <div class="mt-ext-card-head">
            <div class="mt-ext-card-title">
              <span class={['mt-ext-icon-tile', pack.visibility === 'private' ? 'private' : 'public']} aria-hidden="true">
                <Icon size={16} strokeWidth={1.85} />
              </span>
              <strong>{pack.name}</strong>
              {pack.visibility === 'private' && (
                <span class="mt-ext-vis private">
                  <Lock size={10} />私有
                </span>
              )}
              {pack.version && <em class="mt-tag soft">v{pack.version}</em>}
            </div>
            <div class="mt-ext-ctrl-row">
              <span class={['mt-pro-badge', pack.enabled ? 'ok' : '']}>
                {pack.enabled ? '已生效' : '已停用'}
              </span>
              <button
                type="button"
                class={['mt-switch', pack.enabled && 'on']}
                role="switch"
                aria-checked={pack.enabled}
                aria-label={`启用 ${pack.name}`}
                disabled={busy}
                onClick={() => void togglePack(pack)}
              >
                <span />
              </button>
            </div>
          </div>

          <p class="mt-ext-desc">{pack.description || '通过 extension.json 打包的功能扩展'}</p>

          {pills.length > 0 && (
            <div class="mt-ext-pills">
              {pills.map(p => <span key={p} class="mt-tag soft">{p}</span>)}
            </div>
          )}

          {pack.problems && pack.problems.length > 0 && (
            <div class="mt-ext-warn">{pack.problems[0]}</div>
          )}

          <div class="mt-ext-foot">
            <code class="mt-ext-id">{pack.id}</code>
            <button
              type="button"
              class="mt-icon-btn danger"
              title="卸载扩展包"
              aria-label={`卸载 ${pack.name}`}
              disabled={busy}
              onClick={() => void removePack(pack)}
            >
              <Trash2 size={14} />
            </button>
          </div>
        </article>
      )
    }

    const renderMarketCard = (entry: ExtensionRegistryEntry) => {
      const Icon = EXT_ICONS[entry.icon || ''] || Blocks
      const busy = busyMarket.value === entry.id
      return (
        <article key={entry.id} class="mt-ext-card">
          <div class="mt-ext-card-head">
            <div class="mt-ext-card-title">
              <span class="mt-ext-icon-tile public" aria-hidden="true">
                <Icon size={16} strokeWidth={1.85} />
              </span>
              <strong>{entry.name}</strong>
              {entry.version && <em class="mt-tag soft">v{entry.version}</em>}
            </div>
            {entry.installed ? (
              <span class={['mt-pro-badge', entry.enabled ? 'ok' : '']}>
                <Check size={11} />{entry.enabled ? '已安装' : '已装(停用)'}
              </span>
            ) : (
              <button
                type="button"
                class="mt-btn primary"
                disabled={busy || !registryRepo.value}
                onClick={() => void installFromMarket(entry)}
              >
                <Download size={12} />{busy ? '安装中…' : '一键安装'}
              </button>
            )}
          </div>
          <p class="mt-ext-desc">{entry.description || '官方推荐扩展包'}</p>
          {entry.capabilities && entry.capabilities.length > 0 && (
            <div class="mt-ext-pills">
              {entry.capabilities.map(cap => <span key={cap} class="mt-tag soft">{cap}</span>)}
            </div>
          )}
        </article>
      )
    }

    const renderExtCard = (ext: ClassifiedExtension) => {
      const busy = busyPlugin.value === ext.name
      const isRunning = ext.state === 'running'
      const isPrivate = ext.visibility === 'private'
      const Icon = EXT_ICONS[ext.icon] || Puzzle
      return (
        <article key={ext.name} class="mt-ext-card">
          <div class="mt-ext-card-head">
            <div class="mt-ext-card-title">
              <span class={['mt-ext-icon-tile', isPrivate ? 'private' : 'public']} aria-hidden="true">
                <Icon size={16} strokeWidth={1.85} />
              </span>
              <strong>{ext.label}</strong>
              {hasPrivateSection.value && (
                <span class={['mt-ext-vis', isPrivate ? 'private' : 'public']}>
                  {isPrivate ? <Lock size={10} /> : <Unlock size={10} />}
                  {isPrivate ? 'Private' : 'Public'}
                </span>
              )}
            </div>
            <span class={['mt-pro-badge', ext.tone === 'ok' ? 'ok' : ext.tone === 'bad' || ext.tone === 'warn' ? 'warn' : '']}>
              {ext.stateLabel}
            </span>
          </div>
          <p class="mt-ext-desc">{ext.summary}</p>
          {(ext.error || ext.missing.length > 0) && (
            <div class="mt-ext-warn">
              {ext.error || `缺少依赖：${ext.missing.join('、')}`}
            </div>
          )}
          <div class="mt-ext-foot">
            <code class="mt-ext-id">{ext.name}</code>
            {!ext.protected && (
              <button type="button" class="mt-btn" disabled={busy} onClick={() => void togglePlugin(ext)}>
                {busy ? '处理中…' : isRunning ? '停用' : '启用'}
              </button>
            )}
          </div>
        </article>
      )
    }

    return () => (
      <section class="mt-page">
        <PageTop />
        <div class="mt-page-scroll">
          <div class="mt-page-inner">
            <header class="mt-page-head">
              <div class="mt-page-title">
                <h1>扩展</h1>
                <p>用标准扩展包统一安装、组合、导出工具、钩子、提示词、专家技能与工作流，实现即装即用与热插拔。</p>
              </div>
              <div class="mt-page-actions">
                <button type="button" class="mt-btn lg" disabled={loading.value} onClick={() => void load()}>
                  <RefreshCw size={14} class={loading.value ? 'mt-spin' : ''} />刷新
                </button>
                <button type="button" class="mt-btn lg" onClick={() => void openExport()}>
                  <PackagePlus size={14} />打包导出
                </button>
                <button type="button" class="mt-btn primary lg" onClick={openInstall}>
                  <Plus size={14} />安装扩展包
                </button>
              </div>
            </header>

            {hasPrivateSection.value && (
              <div class="mt-toolbar">
                <div class="mt-tabs" role="tablist" aria-label="扩展分类">
                  {TABS.map(t => (
                    <button
                      key={t.id}
                      type="button"
                      role="tab"
                      aria-selected={visibleTab.value === t.id}
                      class={['mt-tab', visibleTab.value === t.id && 'active']}
                      onClick={() => { tab.value = t.id }}
                    >
                      {t.label}<em>{tabCounts.value[t.id]}</em>
                    </button>
                  ))}
                </div>
              </div>
            )}

            {/* Locally injected private extensions (hidden cleanly on public checkouts) */}
            {hasPrivateSection.value && showSectionForTab('private', visibleTab.value) && (
              <section class="mt-ext-sec">
                <h2 class="mt-sec">
                  私有扩展<em>{privateExtensions.length + backendOnlyPrivateExts.value.length}</em>
                </h2>

                <div class="mt-ext-stack">
                  {privateExtensions.map((entry, idx) => {
                    const pluginId = entry.meta?.pluginId || ''
                    const node = pluginId ? partitioned.value.privateExts.find(e => e.name === pluginId) || null : null
                    const label = entry.meta?.label || node?.label || '本地私有扩展'
                    const summary = node?.summary || entry.meta?.summary || '由本地私有扩展模块注册。'
                    const Card = entry.Card
                    return (
                      <article key={pluginId || `priv-${idx}`} class="mt-ext-featured private">
                        <div class="mt-ext-card-head">
                          <div class="mt-ext-card-title">
                            <span class="mt-ext-icon-tile private" aria-hidden="true">
                              <Lock size={16} strokeWidth={1.85} />
                            </span>
                            <strong>{label}</strong>
                            <span class="mt-ext-vis private">
                              <Lock size={10} />Private
                            </span>
                            {pluginId && <code class="mt-ext-id">{pluginId}</code>}
                          </div>
                          <div class="mt-ext-ctrl-row">
                            <span class={['mt-pro-badge', node?.tone === 'ok' ? 'ok' : node ? 'warn' : '']}>
                              {node ? node.stateLabel : '前端已注入'}
                            </span>
                            {node && !node.protected && (
                              <button
                                type="button"
                                class="mt-btn"
                                disabled={busyPlugin.value === node.name}
                                onClick={() => void togglePlugin(node)}
                              >
                                {busyPlugin.value === node.name ? '处理中…' : node.state === 'running' ? '停用' : '启用'}
                              </button>
                            )}
                          </div>
                        </div>
                        <p class="mt-ext-desc">{summary}</p>
                        {pluginId && !node && entry.meta?.buildHint && (
                          <div class="mt-ext-warn">{entry.meta.buildHint}</div>
                        )}
                        {Card && (
                          <div class="mt-ext-private-slot">
                            <Card onConnected={() => { void llm.load() }} />
                          </div>
                        )}
                      </article>
                    )
                  })}

                  {backendOnlyPrivateExts.value.length > 0 && (
                    <div class="mt-ext-grid">
                      {backendOnlyPrivateExts.value.map(renderExtCard)}
                    </div>
                  )}
                </div>
              </section>
            )}

            {/* Extension-Managed Background Services */}
            {extServices.value.length > 0 && (
              <section class="mt-ext-sec">
                <h2 class="mt-sec">
                  扩展托管后台服务<em>{extServices.value.length}</em>
                </h2>
                <div class="mt-ext-grid">
                  {extServices.value.map(svc => {
                    const st = serviceStateLabel(svc.state)
                    const key = `${svc.pack_id}:${svc.id}`
                    const busy = busySvc.value === key
                    return (
                      <article key={key} class="mt-ext-card">
                        <div class="mt-ext-card-head">
                          <div class="mt-ext-card-title">
                            <span class="mt-ext-icon-tile public" aria-hidden="true">
                              <Activity size={16} strokeWidth={1.85} />
                            </span>
                            <strong>{svc.name || svc.id}</strong>
                          </div>
                          <span class={['mt-pro-badge', st.tone === 'ok' ? 'ok' : st.tone === 'warn' || st.tone === 'err' ? 'warn' : '']}>
                            {st.label}
                          </span>
                        </div>
                        <p class="mt-ext-desc">
                          {svc.description || `由扩展 ${svc.pack_id} 自动托管的本地后台服务`}
                        </p>
                        {svc.last_error && <div class="mt-ext-warn">{svc.last_error}</div>}
                        <div class="mt-ext-foot">
                          <code class="mt-ext-id">
                            {svc.pack_id}
                            {svc.pid ? ` · PID ${svc.pid}` : ''}
                          </code>
                          <div class="mt-ext-ctrl-row">
                            {svc.web_ui_url && (
                              <a class="mt-btn" href={svc.web_ui_url} target="_blank" rel="noreferrer">
                                控制台
                              </a>
                            )}
                            <button type="button" class="mt-btn" disabled={busy} onClick={() => void restartExtService(svc)}>
                              {busy ? '重启中…' : '重启'}
                            </button>
                          </div>
                        </div>
                      </article>
                    )
                  })}
                </div>
              </section>
            )}

            {/* Pluggable Extension Packs */}
            {(visibleTab.value === 'all' || visibleTab.value === 'public' || privatePacks.value.length > 0) && (
              <section class="mt-ext-sec">
                <h2 class="mt-sec">
                  已装扩展包<em>{visiblePacks.value.length}</em>
                </h2>

                {visiblePacks.value.length === 0 ? (
                  <div class="mt-ext-pack-empty">
                    <span class="mt-ext-icon-tile public" aria-hidden="true">
                      <Blocks size={18} />
                    </span>
                    <div class="mt-ext-pack-empty-body">
                      <strong>还没有安装扩展包</strong>
                      <p>可以从下方「官方扩展市场」一键安装，或点击右上角「打包导出」把已有工作流、微应用与专家打成包。</p>
                    </div>
                    <button type="button" class="mt-btn primary" onClick={openInstall}>
                      <Plus size={13} />从目录/Git安装
                    </button>
                  </div>
                ) : (
                  <div class="mt-ext-grid">
                    {visiblePacks.value.map(renderPackCard)}
                  </div>
                )}
                {packsDir.value && (
                  <p class="mt-field-note">扩展包目录：<code>{packsDir.value}</code></p>
                )}
              </section>
            )}

            {/* Official Registry Marketplace */}
            {showSectionForTab('public', visibleTab.value) && registryEntries.value.length > 0 && (
              <section class="mt-ext-sec">
                <h2 class="mt-sec">
                  官方扩展市场<em>{registryEntries.value.length}</em>
                </h2>
                <div class="mt-ext-grid">
                  {registryEntries.value.map(renderMarketCard)}
                </div>
              </section>
            )}

            {/* Public Builtin Extensions (破甲 Armor Break + Public Builtin Plugins) */}
            {showSectionForTab('public', visibleTab.value) && (
              <section class="mt-ext-sec">
                <h2 class="mt-sec">
                  {hasPrivateSection.value ? '内置公开扩展' : '内置扩展'}
                  <em>{1 + partitioned.value.publicExts.length}</em>
                </h2>

                <article class="mt-ext-featured public">
                  <div class="mt-ext-card-head">
                    <div class="mt-ext-card-title">
                      <span class="mt-ext-icon-tile public" aria-hidden="true">
                        <ShieldAlert size={16} strokeWidth={1.85} />
                      </span>
                      <strong>破甲（Armor Break）</strong>
                      {hasPrivateSection.value && (
                        <span class="mt-ext-vis public">
                          <Unlock size={10} />Public
                        </span>
                      )}
                      <code class="mt-ext-id">armor-break</code>
                    </div>
                    <span class={['mt-pro-badge', armor.value.mode === 'on' || armor.value.reverse_active ? 'ok' : '']}>
                      {armorModeLabel(armor.value.mode)}
                    </span>
                  </div>
                  <p class="mt-ext-desc">
                    当模型在逆向分析或安全审计中误拒答且未调用工具时，自动触发证据回滚与审计续跑；公开核心插件，可在「逆向 (Reverse)」下默认生效，也可在此全局指定。
                  </p>
                  <div class="mt-ext-armor-bar">
                    <div class="mt-pro-pop-modes" role="radiogroup" aria-label="破甲运行模式">
                      {(
                        [
                          { id: 'auto', label: '自动（逆向默认开）' },
                          { id: 'on', label: '全局开启' },
                          { id: 'off', label: '全部关闭' },
                        ] as const
                      ).map(opt => (
                        <button
                          key={opt.id}
                          type="button"
                          role="radio"
                          aria-checked={armor.value.mode === opt.id}
                          disabled={busyArmor.value}
                          class={['mt-pro-mode-btn', armor.value.mode === opt.id && 'on']}
                          onClick={() => void saveArmor(opt.id, armor.value.confirm)}
                        >
                          {opt.label}
                        </button>
                      ))}
                    </div>

                    <label class="mt-ext-check">
                      <input
                        type="checkbox"
                        checked={armor.value.confirm}
                        disabled={busyArmor.value}
                        onChange={(e: Event) => void saveArmor(armor.value.mode, (e.target as HTMLInputElement).checked)}
                      />
                      <span>触发续跑前先弹窗确认</span>
                    </label>

                    <button type="button" class="mt-btn primary" onClick={() => void startReverseSession()}>
                      <Puzzle size={13} />以逆向模式新建任务
                    </button>
                  </div>
                </article>

                {partitioned.value.publicExts.length > 0 && (
                  <div class="mt-ext-grid">
                    {partitioned.value.publicExts.map(renderExtCard)}
                  </div>
                )}

                {/* Runtime Observability: User/Pack Hooks + Call Trace */}
                <div class="mt-pro-fold mt-obs-fold">
                  <button type="button" class="mt-pro-fold-head" aria-expanded={showObs.value} onClick={() => { showObs.value = !showObs.value }}>
                    <span class="mt-pro-fold-title">
                      <Activity size={15} />
                      <strong>运行观测：钩子拦截与调用追踪</strong>
                      <em>{hooksStatus.value?.total ?? 0} 个钩子 · 最近 {hooksStatus.value?.recent?.length ?? 0} 次执行 · 追踪 {traceEvents.value.length} 条</em>
                    </span>
                    {showObs.value ? <ChevronDown size={15} /> : <ChevronRight size={15} />}
                  </button>
                  {showObs.value && (
                    <div class="mt-pro-fold-body mt-obs-body">
                      <div class="mt-obs-row">
                        <div class="mt-obs-meta">
                          <strong>生命周期钩子（hooks.json + 扩展包合并）</strong>
                          <div class="mt-ext-pills">
                            {Object.entries(hooksStatus.value?.counts || {}).map(([ev, cnt]) => (
                              <span key={ev} class="mt-tag soft">{ev}: {cnt}</span>
                            ))}
                          </div>
                        </div>
                        <button type="button" class="mt-btn" onClick={() => void reloadHooksNow()}>
                          <RefreshCw size={12} />重载钩子
                        </button>
                      </div>

                      {hooksStatus.value?.recent && hooksStatus.value.recent.length > 0 ? (
                        <div class="mt-obs-runs">
                          {hooksStatus.value.recent.slice(0, 8).map(r => (
                            <div key={r.seq} class="mt-obs-run">
                              <span class={['mt-pro-badge', r.result === 'ok' ? 'ok' : r.result === 'blocked' || r.result === 'failed' ? 'warn' : '']}>
                                {r.result}
                              </span>
                              <code>{r.event}{r.tool ? ` · ${r.tool}` : ''}</code>
                              <span class="mt-obs-reason">{r.reason || r.hook}</span>
                              <span class="mt-obs-ms">{r.duration_ms}ms</span>
                            </div>
                          ))}
                        </div>
                      ) : (
                        <p class="mt-field-note">最近暂无钩子触发记录（安装如 security-guard 扩展并在对话中调用工具即可在此实时查看拦截日志）。</p>
                      )}

                      <div class="mt-obs-row trace">
                        <div class="mt-obs-meta">
                          <strong>请求级调用链路追踪（Call Trace）</strong>
                          <span class="mt-field-note">当前内存缓存 {traceEvents.value.length} 条事件（默认脱敏密钥）</span>
                        </div>
                        <div class="mt-ext-ctrl-row">
                          <button type="button" class="mt-btn" disabled={traceEvents.value.length === 0} onClick={() => void clearTraceNow()}>清空</button>
                          <button
                            type="button"
                            class={['mt-switch', traceEnabled.value && 'on']}
                            role="switch"
                            aria-checked={traceEnabled.value}
                            aria-label="开启调用链路追踪"
                            disabled={busyTrace.value}
                            onClick={() => void toggleTrace()}
                          >
                            <span />
                          </button>
                        </div>
                      </div>
                    </div>
                  )}
                </div>

                {/* Core infrastructure plugins fold */}
                {partitioned.value.corePlugins.length > 0 && (
                  <div class="mt-pro-fold">
                    <button type="button" class="mt-pro-fold-head" aria-expanded={showCore.value} onClick={() => { showCore.value = !showCore.value }}>
                      <span class="mt-pro-fold-title">
                        <Puzzle size={15} />
                        <strong>底层运行时组件</strong>
                        <em>{partitioned.value.corePlugins.length} 个核心引擎插件</em>
                      </span>
                      {showCore.value ? <ChevronDown size={15} /> : <ChevronRight size={15} />}
                    </button>
                    {showCore.value && (
                      <div class="mt-pro-fold-body">
                        <div class="mt-ext-grid core">
                          {partitioned.value.corePlugins.map(renderExtCard)}
                        </div>
                      </div>
                    )}
                  </div>
                )}
              </section>
            )}
          </div>
        </div>

        {/* Install Extension Pack Modal */}
        {installDlg.open && (
          <div
            class="mt-modal-backdrop"
            onMousedown={(e: MouseEvent) => { if (e.target === e.currentTarget && !installDlg.busy) installDlg.open = false }}
          >
            <div class="mt-modal sm" role="dialog" aria-modal="true" aria-label="安装扩展包">
              <div class="mt-dlg-head">
                <h2>安装扩展包</h2>
                <button
                  type="button"
                  class="mt-modal-close"
                  aria-label="关闭"
                  disabled={installDlg.busy}
                  onClick={() => { installDlg.open = false }}
                >
                  <X size={16} />
                </button>
              </div>
              <div class="mt-dlg-body">
                <label class="mt-field">
                  <span>本地目录或 Git 仓库地址</span>
                  <input
                    value={installDlg.source}
                    placeholder="例如：C:\...\agentgo-extensions 或 https://github.com/.../agentgo-extensions"
                    onInput={(e: Event) => { installDlg.source = (e.target as HTMLInputElement).value }}
                  />
                </label>

                <label class="mt-field">
                  <span>可选子目录（多扩展仓库时填写）</span>
                  <input
                    value={installDlg.subdir}
                    placeholder="例如：extensions/security-guard"
                    onInput={(e: Event) => { installDlg.subdir = (e.target as HTMLInputElement).value }}
                  />
                </label>

                <div class="mt-ext-presets">
                  <span class="mt-ext-presets-label">官方示范扩展子目录快捷填充：</span>
                  <div class="mt-chips">
                    {OFFICIAL_SUBDIRS.map(item => (
                      <button
                        key={item.subdir}
                        type="button"
                        class={['mt-chip', installDlg.subdir === item.subdir && 'on']}
                        onClick={() => { installDlg.subdir = item.subdir }}
                      >
                        {item.label}
                      </button>
                    ))}
                  </div>
                </div>

                {installDlg.error && <p class="mt-field-error">{installDlg.error}</p>}
              </div>
              <div class="mt-dlg-foot">
                <button
                  type="button"
                  class="mt-btn"
                  disabled={installDlg.busy}
                  onClick={() => { installDlg.open = false }}
                >
                  取消
                </button>
                <button
                  type="button"
                  class="mt-btn primary"
                  disabled={installDlg.busy}
                  onClick={() => void submitInstall()}
                >
                  {installDlg.busy ? '安装并加载中…' : '安装并生效'}
                </button>
              </div>
            </div>
          </div>
        )}

        {/* Export Extension Pack Modal */}
        {exportDlg.open && (
          <div
            class="mt-modal-backdrop"
            onMousedown={(e: MouseEvent) => { if (e.target === e.currentTarget && !exportDlg.busy) exportDlg.open = false }}
          >
            <div class="mt-modal sm" role="dialog" aria-modal="true" aria-label="打包导出为扩展包">
              <div class="mt-dlg-head">
                <h2>打包导出为扩展包</h2>
                <button
                  type="button"
                  class="mt-modal-close"
                  aria-label="关闭"
                  disabled={exportDlg.busy}
                  onClick={() => { exportDlg.open = false }}
                >
                  <X size={16} />
                </button>
              </div>
              <div class="mt-dlg-body">
                <label class="mt-field">
                  <span>扩展包 ID（英文小写/连字符）</span>
                  <input
                    value={exportDlg.id}
                    placeholder="my-capability-pack"
                    onInput={(e: Event) => { exportDlg.id = (e.target as HTMLInputElement).value }}
                  />
                </label>
                <label class="mt-field">
                  <span>展示名称</span>
                  <input
                    value={exportDlg.name}
                    placeholder="我的定制能力包"
                    onInput={(e: Event) => { exportDlg.name = (e.target as HTMLInputElement).value }}
                  />
                </label>
                <label class="mt-field">
                  <span>说明</span>
                  <input
                    value={exportDlg.description}
                    onInput={(e: Event) => { exportDlg.description = (e.target as HTMLInputElement).value }}
                  />
                </label>
                <label class="mt-field">
                  <span>附加提示词规则（可选）</span>
                  <textarea
                    rows={2}
                    value={exportDlg.promptContent}
                    placeholder="写入此包启用后注入系统提示词的规则…"
                    onInput={(e: Event) => { exportDlg.promptContent = (e.target as HTMLTextAreaElement).value }}
                  />
                </label>

                {!exportDlg.loading && exportDlg.hub && (
                  <div class="mt-export-pickers">
                    {exportDlg.hub.workflows.length > 0 && (
                      <div class="mt-export-group">
                        <span>包含工作流（{exportDlg.workflowIds.length} 已选）</span>
                        <div class="mt-chips">
                          {exportDlg.hub.workflows.slice(0, 10).map(w => (
                            <button
                              key={w.id}
                              type="button"
                              class={['mt-chip', exportDlg.workflowIds.includes(w.id) && 'on']}
                              onClick={() => toggleListVal(exportDlg.workflowIds, w.id)}
                            >
                              {w.name}
                            </button>
                          ))}
                        </div>
                      </div>
                    )}
                    {exportDlg.hub.apps.length > 0 && (
                      <div class="mt-export-group">
                        <span>包含微应用（{exportDlg.appNames.length} 已选）</span>
                        <div class="mt-chips">
                          {exportDlg.hub.apps.slice(0, 10).map(a => (
                            <button
                              key={a.name}
                              type="button"
                              class={['mt-chip', exportDlg.appNames.includes(a.name) && 'on']}
                              onClick={() => toggleListVal(exportDlg.appNames, a.name)}
                            >
                              {a.name}
                            </button>
                          ))}
                        </div>
                      </div>
                    )}
                    {exportDlg.hub.experts.filter(e => e.source !== 'official').length > 0 && (
                      <div class="mt-export-group">
                        <span>包含自定义专家（{exportDlg.expertIds.length} 已选）</span>
                        <div class="mt-chips">
                          {exportDlg.hub.experts.filter(e => e.source !== 'official').slice(0, 10).map(e => (
                            <button
                              key={e.id}
                              type="button"
                              class={['mt-chip', exportDlg.expertIds.includes(e.id) && 'on']}
                              onClick={() => toggleListVal(exportDlg.expertIds, e.id)}
                            >
                              {e.name}
                            </button>
                          ))}
                        </div>
                      </div>
                    )}
                  </div>
                )}

                <label class="mt-ext-check">
                  <input
                    type="checkbox"
                    checked={exportDlg.installAfter}
                    onChange={(e: Event) => { exportDlg.installAfter = (e.target as HTMLInputElement).checked }}
                  />
                  <span>导出后立即安装并热加载到本地</span>
                </label>

                {exportDlg.error && <p class="mt-field-error">{exportDlg.error}</p>}
              </div>
              <div class="mt-dlg-foot">
                <button type="button" class="mt-btn" disabled={exportDlg.busy} onClick={() => { exportDlg.open = false }}>取消</button>
                <button type="button" class="mt-btn primary" disabled={exportDlg.busy} onClick={() => void submitExport()}>
                  {exportDlg.busy ? '打包中…' : '导出扩展包'}
                </button>
              </div>
            </div>
          </div>
        )}
      </section>
    )
  },
})
