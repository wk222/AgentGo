// The strip above a page's title: empty, except for the button that brings the sidebar back when it is folded away.
import { defineComponent } from 'vue'
import { PanelLeft } from 'lucide-vue-next'
import { useMate } from '../state/useMate'

export default defineComponent({
  name: 'MatePageTop',
  setup() {
    const mate = useMate()
    return () => (
      <div class="mt-page-top">
        {!mate.ui.sidebarOpen && (
          <button type="button" class="mt-icon-btn" title="展开侧栏 (Ctrl+B)" aria-label="展开侧栏" onClick={mate.toggleSidebar}>
            <PanelLeft size={17} />
          </button>
        )}
      </div>
    )
  },
})
