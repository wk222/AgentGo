// 状态栏切换分支的纯逻辑。
//
// 后端语义（internal/workspace/git.go，已读代码）：
//   - WorkspaceGitBranches() -> {success, current, branches[]}，来自 `git branch --list --no-color`：
//       只有本地分支；没有 `*` 行时 current 缺省是 "main"；
//       分离头指针时那一行是 "(HEAD detached at abc123)"，它不是可切换的分支名；
//       在别的 worktree 里检出的分支行首是 "+ "，直接 checkout 会失败。
//   - WorkspaceGitCheckout(branch) -> {success, output, error}，就是 `git checkout <branch>`，
//       有会被覆盖的未提交改动时 git 自己会拒绝，原话放在 output / error 里。
//
// 另有两件界面这边的事：
//   - 编辑器里还有没保存的文件时不许切：切完磁盘内容变了，之后一保存就会把旧分支的版本写回新分支。
//   - 工作区有未提交改动时，git 可能拒绝，也可能把改动带到新分支——先问一句。

export interface BranchItem {
  name: string
  current: boolean
  /** 在别的 worktree 里被检出，这里切不过去。 */
  elsewhere: boolean
}

export interface BranchList {
  /** 当前所在；分离头指针时为空串。 */
  current: string
  detached: boolean
  items: BranchItem[]
}

export function normalizeBranches(current: unknown, branches: unknown): BranchList {
  const cur = String(current || '').trim()
  const detached = cur.startsWith('(')
  const seen = new Set<string>()
  const items: BranchItem[] = []
  for (const raw of Array.isArray(branches) ? branches : []) {
    let name = String(raw || '').trim()
    if (!name) continue
    let elsewhere = false
    if (name.startsWith('+ ')) { elsewhere = true; name = name.slice(2).trim() }
    if (!name || name.startsWith('(')) continue // 分离头指针那一行，不是分支
    if (seen.has(name)) continue
    seen.add(name)
    items.push({ name, current: !detached && name === cur, elsewhere })
  }
  // 当前分支在最前，其余按名字。
  items.sort((a, b) => (a.current === b.current ? a.name.localeCompare(b.name) : a.current ? -1 : 1))
  return { current: detached ? '' : cur, detached, items }
}

export function filterBranches(items: BranchItem[], query: string): BranchItem[] {
  const q = query.trim().toLowerCase()
  return q ? items.filter(b => b.name.toLowerCase().includes(q)) : items
}

export interface Preflight {
  /** 非空 = 不许切，文字是原因。 */
  blocked: string
  /** 非空 = 允许，但要先让用户确认这句话。 */
  confirm: string
}

export function preflight(target: BranchItem, dirtyTabs: number, changedFiles: number): Preflight {
  if (target.current) return { blocked: '已经在这个分支上', confirm: '' }
  if (target.elsewhere) return { blocked: '这个分支在另一个 worktree 里被检出，这里切不过去', confirm: '' }
  if (dirtyTabs > 0) {
    return { blocked: `有 ${dirtyTabs} 个文件还没保存。请先保存或关闭：切换后磁盘内容会变，之后保存会把旧分支的内容写回来`, confirm: '' }
  }
  if (changedFiles > 0) {
    return {
      blocked: '',
      confirm: `工作区有 ${changedFiles} 个未提交的改动。git 可能拒绝切换，也可能把这些改动带到「${target.name}」上。`,
    }
  }
  return { blocked: '', confirm: '' }
}

/** 状态栏上显示的文字。分离头指针时说清楚，别显示一个假的分支名。 */
export function branchLabel(current: string, detached: boolean): string {
  if (detached) return '分离的 HEAD'
  return current || 'git'
}
