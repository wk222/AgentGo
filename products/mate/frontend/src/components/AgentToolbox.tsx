// The toolbox part of an agent's page in the AGENT MATRIX panel: the skills and connectors (MCP) its work can use.
// They are shared by every agent: there is no per-agent grant yet, and the page says so rather than imply one.
import { computed, defineComponent, onMounted } from 'vue'
import { Plug, Sparkles } from 'lucide-vue-next'
import { useConnectors } from '../state/useConnectors'
import { useExperts } from '../state/useExperts'

export default defineComponent({
  name: 'MateAgentToolbox',
  setup() {
    const experts = useExperts()
    const connectors = useConnectors()
    onMounted(() => {
      if (!experts.state.loaded) void experts.load()
      if (!connectors.state.loaded) void connectors.load()
    })
    const skills = computed(() => experts.state.skills)
    const plugs = computed(() => connectors.state.list?.connectors ?? [])

    return () => (
      <section class="mt-matrix-sec">
        <h3>工具箱</h3>
        <p class="mt-matrix-note">技能和连接器对团队里所有智能体通用，目前不能按个人单独授权。</p>
        <details class="mt-box">
          <summary><Sparkles size={14} />技能 · {skills.value.length}</summary>
          {skills.value.length === 0 ? <p class="mt-matrix-empty">没有可用的技能。</p> : (
            <ul class="mt-matrix-list">
              {skills.value.map(s => (
                <li key={s.id} class="mt-tool-row" title={s.description}>
                  <div class="mt-tool-main"><b>{s.name}</b><em>{s.description}</em></div>
                </li>
              ))}
            </ul>
          )}
        </details>
        <details class="mt-box">
          <summary><Plug size={14} />连接器（MCP） · {plugs.value.length}</summary>
          {plugs.value.length === 0 ? <p class="mt-matrix-empty">还没有连接器。</p> : (
            <ul class="mt-matrix-list">
              {plugs.value.map(c => (
                <li key={c.name} class="mt-tool-row" title={c.description}>
                  <div class="mt-tool-main"><b>{c.name}</b><em>{c.description || (c.kind === 'remote' ? c.address : c.command)}</em></div>
                  <em class="mt-box-state">{!c.enabled ? '已关闭' : c.connected ? '已连接' : '未连上'}</em>
                </li>
              ))}
            </ul>
          )}
        </details>
      </section>
    )
  },
})
