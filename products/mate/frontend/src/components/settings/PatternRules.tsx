// 安全中心 → 已保存的放行规则: the "allow this kind of command" choices made on an approval card. A rule is a program
// and its first word(s), kept for one work folder; it never covers chained commands (see governance/pattern_rules.go).
import { defineComponent, onMounted, ref } from 'vue'
import { X } from 'lucide-vue-next'
import { wailsCall } from '@agentgo/shared/wails'
import { notify } from '@agentgo/shared/ui/notify'
import { SetCard, SetNote } from './atoms'

type Rule = { tool: string; prefix: string; workspace: string; created_at: string }

const day = (iso: string) => (iso || '').slice(0, 10)

export default defineComponent({
  name: 'MatePatternRules',
  setup() {
    const rules = ref<Rule[]>([])
    const loaded = ref(false)
    const error = ref('')

    const load = async () => {
      try {
        rules.value = (await wailsCall('ListPatternRules')) ?? []
        error.value = ''
      } catch (e) {
        error.value = `读取失败：${(e as Error)?.message || e}`
      } finally {
        loaded.value = true
      }
    }
    onMounted(load)

    const remove = async (r: Rule) => {
      const out = await wailsCall('RemovePatternRule', r.tool, r.prefix)
      if (out?.success === false) notify.error(String(out.error || '删除失败'))
      await load()
    }

    return () => (
      <SetCard title="同类命令自动放行" hint="在确认框里选过“批准并允许某类命令”后，会记在这里，只对当前工作文件夹有效。删掉后，这类命令会重新询问。">
        {error.value && <SetNote tone="err">{error.value}</SetNote>}
        {loaded.value && !error.value && rules.value.length === 0 && (
          <div class="mt-set-empty"><strong>还没有保存的规则</strong><span>需要时可以在确认框里选择“批准并允许 … ”。带 ; & | &gt; 的组合命令永远会再问你。</span></div>
        )}
        {rules.value.length > 0 && (
          <ul class="mt-set-list">
            {rules.value.map(r => (
              <li key={`${r.tool}|${r.prefix}`}>
                <code>{r.prefix} …</code>
                <small>{day(r.created_at)} 保存</small>
                <button type="button" class="mt-icon-btn" title="删除这条规则" aria-label={`删除规则 ${r.prefix}`} onClick={() => { void remove(r) }}>
                  <X size={14} />
                </button>
              </li>
            ))}
          </ul>
        )}
      </SetCard>
    )
  },
})
