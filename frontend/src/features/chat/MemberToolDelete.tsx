// 成员自制工具的删除入口。两个形态：已批准的“造工具”审批卡上的小按钮（工具还在才出现），
// 以及团队面板的工具列表里按名字删。删除前一律二次确认。
import { defineComponent, onMounted, PropType, watch } from 'vue'
import type { MemberTool } from '../../shared/ipc/types'
import { createdMemberTool } from './toolMakingModel'
import { deleteMemberTool, memberTools, refreshMemberTools } from './memberTools'

export const MemberToolDeleteButton = defineComponent({
  name: 'MemberToolDeleteButton',
  props: { tool: { type: Object as PropType<MemberTool>, required: true } },
  setup(props) {
    return () => (
      <button
        type="button"
        class="member-tool-delete"
        title={`删除「${props.tool.name}」`}
        onClick={(e: MouseEvent) => { e.stopPropagation(); void deleteMemberTool(props.tool) }}
      >
        删除工具
      </button>
    )
  },
})

/** 已批准的造工具审批卡上的删除按钮：它造出的工具还在，才露出来。 */
export const CreatedToolDelete = defineComponent({
  name: 'CreatedToolDelete',
  props: {
    toolName: { type: String, default: undefined },
    args: { type: String, default: undefined },
    // 对话里的消息数。批准的那一刻工具还没造出来，成员接着做完、汇报追加进对话时才有，所以每次变化都重新取一遍。
    tick: { type: Number, default: 0 },
  },
  setup(props) {
    onMounted(() => { void refreshMemberTools() })
    watch(() => props.tick, () => { void refreshMemberTools() })
    return () => {
      const tool = createdMemberTool(props.toolName, props.args, memberTools.list)
      return tool ? <MemberToolDeleteButton tool={tool} /> : null
    }
  },
})
