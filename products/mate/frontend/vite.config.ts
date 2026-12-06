import { defineConfig, type Plugin } from 'vite'
import { writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import vue from '@vitejs/plugin-vue'
import vueJsx from '@vitejs/plugin-vue-jsx'

// The repo root: frontend/src (engine bridge, stores, chat components) is shared with the stock UI.
const repoRoot = resolve(__dirname, '../../..')

// dist/ is a build product and is not tracked; dist/.gitkeep only keeps the directory present so
// `//go:embed frontend/dist/*` compiles before the first build. emptyOutDir wipes it on every
// build, so put it back afterwards.
function keepDistPlaceholder(): Plugin {
  return {
    name: 'mate-keep-dist-placeholder',
    apply: 'build',
    closeBundle() {
      writeFileSync(resolve(__dirname, 'dist', '.gitkeep'), '')
    },
  }
}

export default defineConfig({
  root: __dirname,
  // node_modules here is a link to frontend/node_modules (scripts/link-deps.mjs); keep the
  // optimizer cache out of it so the two dev servers do not trample each other's.
  cacheDir: resolve(__dirname, '.vite'),
  plugins: [vue(), vueJsx(), keepDistPlaceholder()],
  resolve: {
    alias: { '@agentgo': resolve(repoRoot, 'frontend/src') },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    // pptx-preview carries its own charting library (1.25 MB). It is one lazy chunk, fetched only when a .pptx is previewed.
    chunkSizeWarningLimit: 1400,
    rollupOptions: {
      external: ['/wails/runtime.js'],
      output: {
        manualChunks(id) {
          if (id.includes('node_modules/monaco-editor')) return 'vendor-monaco'
          if (id.includes('node_modules/lucide-vue-next')) return 'vendor-icons'
          if (id.includes('node_modules/@vue-flow')) return 'vendor-vueflow'
          if (id.includes('node_modules/@xterm')) return 'vendor-xterm'
        },
      },
    },
  },
  server: {
    port: 9246,
    strictPort: true,
    host: '127.0.0.1',
    fs: { allow: [repoRoot] },
  },
})
