// 侧栏顶部的项目切换器：当前项目名 + 下拉（切到别的项目 / 添加项目）。
//
// 切换走 useProjects().open —— 后端连工作区一起切，忙时会拒绝并说明谁占着。移除和改名
// 暂不放在这里：当前项目本来就不能移除，其余的等有人真的需要再加。
import { computed, defineComponent, onMounted, ref } from 'vue'
import { ChevronDown, Folder, Plus } from 'lucide-vue-next'
import { useProjects, type ProjectRow } from '@agentgo/stores/useProjects'
import { wailsCall } from '@agentgo/shared/wails'
import { notify } from '@agentgo/shared/ui/notify'
import { MenuDivider, MenuItem, Popover } from './Popover'

export default defineComponent({
  name: 'ProjectSwitcher',
  setup() {
    const projects = useProjects()
    const open = ref(false)

    const active = computed(() => projects.projects.value.find(p => p.id === projects.activeId.value) || null)
    const label = computed(() => active.value?.name || active.value?.root || '未归属项目')

    onMounted(() => { void projects.refresh() })

    const choose = async (p: ProjectRow) => {
      open.value = false
      if (p.id === projects.activeId.value) return
      if (!(await projects.open(p.id))) notify.error(projects.error.value || '没能切换到这个项目')
    }

    const add = async () => {
      open.value = false
      try {
        const r = await wailsCall('SelectWorkspaceDirectory')
        if (r?.cancelled) return
        if (!r?.success || !r.path) {
          notify.info(r?.error ? String(r.error) : '这个环境不能打开文件夹选择窗口')
          return
        }
        const p = await projects.add(String(r.path))
        if (!p) {
          notify.error(projects.error.value || '没能添加这个项目')
          return
        }
        if (p.id === projects.activeId.value) return
        if (!(await projects.open(p.id))) notify.error(projects.error.value || '没能切换到这个项目')
      } catch (e) {
        notify.error(`没能打开文件夹选择窗口：${(e as Error)?.message || e}`)
      }
    }

    return () => {
      // 没有项目（老库、插件没起来）就不多这一行。
      if (projects.projects.value.length === 0) return null
      return (
        <Popover open={open.value} placement="bottom" align="start" width={300} onClose={() => { open.value = false }}>
          {{
            trigger: () => (
              <button
                type="button"
                class="mt-proj"
                title={active.value?.root || '当前项目'}
                aria-haspopup="menu"
                aria-expanded={open.value}
                onClick={() => { open.value = !open.value }}
              >
                <Folder size={14} />
                <span class="mt-proj-name">{label.value}</span>
                <ChevronDown size={13} />
              </button>
            ),
            default: () => (
              <>
                {projects.projects.value.map(p => (
                  <MenuItem
                    key={p.id}
                    label={p.name || p.root}
                    hint={p.root}
                    title={p.root}
                    selected={p.id === projects.activeId.value}
                    onSelect={() => { void choose(p) }}
                  >
                    {{ icon: () => <Folder size={15} /> }}
                  </MenuItem>
                ))}
                <MenuDivider />
                <MenuItem label="添加项目…" hint="选一个文件夹登记为项目并切换过去" onSelect={() => { void add() }}>
                  {{ icon: () => <Plus size={15} /> }}
                </MenuItem>
              </>
            ),
          }}
        </Popover>
      )
    }
  },
})
