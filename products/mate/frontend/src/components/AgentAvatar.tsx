// The picture for an agent in Work Team: a crown for the management agent, otherwise an icon that fits the
// member's job (read from its name and role), tinted by its id so two members stay apart.
import { defineComponent, type PropType } from 'vue'
import {
  Blocks, Bot, ChartColumn, Code, Crown, Database, FlaskConical, Languages, Megaphone, PenLine, Palette, ShieldCheck, Telescope,
  type LucideIcon,
} from 'lucide-vue-next'
import { MANAGER_KEY, agentIconKey, tintOf, type AgentIconKey } from '../models/teamModel'
import { useTeam } from '../state/useTeam'

const ICONS: Record<AgentIconKey, LucideIcon> = {
  blocks: Blocks, code: Code, shield: ShieldCheck, palette: Palette, flask: FlaskConical, pen: PenLine,
  telescope: Telescope, chart: ChartColumn, megaphone: Megaphone, language: Languages, database: Database, bot: Bot,
}

const GLYPH_SIZE = { sm: 12, md: 15, lg: 22 } as const

export default defineComponent({
  name: 'MateAgentAvatar',
  props: {
    /** MANAGER_KEY or a member's sub-agent id. */
    agentKey: { type: String, required: true },
    /** Used when the member is no longer on the team (an old hand-off record). */
    name: { type: String, default: '' },
    size: { type: String as PropType<'sm' | 'md' | 'lg'>, default: 'md' },
  },
  setup(props) {
    const team = useTeam()
    return () => {
      const size = GLYPH_SIZE[props.size]
      if (props.agentKey === MANAGER_KEY) {
        return <span class={['mt-avatar manager', props.size !== 'md' && props.size]} aria-hidden="true"><Crown size={size} strokeWidth={1.85} /></span>
      }
      const member = team.members.value.find(m => m.id === props.agentKey)
      const Icon = ICONS[agentIconKey(member?.name || props.name, member?.role || '')]
      return <span class={['mt-avatar', props.size !== 'md' && props.size, `t${tintOf(props.agentKey)}`]} aria-hidden="true"><Icon size={size} strokeWidth={1.85} /></span>
    }
  },
})
