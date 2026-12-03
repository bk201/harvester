import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vitest/config'

// INSTALLER_URL points the dev server at a running web installer, for
// example https://10.0.11.41.
const target = process.env.INSTALLER_URL

export default defineConfig({
  plugins: [vue()],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
  },
  server: target
    ? { proxy: { '/v1': { target, secure: false }, '/web': { target, secure: false } } }
    : undefined,
  test: {
    environment: 'jsdom',
    globals: true,
  },
})
