<script setup lang="ts">
import { getItem, setItem } from '@/utils/storage'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessageBox } from 'element-plus'
import { ArrowDown, Expand, Fold, Menu as MenuIcon, Setting, SwitchButton, User } from '@element-plus/icons-vue'
import SideMenuItem from '@/components/SideMenuItem.vue'
import MessageBell from '@/components/MessageBell.vue'
import ThemeDrawer from '@/components/ThemeDrawer.vue'
import { useViewport } from '@/composables/useViewport'
import { useAuthStore } from '@/stores/auth'
import { useEnvironmentStore } from '@/stores/environment'
import { membershipApi } from '@/api/membership'
import { hasModule } from '@/utils/modules'
import { currentLocale, normalizeLocale, setLocale, SUPPORTED_LOCALES, type AppLocale } from '@/i18n'
import type { MembershipSnapshot, MenuNode } from '@/api/types'

const { t } = useI18n()
const locale = ref<AppLocale>(currentLocale())

async function onLocaleChange(value: AppLocale) {
  setLocale(value)
  locale.value = value
  // 已登录用户把选择同步到服务端，跨设备登录时保持一致；未登录仅本地生效。
  if (auth.user) {
    try { await auth.savePreferences({ locale: value }) } catch { /* 离线时保留本地选择 */ }
  }
}

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const env = useEnvironmentStore()

/** 品牌名与首字图标跟随参数配置的 site.name（回落 app.name）；未取到或为空时回退默认品牌 */
const brandName = computed(() => env.siteName || 'Tenon')
const brandInitial = computed(() => brandName.value.slice(0, 1).toUpperCase())

// 环境清单要登录后才能拉（含内网地址）；本环境标识在 App 里已经拉过，这里兜底再确认一次。
onMounted(() => {
  env.loadCurrent()
  env.loadList()
})

/** 环境下拉：切换是整站跳转，不是路由切换——跨源无法共享登录态 */
function onSwitchEnv(id: string) {
  const target = env.list.find((e) => e.id === id)
  if (!target?.url) return
  env.jumpTo(target)
}

/**
 * 侧栏形态由视口决定：
 * - 桌面（≥1024px）：固定侧栏，折叠偏好持久化到本地；
 * - 平板（768–1023px）：默认折叠为图标栏，点按钮可临时展开，不写本地偏好；
 * - 手机（≤767px）：固定侧栏改为抽屉，由顶栏菜单按钮开合，点遮罩/切路由/Esc 关闭。
 */
const SIDE_MINI_KEY = 'tenon.side.mini'
const { isMobile, isTablet } = useViewport()
const desktopMini = ref(getItem(SIDE_MINI_KEY) === '1')
const tabletMini = ref(true)
const mini = computed(() => {
  if (isMobile.value) return false
  return isTablet.value ? tabletMini.value : desktopMini.value
})
const mobileNavOpen = ref(false)

/** 主题面板：外观设置常改常看，做成右侧抽屉而不是独立页面 */
const themeOpen = ref(false)

function toggleMini() {
  if (isMobile.value) {
    mobileNavOpen.value = !mobileNavOpen.value
    return
  }
  if (isTablet.value) {
    tabletMini.value = !tabletMini.value
    return
  }
  desktopMini.value = !desktopMini.value
  setItem(SIDE_MINI_KEY, desktopMini.value ? '1' : '0')
}

const navButtonLabel = computed(() => {
  if (isMobile.value) return mobileNavOpen.value ? t('收起菜单') : t('展开菜单')
  return mini.value ? t('展开菜单') : t('收起菜单')
})

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && mobileNavOpen.value) mobileNavOpen.value = false
}

onMounted(() => window.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => window.removeEventListener('keydown', onKeydown))

// 会员徽章：会员模块不在本产品里就不请求；模块在但未启用时也静默忽略。
const membership = ref<MembershipSnapshot | null>(null)
onMounted(async () => {
  if (!hasModule('membership')) return
  try {
    membership.value = await membershipApi.me()
  } catch {
    membership.value = null
  }
})

const navMenus = computed(() =>
  (auth.menus ?? []).filter((m) => m.type !== 'button' && m.visible !== false),
)

