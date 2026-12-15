// 侧栏的「运行中」：此刻在替用户干的活和等着他决定的事，按项目分组给个数。
// 没有东西在跑就不占位置。
import { computed, defineComponent, onMounted, onUnmounted, ref } from 'vue'
import { Activity, ChevronDown } from 'lucide-vue-next'
import { groupByProject } from '@agentgo/stores/runningWorkModel'
import { useRunningWork } from '@agentgo/stores/useRunningWork'
import { MenuItem, Popover } from './Popover'

export default defineComponent({
  name: 'RunningProjects',
  setup() {
    const running = useRunningWork()
    const open = ref(false)

    onMounted(() => running.start())
    onUnmounted(() => running.stop())

    const groups = computed(() => groupByProject(running.work.value.items))
    const total = computed(() => running.work.value.items.length)

    return () => {
      if (total.value === 0) return null
      return (
        <Popover open={open.value} placement="bottom" align="start" width={300} onClose={() => { open.value = false }}>
          {{
            trigger: () => (
              <button
                type="button"
                class="mt-proj"
                title="此刻在跑的活和等着你的事，按项目分组"
                aria-haspopup="menu"
                aria-expanded={open.value}
                onClick={() => { open.value = !open.value }}
              >
                <Activity size={14} />
                <span class="mt-proj-name">运行中 · {total.value}</span>
                <ChevronDown size={13} />
              </button>
            ),
            default: () => (
              <>
                {groups.value.map(g => (
                  <MenuItem key={g.key || 'unbound'} label={g.name || '未归属'} hint={`${g.items.length} 项`} />
                ))}
              </>
            ),
          }}
        </Popover>
      )
    }
  },
})
