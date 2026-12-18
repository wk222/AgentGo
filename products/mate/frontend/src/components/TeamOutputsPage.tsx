// Work Team's 产物空间: the files the team delivered, across every agent's conversation, newest first. A file
// opens in the preview column; each says whose conversation it came from.
import { computed, defineComponent, onMounted, ref } from 'vue'
import { FileText, PanelLeft } from 'lucide-vue-next'
import { wailsCall } from '@agentgo/shared/wails'
import type { ArtifactRecord } from '@agentgo/shared/ipc/types'
import { fileKind } from '../models/artifactsModel'
import { sessionTime, whenLabel } from '../models/sessionGroups'
import { useMate } from '../state/useMate'
import { useTeam } from '../state/useTeam'

interface Output { record: ArtifactRecord; agent: string }

export default defineComponent({
  name: 'MateTeamOutputsPage',
  setup() {
    const mate = useMate()
    const team = useTeam()
    const outputs = ref<Output[]>([])
    const loading = ref(true)

    const load = async () => {
      loading.value = true
      try {
        await team.load()
        await team.refreshThreads()
        const lists = await Promise.all(team.state.threads.map(async th => {
          const r = await wailsCall('ListSessionArtifacts', th.session_id).catch(() => null)
          const rows = (r?.artifacts as ArtifactRecord[] | undefined) ?? []
          return rows.filter(a => a.status !== 'removed').map((record): Output => ({ record, agent: th.agent_key }))
        }))
        outputs.value = lists.flat().sort((a, b) => (Date.parse(b.record.at) || 0) - (Date.parse(a.record.at) || 0))
      } finally {
        loading.value = false
      }
    }
    onMounted(() => { void load() })

    const count = computed(() => outputs.value.length)

    return () => (
      <section class="mt-board-page" aria-label="产物空间">
        <header class="mt-board-head">
          {!mate.ui.sidebarOpen && (
            <button type="button" class="mt-icon-btn" title="展开侧栏 (Ctrl+B)" aria-label="展开侧栏" onClick={mate.toggleSidebar}>
              <PanelLeft size={17} />
            </button>
          )}
          <div>
            <h1>产物空间</h1>
            <p>团队交付的文件，共 {count.value} 个。点开可以预览。</p>
          </div>
        </header>
        {count.value === 0 ? (
          <p class="mt-board-empty">{loading.value ? '正在读取…' : '还没有交付过文件。团队做出文件后，会出现在这里。'}</p>
        ) : (
          <ul class="mt-output-grid">
            {outputs.value.map(({ record, agent }) => {
              const kind = fileKind(record.name)
              const when = whenLabel(sessionTime({ updated_at: Date.parse(record.at) || 0 }))
              return (
                <li key={`${agent}:${record.id}`}>
                  <button type="button" class="mt-output-card" title={record.path} onClick={() => mate.openPreview(record)}>
                    <span class={['mt-output-kind', kind.kind]}><FileText size={16} /><b>{kind.label}</b></span>
                    <span class="mt-output-name">{record.title || record.name}</span>
                    <span class="mt-output-meta">{team.nameOf(agent) || '成员'}{when ? ` · ${when}` : ''}</span>
                  </button>
                </li>
              )
            })}
          </ul>
        )}
      </section>
    )
  },
})
