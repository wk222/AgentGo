// Workspace File Browser tab for Mate's right-side Context Dock:
// browse folders, preview Word/Excel/PPT/PDF/Markdown/Code/Images inline, and 1-click @ reference into Composer.
import { computed, defineComponent, onMounted, ref, watch } from 'vue'
import { AtSign, ChevronRight, Eye, EyeOff, Folder, FolderOpen, RefreshCw, Search } from 'lucide-vue-next'
import { formatBytes } from '@agentgo/features/settings/usageModel'
import { notify } from '@agentgo/shared/ui/notify'
import { wailsCall } from '@agentgo/shared/wails'
import { useWorkspace } from '@agentgo/stores/useWorkspace'
import { fileKind } from '../models/artifactsModel'
import { breadcrumbsOf, normalizeWorkspaceEntries, toWorkspacePreviewRecord, visibleEntries, type FileEntry } from '../models/filesModel'
import { useComposer } from '../state/useComposer'
import { useMate } from '../state/useMate'
import { pickWorkspaceFolder } from '../state/workspaceActions'
import PreviewPane from './PreviewPane'

export default defineComponent({
  name: 'MateFilesTab',
  setup() {
    const ws = useWorkspace()
    const mate = useMate()
    const composer = useComposer()

    const relDir = ref('')
    const entries = ref<FileEntry[]>([])
    const loading = ref(false)
    const error = ref('')
    const query = ref('')
    const showHidden = ref(false)

    const rootPath = computed(() => ws.info.value?.root || '')
    const folderLabel = computed(() => ws.info.value?.name || (rootPath.value ? rootPath.value.split(/[\\/]/).filter(Boolean).pop() || rootPath.value : '选择工作文件夹'))

    const load = async (dir = relDir.value) => {
      if (!rootPath.value) {
        entries.value = []
        return
      }
      loading.value = true
      error.value = ''
      try {
        const raw = await wailsCall('ListWorkspaceDir', dir)
        entries.value = normalizeWorkspaceEntries(raw, dir, rootPath.value)
      } catch (e: any) {
        error.value = `读不到目录内容：${e?.message || e}`
      } finally {
        loading.value = false
      }
    }

    onMounted(() => { void load('') })
    watch(rootPath, () => {
      relDir.value = ''
      mate.ui.filePreview = null
      void load('')
    })

    const enterDir = (nextRel: string) => {
      relDir.value = nextRel
      query.value = ''
      mate.ui.filePreview = null
      void load(nextRel)
    }

    const openFile = (entry: FileEntry) => {
      mate.ui.filePreview = toWorkspacePreviewRecord(entry)
    }

    const referencePath = (fullPath: string) => {
      composer.addPath(fullPath)
      composer.focus()
      notify.success('已添加到输入框引用')
    }

    const shown = computed(() => visibleEntries(entries.value, query.value, showHidden.value))
    const crumbs = computed(() => breadcrumbsOf(relDir.value))

    return () => {
      if (mate.ui.filePreview) {
        const fp = mate.ui.filePreview
        return (
          <PreviewPane
            record={fp}
            onBack={() => { mate.ui.filePreview = null }}
            onReference={() => referencePath(fp.path)}
          />
        )
      }

      if (!rootPath.value) {
        return (
          <div class="mt-empty">
            <FolderOpen size={28} strokeWidth={1.5} />
            <p>还没有选定工作文件夹</p>
            <span>选一个文件夹后，你可以在这里浏览和预览文档，也能一键引用给搭档处理。</span>
            <button type="button" class="mt-btn primary" onClick={() => { void pickWorkspaceFolder() }}>
              <Folder size={13} />选择文件夹
            </button>
          </div>
        )
      }

      return (
        <div class="mt-files">
          <div class="mt-files-head">
            <button type="button" class="mt-files-root" title={rootPath.value} onClick={() => { void pickWorkspaceFolder() }}>
              <Folder size={14} />
              <span>{folderLabel.value}</span>
            </button>
            <div class="mt-files-tools">
              <button
                type="button"
                class={['mt-icon-btn', showHidden.value && 'on']}
                title={showHidden.value ? '隐藏系统文件夹与隐藏文件' : '显示隐藏文件夹'}
                aria-label={showHidden.value ? '隐藏系统文件夹' : '显示隐藏文件夹'}
                onClick={() => { showHidden.value = !showHidden.value }}
              >
                {showHidden.value ? <Eye size={15} /> : <EyeOff size={15} />}
              </button>
              <button type="button" class="mt-icon-btn" title="刷新目录" aria-label="刷新目录" onClick={() => { void load(relDir.value) }}>
                <RefreshCw size={15} class={loading.value ? 'mt-spin' : ''} />
              </button>
            </div>
          </div>

          <div class="mt-files-sub">
            {crumbs.value.length > 1 && (
              <nav class="mt-files-crumbs" aria-label="目录路径">
                {crumbs.value.map((c, idx) => (
                  <>
                    {idx > 0 && <ChevronRight size={12} class="mt-files-sep" aria-hidden="true" />}
                    <button
                      key={c.relPath || 'root'}
                      type="button"
                      class={['mt-files-crumb', idx === crumbs.value.length - 1 && 'active']}
                      onClick={() => enterDir(c.relPath)}
                    >
                      {c.label}
                    </button>
                  </>
                ))}
              </nav>
            )}
            <label class="mt-files-search">
              <Search size={13} />
              <input
                value={query.value}
                placeholder="筛选当前目录文件名"
                aria-label="筛选当前目录文件名"
                onInput={(e: Event) => { query.value = (e.target as HTMLInputElement).value }}
              />
            </label>
          </div>

          {error.value ? (
            <p class="mt-files-err" role="alert">{error.value}</p>
          ) : shown.value.length === 0 ? (
            <div class="mt-files-empty">{loading.value ? '正在读取目录…' : query.value ? '没有找到匹配的文件' : '这个文件夹是空的'}</div>
          ) : (
            <ul class="mt-files-list">
              {shown.value.map(entry => {
                if (entry.isDir) {
                  return (
                    <li key={entry.relPath} class="mt-files-row dir">
                      <button type="button" class="mt-files-main" onClick={() => enterDir(entry.relPath)}>
                        <Folder size={15} class="mt-files-dir-icon" />
                        <span class="mt-files-name" title={entry.name}>{entry.name}</span>
                        <ChevronRight size={14} class="mt-files-chevron" />
                      </button>
                    </li>
                  )
                }
                const kind = fileKind(entry.name)
                return (
                  <li key={entry.relPath} class="mt-files-row">
                    <button type="button" class="mt-files-main" title={`预览 ${entry.name}`} onClick={() => openFile(entry)}>
                      <span class={['mt-ftype', 'xs', kind.kind]} aria-hidden="true">{kind.label}</span>
                      <span class="mt-files-name">{entry.name}</span>
                      <span class="mt-files-size">{formatBytes(entry.size)}</span>
                    </button>
                    <button
                      type="button"
                      class="mt-icon-btn mt-files-ref"
                      title="引用到输入框"
                      aria-label={`引用 ${entry.name}`}
                      onClick={() => referencePath(entry.path)}
                    >
                      <AtSign size={14} />
                    </button>
                  </li>
                )
              })}
            </ul>
          )}
        </div>
      )
    }
  },
})
