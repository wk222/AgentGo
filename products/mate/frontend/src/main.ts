import { createApp } from 'vue'
import App from './App'
import { useMate } from './state/useMate'

// Order matters. The shared chat and settings styles come first, and so does AgentGo's refined-ui.css,
// which sets its own (teal) palette on :root; Mate's tokens then come after them so that every colour
// the shared styles read resolves to Mate's value. Mate's own layers go last and get the final word.
import '@agentgo/shared/styles/ui.css'
import '@agentgo/styles/chat-aui.css'
import '@agentgo/features/chat/chat.css'
import '@agentgo/features/settings/settings.css'
import '@agentgo/styles/refined-ui.css'
import './theme/tokens.css'
import './theme/mate.css'
import './theme/shell.css'
import './theme/tasklist.css'
import './theme/home.css'
import './theme/composer.css'
import './theme/plusmenu.css'
import './theme/pages.css'
import './theme/proactive.css'
import './theme/automation.css'
import './theme/channels.css'
import './theme/connectors.css'
import './theme/programs.css'
import './theme/task.css'
import './theme/team.css'
import './theme/transcript.css'
import './theme/failure.css'
import './theme/plan.css'
import './theme/panel.css'
import './theme/preview.css'

// AgentGo's layout store, loaded along with the shared chat components, puts its own saved theme on <html>
// the moment it is imported. Every import has run by here, so this is the last word on it.
useMate().applyTheme()

createApp(App).mount('#app')