const activePath = computed(() => route.path)

/** 面包屑：从菜单树里回溯当前路径的祖先链 */
const breadcrumbs = computed<string[]>(() => {
  const walk = (nodes: MenuNode[], path: string, trail: string[]): string[] | null => {
    for (const node of nodes) {
      if (node.path === path) return [...trail, node.name]
      if (node.children?.length) {
        const found = walk(node.children, path, [...trail, node.name])
        if (found) return found
      }
    }
    return null
  }
  const chain = walk(navMenus.value, route.path, [])
  if (chain) return chain
  return route.meta.title ? [route.meta.title as string] : []
})

async function onCommand(cmd: string) {
  if (cmd.startsWith('locale:')) {
    void onLocaleChange(cmd.slice('locale:'.length) as AppLocale)
    return
  }
  if (cmd === 'profile') {
    router.push('/profile')
    return
  }
  if (cmd === 'logout') {
    try {
      await ElMessageBox.confirm(t('退出后需要重新登录才能继续操作。'), t('确定退出登录？'), {
        confirmButtonText: t('退出登录'),
        cancelButtonText: t('取消'),
        type: 'warning',
      })
    } catch {
      return
    }
    await auth.logout()
    router.replace({ name: 'login' })
  }
}

/**
 * 滚动只发生在内容区：切页后回到顶部。
 * 不依赖 transition 卸载时高度塌缩的副作用 —— 长页面之间跳转时，
 * 新页面可能瞬间撑起旧 scrollTop 的高度，导致停留在半截位置。
 */
const contentRef = ref<HTMLElement>()
// 登录/刷新后服务端偏好可能覆盖本地语言，跟随用户状态同步指示器。
watch(() => auth.user?.locale, (v) => { if (v) locale.value = normalizeLocale(v) })

watch(
  () => route.path,
  () => {
    mobileNavOpen.value = false
    nextTick(() => {
      if (contentRef.value) contentRef.value.scrollTop = 0
    })
  },
)

// 切回桌面/平板时收起移动端抽屉，避免缩放窗口后残留遮罩
watch(isMobile, (mobile) => {
  if (!mobile) mobileNavOpen.value = false
})
</script>

