// Right column: what this task produced (files), how far it is (progress) and how it runs
// (overview). Shown on the task page; folded away with the button in the task header.
import { computed, defineComponent } from 'vue'
import { PanelRightClose } from 'lucide-vue-next'
import { buildSteps } from '../models/progressModel'
import { panelTabs, useMate, type PanelTab } from '../state/useMate'
import { useChatContext } from '@agentgo/features/chat/chatContext'
import { useOutputs } from '../state/useOutputs'
import ArtifactsTab from './ArtifactsTab'
import OverviewTab from './OverviewTab'
import ProgressTab from './ProgressTab'

const LABELS: Record<PanelTab, string> = { artifacts: '产物', progress: '进度', overview: '概览' }

export default defineComponent({
  name: 'MatePanel',
  setup() {
    const mate = useMate()
    const ctx = useChatContext()
    const outputs = useOutputs()
    const running = computed(() => buildSteps(ctx.messages).filter(s => s.status === 'running' || s.status === 'waiting').length)

    const count = (tab: PanelTab): number => {
      if (tab === 'artifacts') return outputs.artifacts.value.filter(a => a.status !== 'removed').length
      if (tab === 'progress') return running.value
      return 0
    }

    return () => {
      const { ui } = mate
      return (
        <aside class="mt-panel" aria-label="任务详情">
          <div class="mt-panel-head">
            <div class="mt-tabs" role="tablist">
              {panelTabs.map(tab => (
                <button
                  key={tab}
                  type="button"
                  role="tab"
                  aria-selected={ui.panelTab === tab}
                  class={['mt-tab', ui.panelTab === tab && 'active']}
                  onClick={() => { ui.panelTab = tab }}
                >
                  {LABELS[tab]}
                  {count(tab) > 0 && <span class="mt-tab-count">{count(tab)}</span>}
                </button>
              ))}
            </div>
            <button type="button" class="mt-icon-btn" title="收起面板" aria-label="收起面板" onClick={mate.togglePanel}>
              <PanelRightClose size={17} />
            </button>
          </div>
          <div class="mt-panel-body" role="tabpanel">
            {ui.panelTab === 'artifacts' && <ArtifactsTab outputs={outputs} />}
            {ui.panelTab === 'progress' && <ProgressTab />}
            {ui.panelTab === 'overview' && <OverviewTab />}
          </div>
        </aside>
      )
    }
  },
})
