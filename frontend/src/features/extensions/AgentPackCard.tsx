import { defineComponent, onMounted, ref } from 'vue'
import { Download, LoaderCircle, Package, Upload } from 'lucide-vue-next'
import { wailsCall } from '../../shared/wails'
import { confirmDialog, notify } from '../../shared/ui/notify'
import {
  defaultTitle, emptySelection, exportSummary, groupItems, hasExecutable, hasSelection,
  importRiskText, importSummary, kindLabel, selectionCount, toggleItem,
  type PackImportResult, type PackItem, type PackManifest, type PackSelection,
} from './agentPackModel'
import './agentpack.css'

// 分享包：把工作流 / 动态工具 / 内部应用打成一个 .agentpack 带走，或在另一台机器上装回来。
//
// 后端 ExportAgentPack / InspectAgentPack / ImportAgentPack 早就实现了，前端一直没有入口，
// 用户只能让模型去调工具。这里补上用户自己的入口。
//
// 安全上的一条硬规则：包里带可执行代码时，导入必须先预览、再让人看清要装什么才能确认。
// 后端用 need_confirm 表达这件事，界面把它当成一次正常的预览，不是错误。
export default defineComponent({
  name: 'AgentPackCard',
  setup() {
    const workflows = ref<Array<{ id: string; name: string }>>([])
    const apps = ref<string[]>([])
    const selection = ref<PackSelection>(emptySelection())
    const title = ref('')
    const manualTool = ref('')

    const loadingList = ref(true)
    const busy = ref(false)
    const error = ref('')

    const inspectPath = ref('')
    const manifest = ref<PackManifest | null>(null)
    const inspecting = ref(false)
    const importing = ref(false)
    const importResult = ref<PackImportResult | null>(null)

    const loadChoices = async () => {
      loadingList.value = true
      try {
        const wf = await wailsCall('ListWorkflows')
        workflows.value = (Array.isArray(wf) ? wf : [])
          .map((w: any) => ({ id: String(w?.id || w?.name || ''), name: String(w?.name || w?.id || '') }))
          .filter(w => w.id)
      } catch { workflows.value = [] }
      try {
        const list = await wailsCall('ListInnerApps', 200)
        apps.value = (Array.isArray(list) ? list : [])
          .map((a: any) => String(a?.name || a?.id || ''))
          .filter(Boolean)
      } catch { apps.value = [] }
      loadingList.value = false
    }

    onMounted(() => { void loadChoices() })

    const toggle = (kind: keyof PackSelection, name: string) => {
      selection.value = { ...selection.value, [kind]: toggleItem(selection.value[kind], name) }
    }

    const addManualTool = () => {
      const v = manualTool.value.trim()
      if (!v) return
      selection.value = { ...selection.value, tools: toggleItem(selection.value.tools, v) }
      manualTool.value = ''
    }

    const doExport = async () => {
      if (busy.value || !hasSelection(selection.value)) return
      busy.value = true
      error.value = ''
      try {
        const res = await wailsCall(
          'ExportAgentPack',
          title.value.trim() || defaultTitle(selectionCount(selection.value)),
          selection.value.workflows,
          selection.value.tools,
          selection.value.innerapps,
          '', // 后端决定存放位置
        )
        if (res?.success === false) throw new Error(String(res.error || '导出失败'))
        const items = Array.isArray(res?.items) ? (res.items as PackItem[]) : []
        notify.success(exportSummary(String(res?.path || ''), items))
        selection.value = emptySelection()
        title.value = ''
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
      } finally {
        busy.value = false
      }
    }

    const doInspect = async () => {
      const p = inspectPath.value.trim()
      if (!p || inspecting.value) return
      inspecting.value = true
      error.value = ''
      manifest.value = null
      importResult.value = null
      try {
        const res = await wailsCall('InspectAgentPack', p)
        if (res?.success === false) throw new Error(String(res.error || '这个文件读不出来'))
        manifest.value = (res?.manifest || null) as PackManifest | null
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
      } finally {
        inspecting.value = false
      }
    }

    const doImport = async (confirm: boolean) => {
      const p = inspectPath.value.trim()
      if (!p || importing.value) return
      const exe = hasExecutable(manifest.value?.items)
      if (confirm && exe) {
        // 带代码的包：再问一次，说清楚要在这台机器上运行。
        const ok = await confirmDialog(importRiskText(manifest.value, true), {
          title: '这个包含可执行代码',
          okText: '仍然安装',
          danger: true,
        })
        if (!ok) return
      }
      importing.value = true
      error.value = ''
      try {
        const res = await wailsCall('ImportAgentPack', p, confirm, false)
        if (res?.success === false) throw new Error(String(res.error || '导入失败'))
        const result = (res?.result || null) as PackImportResult | null
        importResult.value = result
        if (result?.need_confirm) {
          // 后端要求先确认：停在这里，不自动重试。
          notify.warning(result.message || '这个包需要你确认后才能安装。')
        } else {
          notify.success(importSummary(result))
          await loadChoices()
        }
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
      } finally {
        importing.value = false
      }
    }

    return () => {
      const selected = selectionCount(selection.value)
      const groups = groupItems(manifest.value?.items)
      const exe = hasExecutable(manifest.value?.items)
      return (
        <section class="settings-surface agentpack-card">
          <div class="settings-surface-heading">
            <div>
              <h3>分享包</h3>
              <p>
                把工作流、动态工具、内部应用打成一个 .agentpack 文件带走，或在另一台机器上装回来。
                带可执行代码的包在安装前会先让你看清楚它要装什么。
              </p>
            </div>
          </div>

          {error.value && <div class="agentpack-error">{error.value}</div>}

          {/* 导出 */}
          <div class="agentpack-block">
            <div class="agentpack-block-head">
              <Download size={14} />
              <span>打包导出</span>
              {selected > 0 && <span class="agentpack-count">已选 {selected} 项</span>}
            </div>

            {loadingList.value ? (
              <div class="agentpack-loading"><LoaderCircle size={14} class="spin" /> 正在读取可打包的内容…</div>
            ) : (
              <>
                {workflows.value.length > 0 && (
                  <div class="agentpack-group">
                    <div class="agentpack-group-title">工作流（{workflows.value.length}）</div>
                    <div class="agentpack-checks">
                      {workflows.value.map(w => (
                        <label key={w.id} class="agentpack-check">
                          <input
                            type="checkbox"
                            checked={selection.value.workflows.includes(w.id)}
                            onChange={() => toggle('workflows', w.id)}
                          />
                          <span>{w.name || w.id}</span>
                        </label>
                      ))}
                    </div>
                  </div>
                )}

                {apps.value.length > 0 && (
                  <div class="agentpack-group">
                    <div class="agentpack-group-title">内部应用（{apps.value.length}）</div>
                    <div class="agentpack-checks">
                      {apps.value.map(a => (
                        <label key={a} class="agentpack-check">
                          <input
                            type="checkbox"
                            checked={selection.value.innerapps.includes(a)}
                            onChange={() => toggle('innerapps', a)}
                          />
                          <span class="mono">{a}</span>
                        </label>
                      ))}
                    </div>
                  </div>
                )}

                <div class="agentpack-group">
                  <div class="agentpack-group-title">动态工具</div>
                  <div class="agentpack-inline">
                    <input
                      class="agentpack-input mono"
                      value={manualTool.value}
                      placeholder="工具名，回车加入"
                      onInput={(e) => { manualTool.value = (e.target as HTMLInputElement).value }}
                      onKeydown={(e) => { if (e.key === 'Enter') { e.preventDefault(); addManualTool() } }}
                    />
                    <button type="button" class="agentpack-btn" onClick={addManualTool} disabled={!manualTool.value.trim()}>
                      加入
                    </button>
                  </div>
                  {selection.value.tools.length > 0 && (
                    <div class="agentpack-chips">
                      {selection.value.tools.map(t => (
                        <button
                          key={t}
                          type="button"
                          class="agentpack-chip"
                          title="点击移除"
                          onClick={() => toggle('tools', t)}
                        >
                          {t} ×
                        </button>
                      ))}
                    </div>
                  )}
                  <p class="agentpack-hint">
                    动态工具清单只在对话里可查（让模型列一下），这里手工填名字。
                  </p>
                </div>

                <div class="agentpack-inline agentpack-export">
                  <input
                    class="agentpack-input"
                    value={title.value}
                    placeholder={`标题（可空，默认「${defaultTitle(selected)}」）`}
                    onInput={(e) => { title.value = (e.target as HTMLInputElement).value }}
                  />
                  <button
                    type="button"
                    class="agentpack-btn primary"
                    disabled={busy.value || selected === 0}
                    onClick={() => void doExport()}
                  >
                    {busy.value ? <LoaderCircle size={13} class="spin" /> : <Package size={13} />}
                    导出
                  </button>
                </div>
              </>
            )}
          </div>

          {/* 导入 */}
          <div class="agentpack-block">
            <div class="agentpack-block-head">
              <Upload size={14} />
              <span>查看并安装</span>
            </div>

            <div class="agentpack-inline">
              <input
                class="agentpack-input mono"
                value={inspectPath.value}
                placeholder=".agentpack 文件路径"
                onInput={(e) => { inspectPath.value = (e.target as HTMLInputElement).value }}
                onKeydown={(e) => { if (e.key === 'Enter') { e.preventDefault(); void doInspect() } }}
              />
              <button
                type="button"
                class="agentpack-btn"
                disabled={inspecting.value || !inspectPath.value.trim()}
                onClick={() => void doInspect()}
              >
                {inspecting.value ? <LoaderCircle size={13} class="spin" /> : null}
                查看
              </button>
            </div>

            {manifest.value && (
              <div class="agentpack-preview">
                <div class="agentpack-preview-head">
                  <strong>{manifest.value.title || '（无标题）'}</strong>
                  {manifest.value.created_at ? (
                    <span class="agentpack-when">
                      {new Date(manifest.value.created_at * 1000).toLocaleDateString()}
                    </span>
                  ) : null}
                </div>
                <p class={['agentpack-risk', exe && 'risky']}>{importRiskText(manifest.value, exe)}</p>

                {groups.map(g => (
                  <div key={g.kind} class="agentpack-group">
                    <div class="agentpack-group-title">{g.label}（{g.items.length}）</div>
                    <ul class="agentpack-items">
                      {g.items.map(it => (
                        <li key={it.name}>
                          <span class="mono">{it.name}</span>
                          {it.executable && <span class="agentpack-tag">可执行</span>}
                          {it.description && <span class="agentpack-desc">{it.description}</span>}
                        </li>
                      ))}
                    </ul>
                  </div>
                ))}

                <div class="agentpack-inline agentpack-import-actions">
                  <button
                    type="button"
                    class="agentpack-btn primary"
                    disabled={importing.value}
                    onClick={() => void doImport(true)}
                  >
                    {importing.value ? <LoaderCircle size={13} class="spin" /> : null}
                    安装
                  </button>
                </div>
              </div>
            )}

            {importResult.value && !importResult.value.need_confirm && (
              <div class="agentpack-result">
                <p>{importSummary(importResult.value)}</p>
                {Array.isArray(importResult.value.installed) && importResult.value.installed.length > 0 && (
                  <ul class="agentpack-items">
                    {importResult.value.installed.map(it => (
                      <li key={`ok-${it.type}-${it.name}`}>
                        <span class="agentpack-tag ok">{kindLabel(it.type)}</span>
                        <span class="mono">{it.name}</span>
                      </li>
                    ))}
                  </ul>
                )}
                {Array.isArray(importResult.value.skipped) && importResult.value.skipped.length > 0 && (
                  <ul class="agentpack-items">
                    {importResult.value.skipped.map(it => (
                      <li key={`skip-${it.type}-${it.name}`}>
                        <span class="agentpack-tag skip">跳过</span>
                        <span class="mono">{it.name}</span>
                        <span class="agentpack-desc">{it.reason || ''}</span>
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            )}
          </div>
        </section>
      )
    }
  },
})