<template>
  <div class="shell" :class="{ 'is-mobile': isMobile }">
    <div v-if="isMobile && mobileNavOpen" class="side-mask" aria-hidden="true" @click="mobileNavOpen = false" />
    <aside class="side" :class="{ mini, 'is-mobile': isMobile, open: mobileNavOpen }">
      <div class="brand">
        <div class="logo">
          <img v-if="env.siteIcon" :src="env.siteIcon" alt="" />
          <template v-else>{{ brandInitial }}</template>
        </div>
        <div v-show="!mini" class="brand-text">
          <span class="brand-name">{{ brandName }}</span>
        </div>
      </div>

      <nav class="side-nav">
        <el-menu
          :default-active="activePath"
          :collapse="mini"
          :collapse-transition="false"
          router
        >
          <SideMenuItem v-for="item in navMenus" :key="item.id" :item="item" />
        </el-menu>
      </nav>

      <div class="side-foot">
        <span class="dot" />
        <span v-show="!mini">{{ t('服务正常') }} · v1.0.0</span>
      </div>
    </aside>

    <div class="main">
      <header class="top">
        <span v-if="env.color" class="env-stripe" aria-hidden="true" />
        <button class="icon-btn" :title="navButtonLabel" :aria-label="navButtonLabel" :aria-expanded="isMobile ? mobileNavOpen : !mini" @click="toggleMini">
          <el-icon :size="17"><MenuIcon v-if="isMobile" /><Expand v-else-if="mini" /><Fold v-else /></el-icon>
        </button>

        <div class="crumb">
          <template v-for="(name, i) in breadcrumbs" :key="i">
            <span v-if="i > 0" class="sep">/</span>
            <span :class="{ current: i === breadcrumbs.length - 1 }">{{ $t(name) }}</span>
          </template>
        </div>

        <div class="top-right">
          <el-dropdown trigger="click" placement="bottom-end" @command="onSwitchEnv">
            <button class="env-chip" :title="t('切换环境')" :aria-label="t('切换环境')">
              <span class="env-dot" />
              <span class="env-name">{{ env.label || t('未知环境') }}</span>
              <el-icon v-if="env.switchable.length" class="env-caret" :size="11"><ArrowDown /></el-icon>
            </button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item
                  v-for="row in env.list"
                  :key="row.id"
                  :command="row.id"
                  :disabled="row.current || !row.url"
                >
                  <span class="env-item-dot" :style="{ background: row.color || 'var(--ink-300)' }" />
                  <span class="env-item-name">{{ row.name }}</span>
                  <em v-if="row.current" class="env-item-tag">{{ t('本环境') }}</em>
                  <em v-else-if="!row.url" class="env-item-tag">{{ t('未配地址') }}</em>
                </el-dropdown-item>
                <el-dropdown-item v-if="!env.list.length" disabled>
                  {{ t('尚未配置其他环境') }}
                </el-dropdown-item>
                <el-dropdown-item v-if="env.switchable.length" divided disabled class="env-hint">
                  {{ t('跨环境跳转会新开标签，需要在目标环境单独登录') }}
                </el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
          <el-dropdown trigger="click" @command="onLocaleChange">
            <button class="icon-btn locale-btn" :title="t('切换语言')" :aria-label="t('切换语言')">
              <span class="locale-tag">{{ locale === 'en' ? 'EN' : '中' }}</span>
            </button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item
                  v-for="opt in SUPPORTED_LOCALES"
                  :key="opt.value"
                  :command="opt.value"
                  :disabled="opt.value === locale"
                >{{ opt.label }}</el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
          <button class="icon-btn" :title="t('主题设置')" :aria-label="t('主题设置')" @click="themeOpen = true">
            <el-icon :size="17"><Setting /></el-icon>
          </button>
          <MessageBell />
          <span class="divider" />
          <el-dropdown trigger="click" placement="bottom-end" @command="onCommand">
            <div class="user-chip" role="button" tabindex="0" :aria-label="t('用户菜单')"
              @keydown.enter.self="($event.target as HTMLElement).click()"
              @keydown.space.prevent.self="($event.target as HTMLElement).click()">
              <div class="avatar">{{ auth.initial }}</div>
              <div class="user-meta">
                <span class="user-name">
                  {{ auth.displayName }}
                  <em
                    v-if="membership?.member && membership.level"
                    class="member-badge"
                    :style="{ '--lv-color': membership.level.color || 'var(--brand-500)' }"
                  >
                    {{ membership.level.name }}
                  </em>
                </span>
                <span class="user-role">{{ t(auth.isSuper ? '超级管理员' : '普通用户') }}</span>
              </div>
              <el-icon class="caret" :size="12"><ArrowDown /></el-icon>
            </div>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item command="profile">
                  <el-icon><User /></el-icon>{{ t('个人中心') }}
                </el-dropdown-item>
                <!-- 窄屏顶栏放不下独立的语言按钮，收进用户菜单里 -->
                <template v-if="isMobile">
                  <el-dropdown-item disabled divided>{{ t('切换语言') }}</el-dropdown-item>
                  <el-dropdown-item
                    v-for="opt in SUPPORTED_LOCALES"
                    :key="`locale-${opt.value}`"
                    :command="`locale:${opt.value}`"
                    :disabled="opt.value === locale"
                  >{{ opt.label }}</el-dropdown-item>
                </template>
                <el-dropdown-item command="logout" divided>
                  <el-icon><SwitchButton /></el-icon>{{ t('退出登录') }}
                </el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>
      </header>

      <ThemeDrawer v-model="themeOpen" />

      <div ref="contentRef" class="content">
        <router-view v-slot="{ Component }">
          <transition name="fade" mode="out-in">
            <component :is="Component" />
          </transition>
        </router-view>
      </div>
    </div>
  </div>
</template>

<style scoped lang="scss">
.shell {
  display: flex;
  height: 100vh;
  height: 100dvh; /* 移动端/分屏下跟随可视区域，避免 100vh 高于可视高度 */
  overflow: hidden;
  background: var(--bg-page);
}

