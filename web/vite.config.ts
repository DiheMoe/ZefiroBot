import { fileURLToPath, URL } from 'node:url'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

export default defineConfig({
  plugins: [
    react(),
    tailwindcss(),
  ],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  server: {
    proxy: {
      // 不能简写成字符串，否则 Vite 会把 Host 改成 localhost:8080，serve 比较 Origin 和 Host 时会把写请求当成别的网站发来的。
      '/api': { target: 'http://localhost:8080', changeOrigin: false },
    },
  },
  build: {
    outDir: 'dist',
    license: true,
    // CSP 不允许 data: 的字体，所以 KaTeX 的小字体文件不能内联进 CSS。
    assetsInlineLimit: 0,
  },
})
