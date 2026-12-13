import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'
import AutoImport from 'unplugin-auto-import/vite'

/**
 * 单元测试配置。
 *
 * 与 vite.config.ts 刻意分开：构建配置里还有模块裁剪、手动分块等与测试无关的
 * 逻辑，混进来会让测试跟着产物配置一起漂。这里只保留「让源码能被解析」的最小集合。
 *
 * 单测的硬性约束（新加测试请一并遵守）：
 * 1. 不起服务、不连数据库、不连网络 —— 外部依赖一律 mock，整套在秒级内跑完；
 * 2. 断言写在行为上（点了按钮必须发生什么），不要锁实现细节（某个内部变量叫啥）；
 * 3. 一个用例只验一件事，命名写清「输入 -> 期望」，失败时不用读代码就知道哪坏了。
 */
export default defineConfig({
  plugins: [
    vue(),
    // 业务代码用自动导入（ref/computed/ElMessage…），测试里加载同一份 SFC
    // 必须让插件在场，否则组件内的自动导入标识符全是 undefined。
    // dts 关闭：测试不该顺带改写仓库里的 auto-imports.d.ts。
    AutoImport({
      imports: ['vue', 'vue-router', 'pinia'],
      dts: false,
      // 被测代码里的 ElMessage / ElMessageBox 也走自动导入。
      resolvers: [],
    }),
  ],
  resolve: {
    alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) },
  },
  test: {
    // jsdom 而不是 happy-dom：DOMPurify（正文净化）与 Element Plus 的弹层
    // 都依赖真实的 DOM 解析与事件模型，happy-dom 下净化会漏标签、目录树会崩。
    // 速度差异在整套秒级的量级上可以忽略。
    environment: 'jsdom',
    include: ['tests/**/*.spec.ts'],
    // 样式不参与单测：跳过后组件测试只需 DOM 结构，单文件耗时降一个量级。
    css: false,
    globals: true,
    setupFiles: ['tests/setup.ts'],
    coverage: {
      provider: 'v8',
      // 不要 html 报告：它会生成上百个小文件，本地沙箱会把它当成批量删除，
      // CI 也只是多传一份没人看的产物；要逐行看覆盖率时临时加回即可。
      reporter: ['text-summary', 'json-summary'],
      reportsDirectory: './.coverage',
      // 阈值是棘轮，不是目标：按当前实测（语句 74% / 分支 86%）留一点余量。
      // 新增未测代码会把数字拉下去，先红一次，让人决定是补测试还是调阈值——
      // 调阈值要在提交说明里写原因，不能默默调。
      thresholds: {
        lines: 72,
        branches: 82,
      },
      include: ['src/**/*.{ts,vue}'],
      exclude: [
        'src/**/*.d.ts',
        'src/main.ts',
        'src/env.d.ts',
        // 纯静态资源映射与图标表，逻辑分支为零
        'src/utils/icons.ts',
        'src/**/pages/**',
        'src/**/layouts/**',
      ],
    },
  },
})