/* ------------------------------------------------------------ 侧边栏 */
.side {
  width: var(--side-w);
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  background: var(--side-bg);
  border-right: 1px solid var(--side-border);
  transition: width 0.2s cubic-bezier(0.4, 0, 0.2, 1);
  overflow: hidden;
  /* 展开/折叠菜单时连续点击容易拖出文字选中高亮，导航区禁止选择文本 */
  user-select: none;
  -webkit-user-select: none;

  :deep(.el-menu),
  :deep(.el-menu-item),
  :deep(.el-sub-menu__title),
  :deep(.el-menu-tooltip__trigger) {
    user-select: none;
    -webkit-user-select: none;
  }

  &.mini {
    width: var(--side-w-mini);

    .brand {
      padding: 0 19px;
    }
  }
}

.brand {
  height: var(--top-h);
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 18px;
  flex-shrink: 0;
}

.logo {
  width: 30px;
  height: 30px;
  flex-shrink: 0;
  border-radius: 9px;
  display: grid;
  place-items: center;
  overflow: hidden;
  font-size: 15px;
  font-weight: 700;
  color: #fff;
  background: linear-gradient(135deg, var(--brand-500), var(--brand-700));
  box-shadow: 0 2px 8px color-mix(in srgb, var(--brand-600) 32%, transparent);

  img {
    width: 100%;
    height: 100%;
    display: block;
    object-fit: cover;
  }
}

.brand-text {
  display: flex;
  flex-direction: column;
  line-height: 1.25;
  white-space: nowrap;
  min-width: 0;
}

.brand-name {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 14.5px;
  font-weight: 650;
  letter-spacing: -0.01em;
  color: var(--side-fg);
}

.side-nav {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overflow-x: hidden;
  overscroll-behavior: contain;
  padding: 4px 0 12px;

  :deep(.el-menu) {
    width: 100%;
  }
}

.side-foot {
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 13px 18px;
  border-top: 1px solid var(--side-foot-border);
  font-size: 11.5px;
  color: var(--side-fg-dim);
  white-space: nowrap;
}

.dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--ok);
  box-shadow: 0 0 0 3px rgba(18, 183, 106, 0.14);
  flex-shrink: 0;
}

/* -------------------------------------------------------------- 主区 */
.main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
}

.top {
  position: relative;
  height: var(--top-h);
  flex-shrink: 0;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 0 20px;
  background: var(--top-bg);
  border-bottom: 1px solid var(--top-border);
}

.icon-btn {
  width: 32px;
  height: 32px;
  display: grid;
  place-items: center;
  border: none;
  border-radius: var(--r-md);
  background: transparent;
  color: var(--top-fg-mid);
  cursor: pointer;
  user-select: none;
  -webkit-user-select: none;
  transition: background-color 0.14s ease, color 0.14s ease;

  &:hover {
    background: var(--top-hover-bg);
    color: var(--top-fg);
  }
}

.crumb {
  display: flex;
  align-items: center;
  gap: 7px;
  font-size: 13px;
  color: var(--top-fg-dim);

  .sep {
    opacity: 0.72;
  }

  .current {
    color: var(--top-fg);
    font-weight: 500;
  }
}

.top-right {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: 6px;
}

.locale-tag {
  font-size: 12px;
  font-weight: 700;
  letter-spacing: 0.02em;
}

/* 顶部色带：环境色的最小面积提示。切窗口时先看到这一条，
   比整屏换肤克制，也不会让截图与文档对不上 */
.env-stripe {
  position: absolute;
  top: 0;
  left: 0;
  right: 0;
  height: 3px;
  background: var(--env-color, var(--brand-500));
}

.env-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 28px;
  padding: 0 10px;
  border: 0;
  border-radius: var(--r-full);
  background: var(--env-color-soft, var(--ink-100));
  color: var(--env-color, var(--ink-600));
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  transition: filter 0.15s;

  &:hover {
    filter: brightness(0.97);
  }
}

.env-dot {
  width: 6px;
  height: 6px;
  flex-shrink: 0;
  border-radius: 50%;
  background: var(--env-color, var(--brand-500));
}

