import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import AutoImport from 'unplugin-auto-import/vite'
import { moduleFilter } from './plugins/module-filter'

// 开发期把 /api 代理到本地 Go 服务，生产期由 Go 直接托管 dist 产物。
// VITE_BASE_PATH=/admin/ 时构建挂在该子路径下的管理端（与外部用户端同域双挂）。
const basePath = process.env.VITE_BASE_PATH || '/'

export default defineConfig({
  base: basePath,
  plugins: [
    // 必须排在 vue 之前：先把未启用模块的入口换成空模块，再交给后续编译。
    moduleFilter(),
    vue(),
    AutoImport({
      imports: ['vue', 'vue-router', 'pinia'],
      dts: 'auto-imports.d.ts',
    }),
  ],
  resolve: {
    alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) },
  },
  server: {
    port: 5173,
    proxy: {
      // 默认连本机 9000 的全量服务；联调其它端口/发行版时用 VITE_API_TARGET 覆盖
      '/api': { target: process.env.VITE_API_TARGET || 'http://127.0.0.1:9000', changeOrigin: true },
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 1500,
    rollupOptions: {
      output: {
        // Vite 8 使用 Rolldown，manualChunks 仅支持函数形式。
        //
        // 只手动切 element：其余交给默认分块。手工把所有依赖塞进一个 vendor
        // 会连带把按需加载的编辑器一起拽到首屏，那是最不该发生的——
        // 后台绝大多数会话根本不会编辑一条资讯。
        manualChunks(id: string) {
          if (id.includes('node_modules') && id.includes('element-plus')) return 'element'
          return undefined
        },
      },
    },
  },
})
