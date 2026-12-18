// The title at the top of the sidebar, as a switch: Work Partner (one assistant) or Work Team (a management agent
// with a team). Choosing starts a fresh task in the chosen mode; the tasks of the other mode stay where they were.
import { defineComponent, ref } from 'vue'
import { ChevronDown, User, Users } from 'lucide-vue-next'
import { featureOn, product } from '../product'
import { useMate, type WorkMode } from '../state/useMate'
import { useMateChat, useTaskActions } from '../state/mateChat'
import BrandMark from './BrandMark'
import { MenuItem, Popover } from './Popover'

const TEAM_TITLE = 'Work Team'

export default defineComponent({
  name: 'MateWorkModeSwitch',
  setup() {
    const mate = useMate()
    const actions = useTaskActions(useMateChat())
    const open = ref(false)

    const choose = (mode: WorkMode) => {
      open.value = false
      if (mate.ui.workMode === mode) return
      mate.setWorkMode(mode)
      actions.startNew()
    }

    return () => {
      const team = mate.ui.workMode === 'team'
      const title = team ? TEAM_TITLE : product.productName
      // Without the team feature the title is plain, as before.
      if (!featureOn('team')) {
        return (
          <div class="mt-brand">
            <BrandMark size="sm" />
            <span class="mt-brand-name">{product.productName}</span>
          </div>
        )
      }
      return (
        <Popover open={open.value} placement="bottom" align="start" width={268} onClose={() => { open.value = false }}>
          {{
            trigger: () => (
              <button
                type="button"
                class={['mt-brand mt-mode-trigger', open.value && 'open']}
                aria-haspopup="menu"
                aria-expanded={open.value}
                title="切换工作方式"
                onClick={() => { open.value = !open.value }}
              >
                <BrandMark size="sm" />
                <span class="mt-brand-name">{title}</span>
                <ChevronDown size={14} class="mt-mode-caret" />
              </button>
            ),
            default: () => (
              <>
                <MenuItem label={product.productName} hint="你的个人 AI 助手" selected={!team} onSelect={() => choose('partner')}>
                  {{ icon: () => <User size={15} /> }}
                </MenuItem>
                <MenuItem label={`${TEAM_TITLE}  Beta`} hint="构建你的专属 AI 团队：团队助理拆任务、派活、汇总" selected={team} onSelect={() => choose('team')}>
                  {{ icon: () => <Users size={15} /> }}
                </MenuItem>
              </>
            ),
          }}
        </Popover>
      )
    }
  },
})
