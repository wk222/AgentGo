import { defineComponent, onBeforeUnmount, ref, type PropType } from 'vue'
import { wailsCall } from '../../../shared/wails'
import { confirmDialog, notify } from '../../../shared/ui/notify'
import { branchLabel, filterBranches, normalizeBranches, preflight, type BranchItem, type BranchList } from '../branchModel'

// 状态栏上的分支名：点开列出本地分支，点一个就切换。
//
// 切换前的检查在 branchModel.preflight：有没保存的文件直接拦住；有未提交改动先确认。
// git 自己拒绝时，把它的原话给用户看，不翻译、不吞掉。
export const BranchSwitcher = defineComponent({
  name: 'BranchSwitcher',
  props: {
    gitBranch: { type: String, default: '' },
    /** 编辑器里还没保存的文件数。 */
    dirtyTabs: { type: Number, default: 0 },
    itemStyle: { type: Object as PropType<Record<string, string>>, default: () => ({}) },
  },
  emits: ['switched'],
  setup(props, { emit }) {
    const open = ref(false)
    const loading = ref(false)
    const error = ref('')
    const list = ref<BranchList>({ current: '', detached: false, items: [] })
    const changedFiles = ref(0)
    const query = ref('')
    const busy = ref('')
    const root = ref<HTMLElement | null>(null)

    const onDocDown = (e: MouseEvent) => {
      if (root.value && !root.value.contains(e.target as Node)) close()
    }
    const close = () => {
      open.value = false
      document.removeEventListener('mousedown', onDocDown)
    }
    onBeforeUnmount(() => document.removeEventListener('mousedown', onDocDown))

    const load = async () => {
      loading.value = true
      error.value = ''
      try {
        const [br, st] = await Promise.all([
          wailsCall('WorkspaceGitBranches'),
          wailsCall('WorkspaceGitStatus').catch(() => null),
        ])
        if (br?.success === false) throw new Error(String(br.error || '读取分支失败'))
        list.value = normalizeBranches(br?.current, br?.branches)
        const n = (a: unknown) => (Array.isArray(a) ? a.length : 0)
        changedFiles.value = st && st.success !== false ? n(st.staged) + n(st.unstaged) + n(st.untracked) : 0
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
      } finally {
        loading.value = false
      }
    }

    const toggle = () => {
      if (open.value) { close(); return }
      open.value = true
      query.value = ''
      document.addEventListener('mousedown', onDocDown)
      void load()
    }

    const pick = async (b: BranchItem) => {
      if (busy.value) return
      const pre = preflight(b, props.dirtyTabs, changedFiles.value)
      if (pre.blocked) { notify.error(pre.blocked); return }
      if (pre.confirm) {
        const ok = await confirmDialog(pre.confirm, { title: `切换到 ${b.name}`, okText: '继续切换' })
        if (!ok) return
      }
      busy.value = b.name
      try {
        const r = await wailsCall('WorkspaceGitCheckout', b.name)
        if (r?.success === false) {
          const said = String(r.output || r.error || '').trim()
          throw new Error(said ? said.slice(0, 400) : '切换失败')
        }
        notify.success(`已切换到 ${b.name}`)
        close()
        emit('switched', b.name)
      } catch (e) {
        notify.error('切换失败：' + (e instanceof Error ? e.message : String(e)))
      } finally {
        busy.value = ''
      }
    }

    return () => {
      const shown = filterBranches(list.value.items, query.value)
      return (
        <div ref={root} style={{ position: 'relative' }}>
          <div
            style={{ ...props.itemStyle, backgroundColor: open.value ? 'var(--accent-bg, rgba(56,189,248,0.15))' : 'transparent' }}
            onClick={toggle}
            title={`当前分支：${props.gitBranch || '未知'}（点击切换）`}
          >
            <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <line x1="6" y1="3" x2="6" y2="15" />
              <circle cx="18" cy="6" r="3" />
              <circle cx="6" cy="18" r="3" />
              <path d="M18 9a9 9 0 0 1-9 9" />
            </svg>
            <span>{branchLabel(open.value ? list.value.current : props.gitBranch, open.value && list.value.detached)}</span>
          </div>

          {open.value && (
            <div
              role="listbox"
              style={{
                position: 'absolute', left: 0, bottom: '28px', width: '260px', maxHeight: '320px',
                display: 'flex', flexDirection: 'column', zIndex: 50,
                background: 'var(--surface-2, #1f1f23)', border: '1px solid var(--border, rgba(255,255,255,0.14))',
                borderRadius: '8px', boxShadow: '0 8px 24px rgba(0,0,0,0.35)', overflow: 'hidden',
              }}
            >
              <input
                autofocus
                placeholder="搜索本地分支…"
                value={query.value}
                onInput={(e: Event) => { query.value = (e.target as HTMLInputElement).value }}
                style={{
                  border: 0, borderBottom: '1px solid var(--border-subtle, rgba(255,255,255,0.1))', outline: 'none',
                  background: 'transparent', color: 'var(--text, #e8e8ea)', padding: '8px 10px', fontSize: '12px',
                }}
              />
              <div style={{ overflowY: 'auto', padding: '4px' }}>
                {loading.value && <div style={{ padding: '8px', fontSize: '12px', color: 'var(--text-dim)' }}>读取中…</div>}
                {error.value && <div style={{ padding: '8px', fontSize: '12px', color: '#c4574d' }}>{error.value}</div>}
                {!loading.value && !error.value && shown.length === 0 && (
                  <div style={{ padding: '8px', fontSize: '12px', color: 'var(--text-dim)' }}>没有匹配的本地分支</div>
                )}
                {shown.map(b => (
                  <div
                    key={b.name}
                    role="option"
                    aria-selected={b.current}
                    onClick={() => void pick(b)}
                    title={b.elsewhere ? '在另一个 worktree 里被检出，这里切不过去' : b.name}
                    style={{
                      display: 'flex', alignItems: 'center', gap: '6px', padding: '5px 8px', borderRadius: '5px', fontSize: '12px',
                      cursor: b.elsewhere || b.current ? 'default' : 'pointer',
                      opacity: b.elsewhere ? 0.5 : 1,
                      color: b.current ? 'var(--accent, #38BDF8)' : 'var(--text, #e8e8ea)',
                    }}
                  >
                    <span style={{ width: '12px' }}>{b.current ? '✓' : ''}</span>
                    <span style={{ flex: 1, minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{b.name}</span>
                    {busy.value === b.name && <span style={{ color: 'var(--text-dim)' }}>切换中…</span>}
                    {b.elsewhere && <span style={{ color: 'var(--text-dim)', fontSize: '10px' }}>其他 worktree</span>}
                  </div>
                ))}
              </div>
              {changedFiles.value > 0 && (
                <div style={{ padding: '6px 10px', fontSize: '11px', color: '#c58b3a', borderTop: '1px solid var(--border-subtle, rgba(255,255,255,0.1))' }}>
                  工作区有 {changedFiles.value} 个未提交的改动，切换前会再确认
                </div>
              )}
            </div>
          )}
        </div>
      )
    }
  },
})