.env-name {
  max-width: 128px;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.env-item-dot {
  width: 8px;
  height: 8px;
  flex-shrink: 0;
  margin-right: 8px;
  border-radius: 50%;
}

.env-item-name {
  margin-right: 10px;
}

.env-item-tag {
  font-style: normal;
  font-size: 11px;
  color: var(--ink-400);
}

.env-hint {
  font-size: 11.5px;
  color: var(--ink-400);
}

.divider {
  width: 1px;
  height: 18px;
  background: var(--top-divider);
  margin: 0 6px;
}

.user-chip {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 8px 4px 4px;
  border-radius: var(--r-full);
  cursor: pointer;
  transition: background-color 0.14s ease;
  outline: none;

  &:focus-visible {
    outline: 2px solid var(--brand-500);
    outline-offset: 2px;
  }

  &:hover {
    background: var(--top-hover-bg);
  }
}

.avatar {
  width: 28px;
  height: 28px;
  border-radius: 50%;
  display: grid;
  place-items: center;
  font-size: 12px;
  font-weight: 600;
  color: #fff;
  background: linear-gradient(135deg, var(--brand-500), var(--brand-700));
}

.user-meta {
  display: flex;
  flex-direction: column;
  line-height: 1.25;
}

.user-name {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  font-weight: 500;
  color: var(--top-fg);
}

.member-badge {
  padding: 1px 6px;
  border-radius: var(--r-full);
  font-style: normal;
  font-size: 10px;
  font-weight: 600;
  line-height: 1.5;
  color: var(--lv-color);
  background: color-mix(in srgb, var(--lv-color) 13%, white);
  border: 1px solid color-mix(in srgb, var(--lv-color) 25%, white);
  white-space: nowrap;
}

.user-role {
  font-size: 10.5px;
  color: var(--top-fg-dim);
}

.caret {
  color: var(--top-fg-dim);
  margin-left: 2px;
}

.content {
  flex: 1;
  /* flex 子项默认 min-height:auto，内容过高时会把自身撑开；
     显式归零，滚动条才会落在内容区而不是溢出到外层。 */
  min-height: 0;
  overflow-y: auto;
  overflow-x: hidden;
  /* 滚到边界后不再把滚动链传给 body，触控板下不会出现整页回弹 */
  overscroll-behavior: contain;
  -webkit-overflow-scrolling: touch;
}

/* ------------------------------------------------------------ 响应式 */
/* 移动端侧栏遮罩：点击任意位置关闭抽屉 */
.side-mask {
  position: fixed;
  inset: 0;
  z-index: 1000;
  background: rgba(10, 12, 19, 0.46);
}

@media (max-width: 767px) {
  .top {
    gap: 6px;
    padding: 0 8px;
    padding-left: max(8px, env(safe-area-inset-left));
    padding-right: max(8px, env(safe-area-inset-right));
  }

  .icon-btn {
    width: 40px;
    height: 40px;
  }

  .top-right {
    gap: 2px;
  }

  /* 窄屏面包屑只保留当前页名，避免长路径把右侧操作挤出视口 */
  .crumb {
    min-width: 0;
    overflow: hidden;
    white-space: nowrap;
    font-size: 14px;
    font-weight: 600;
    color: var(--top-fg);
  }

  .crumb span:not(.current) {
    display: none;
  }

  .env-chip {
    width: 32px;
    height: 32px;
    padding: 0;
    justify-content: center;
  }

  .env-name,
  .env-caret {
    display: none;
  }

  .locale-btn,
  .divider,
  .user-meta,
  .user-chip .caret {
    display: none;
  }

  .user-chip {
    padding: 0;
    gap: 0;
  }

  .avatar {
    width: 32px;
    height: 32px;
  }

  .side.is-mobile {
    position: fixed;
    top: 0;
    bottom: 0;
    left: 0;
    z-index: 1001;
    width: min(84vw, 300px);
    padding-bottom: env(safe-area-inset-bottom);
    transform: translateX(-100%);
    transition: transform 0.22s cubic-bezier(0.4, 0, 0.2, 1);
    box-shadow: var(--sh-xl);

    &.open {
      transform: translateX(0);
    }

    .brand {
      padding: 0 16px;
    }

    .side-nav :deep(.el-menu-item),
    .side-nav :deep(.el-sub-menu__title) {
      height: 46px;
      line-height: 46px;
      font-size: 14px;
    }
  }
}
</style>
