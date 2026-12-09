import path from 'path'
import { readFileSync } from 'fs'
import { dirname } from 'path'
import { fileURLToPath } from 'url'
import { searchForWorkspaceRoot } from 'vite'
import { defineConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'
import tailwindcss from '@tailwindcss/vite'

const packageJson = JSON.parse(readFileSync(new URL('./package.json', import.meta.url), 'utf-8')) as { version?: string }
const __dirname = dirname(fileURLToPath(import.meta.url))

export default defineConfig({
  plugins: [vue(), tailwindcss()],
  resolve: {
    alias: { '@': path.resolve(__dirname, './src') },
  },
  define: {
    __APP_VERSION__: JSON.stringify(packageJson.version || '0.0.0'),
  },
  build: {
    outDir: '../web/dist',
    emptyOutDir: true,
  },
  test: {
    css: true,
  },
  server: {
    host: '127.0.0.1',
    port: 7391,
    fs: {
      allow: [searchForWorkspaceRoot(__dirname), path.resolve(__dirname, '../shared/chat-protocol')],
    },
  },
})
