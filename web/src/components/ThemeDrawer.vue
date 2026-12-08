<script setup lang="ts">
import { computed, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { useI18n } from 'vue-i18n'
import { themeApi } from '@/api/system'
import { useAuthStore } from '@/stores/auth'
import { useThemeStore } from '@/stores/theme'
import {
  DEFAULT_THEME,
  PRESET_COLORS,
  surfaceColor,
  surfaceEdge,
  type RadiusStyle,
  type SurfaceStyle,
} from '@/utils/theme'

/**
 * 主题面板。
 *
 * 交互参照 vue-vben-admin / vue-element-admin 的「设置抽屉」：改动即时生效、
 * 不设保存按钮；缩略图直接画出色块，不靠文字描述颜色。唯一需要停顿的是
 * 服务端同步，它在后台合并 600ms 内的连续调整，用户无感。
 *
 * 外观分两层：用户改的是自己的，管理员改的是全站默认。后者只在有
 * `system:config:update` 时出现——普通用户不该看到改不动的按钮。
 */
const open = defineModel<boolean>({ default: false })
const theme = useThemeStore()
const auth = useAuthStore()
const { t } = useI18n()

const prefs = computed(() => theme.prefs)

const SURFACES: { value: SurfaceStyle; label: string }[] = [
  { value: 'light', label: '跟随界面' },
  { value: 'dark', label: '深色' },
  { value: 'brand', label: '主题色' },
  { value: 'custom', label: '自定义' },
]

const RADII: { value: RadiusStyle; label: string }[] = [
  { value: 'compact', label: '紧凑' },
  { value: 'default', label: '标准' },
  { value: 'large', label: '大' },
]

const followsSystem = computed(() => !theme.customized)

const canManage = computed(() => auth.can('system:config:update'))
const savingDefault = ref(false)

/** 把当前外观存为全站默认：之后没自定义过的用户（含登录页）都按它显示 */
async function saveAsDefault() {
  savingDefault.value = true
  try {
    const res = await themeApi.save(JSON.stringify(prefs.value))
    theme.applySystemDefault(res.theme)
    ElMessage.success(t('已设为系统默认外观'))
  } finally {
    savingDefault.value = false
  }
}

async function clearSystemDefault() {
  await themeApi.reset()
  theme.applySystemDefault('')
  ElMessage.success(t('已清除系统默认外观'))
}

function set(patch: Parameters<typeof theme.update>[0]) {
  theme.update(patch)
}

/** 缩略图里「侧栏 / 顶栏」的实际颜色，随主题与基色一起变 */
function swatch(style: SurfaceStyle, custom: string): string {
  return surfaceColor(style, custom, theme.brandColor, prefs.value.dark)
}

/** 缩略图上外壳块与页面之间的分界线：白色外壳画黑线，深色外壳画白线 */
function edge(style: SurfaceStyle, custom: string): string {
  return surfaceEdge(swatch(style, custom))
}

/** 外壳块的行内样式：底色 + 分界线颜色，一处给两个缩略图共用 */
function shellStyle(style: SurfaceStyle, custom: string): Record<string, string> {
  return { background: swatch(style, custom), '--edge': edge(style, custom) }
}

/**
 * 缩略图里的页面区底色。
 *
 * 比真实页面底色再沉一档：真实页面是 #f7f8fa，和白色卡片只差 3%，缩到 42px 高的
 * 缩略图里就是一片白，「跟随界面」的白色外壳根本看不出来。这是示意图，宁可
 * 把层次画明显一点，也不要画成用户看不出结构的样子。
 */
const pageBg = computed(() => (prefs.value.dark ? '#0b0f15' : '#e6eaf0'))
const cardBg = computed(() => (prefs.value.dark ? '#1a1f27' : '#ffffff'))

/** 取色器需要双向绑定：空值表示「跟随环境 / 出厂色」 */
const customColor = computed<string>({
  get: () => prefs.value.color || PRESET_COLORS[0].value,
  set: (value) => set({ color: value ?? '' }),
})

const menuBg = computed<string>({
  get: () => prefs.value.menuBg,
  set: (value) => set({ menuBg: value ?? DEFAULT_THEME.menuBg }),
})

const headerBg = computed<string>({
  get: () => prefs.value.headerBg,
  set: (value) => set({ headerBg: value ?? DEFAULT_THEME.headerBg }),
})
</script>

<template>
  <el-drawer v-model="open" :size="336" :with-header="false" class="theme-drawer">
    <div class="td">
      <header class="td-head">
        <div>
          <h3>{{ $t('主题设置') }}</h3>
          <p>{{ $t('外观属于你的账号，登录其它浏览器也会同步；没调过时跟随系统默认') }}</p>
        </div>
        <el-button link type="primary" :disabled="followsSystem" @click="theme.reset()">
          {{ $t('恢复系统默认') }}
        </el-button>
      </header>

      <section class="td-sec">
        <div class="td-label">
          <span>{{ $t('主题色') }}</span>
          <em>{{ prefs.color ? prefs.color.toUpperCase() : $t('跟随环境') }}</em>
        </div>
        <div class="swatches">
          <button
            class="sw sw-auto"
            :class="{ on: !prefs.color }"
            :title="$t('跟随环境')"
            @click="set({ color: '' })"
          >
            <i class="sw-ring" />
          </button>
          <button
            v-for="c in PRESET_COLORS"
            :key="c.value"
            class="sw"
            :class="{ on: prefs.color === c.value }"
            :style="{ background: c.value }"
            :title="c.label"
            @click="set({ color: c.value })"
          />
        </div>
        <div class="td-row">
          <span>{{ $t('自定义主题色') }}</span>
          <el-color-picker
            v-model="customColor"
            size="small"
            :predefine="PRESET_COLORS.map((c) => c.value)"
          />
        </div>
      </section>

      <section class="td-sec">
        <div class="td-label"><span>{{ $t('侧栏与菜单') }}</span></div>
        <div class="surfaces">
          <button
            v-for="opt in SURFACES"
            :key="opt.value"
            class="sv"
            :class="{ on: prefs.menu === opt.value }"
            @click="set({ menu: opt.value })"
          >
            <span class="mock">
              <i class="mock-side" :style="shellStyle(opt.value, prefs.menuBg)" />
              <i class="mock-body" :style="{ background: pageBg }">
                <i class="mock-card" :style="{ background: cardBg }" />
              </i>
            </span>
            <em>{{ $t(opt.label) }}</em>
          </button>
        </div>
        <p class="td-note">{{ $t('跟随界面：外壳不上色，亮色下与卡片同白、深色下自动转深，只留一条细线分界') }}</p>
        <div v-if="prefs.menu === 'custom'" class="td-row">
          <span>{{ $t('自定义侧栏底色') }}</span>
          <el-color-picker v-model="menuBg" size="small" />
        </div>
      </section>

      <section class="td-sec">
        <div class="td-label"><span>{{ $t('顶栏') }}</span></div>
        <div class="surfaces">
          <button
            v-for="opt in SURFACES"
            :key="opt.value"
            class="sv"
            :class="{ on: prefs.header === opt.value }"
            @click="set({ header: opt.value })"
          >
            <span class="mock">
              <i class="mock-top" :style="shellStyle(opt.value, prefs.headerBg)" />
              <i class="mock-body" :style="{ background: pageBg }">
                <i class="mock-card" :style="{ background: cardBg }" />
              </i>
            </span>
            <em>{{ $t(opt.label) }}</em>
          </button>
        </div>
        <p class="td-note">{{ $t('侧栏与顶栏可以各设一套；主题色会随基色变，自定义可单独指定底色') }}</p>
        <div v-if="prefs.header === 'custom'" class="td-row">
          <span>{{ $t('自定义顶栏底色') }}</span>
          <el-color-picker v-model="headerBg" size="small" />
        </div>
      </section>

      <section class="td-sec">
        <div class="td-label"><span>{{ $t('圆角') }}</span></div>
        <div class="seg">
          <button
            v-for="opt in RADII"
            :key="opt.value"
            :class="{ on: prefs.radius === opt.value }"
            @click="set({ radius: opt.value })"
          >
            {{ $t(opt.label) }}
          </button>
        </div>
      </section>

      <section class="td-sec">
        <div class="td-label"><span>{{ $t('显示') }}</span></div>
        <div class="switch-row">
          <div>
            <strong>{{ $t('深色模式') }}</strong>
            <em>{{ $t('界面与表格整体转为深色') }}</em>
          </div>
          <el-switch :model-value="prefs.dark" @change="(v: string | number | boolean) => set({ dark: Boolean(v) })" />
        </div>
        <div class="switch-row">
          <div>
            <strong>{{ $t('灰色模式') }}</strong>
            <em>{{ $t('整站去色，志哀等场景使用') }}</em>
          </div>
          <el-switch :model-value="prefs.grey" @change="(v: string | number | boolean) => set({ grey: Boolean(v) })" />
        </div>
        <div class="switch-row">
          <div>
            <strong>{{ $t('色弱模式') }}</strong>
            <em>{{ $t('反转色相，辅助色弱用户分辨颜色') }}</em>
          </div>
          <el-switch :model-value="prefs.weak" @change="(v: string | number | boolean) => set({ weak: Boolean(v) })" />
        </div>
      </section>

      <p class="td-foot">
        {{ $t('配色只在这里维护：所有页面的色阶都由所选基色派生，不需要逐页调样式。') }}
      </p>
    </div>

    <!-- 固定在底部：内容区会滚动，管理员入口不该被滚出视野 -->
    <template #footer>
      <div class="td-sys">
        <div class="td-sys-head">
          <span>{{ $t('系统默认') }}</span>
          <em>{{ theme.hasSystemDefault ? $t('已配置') : $t('未配置') }}</em>
        </div>
        <p class="td-hint">
          {{
            theme.customized
              ? $t('你当前用的是自己的外观；恢复系统默认即回到全站配色。')
              : $t('没自定义外观的账号（含登录页）都按系统默认显示。')
          }}
        </p>
        <div v-if="canManage" class="td-actions">
          <el-button size="small" type="primary" plain :loading="savingDefault" @click="saveAsDefault">
            {{ $t('设为系统默认') }}
          </el-button>
          <el-button size="small" text :disabled="!theme.hasSystemDefault" @click="clearSystemDefault">
            {{ $t('清除') }}
          </el-button>
        </div>
        <p v-else class="td-hint td-dim">{{ $t('系统默认由管理员统一设置') }}</p>
      </div>
    </template>
  </el-drawer>
</template>

<style scoped lang="scss">
.td {
  display: flex;
  flex-direction: column;
  gap: 22px;
}

.td-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  padding-bottom: 14px;
  border-bottom: 1px solid var(--line-soft);

  h3 {
    font-size: 15px;
    font-weight: 600;
    color: var(--ink-900);
  }

  p {
    margin-top: 4px;
    font-size: 12px;
    line-height: 1.5;
    color: var(--ink-400);
  }
}

.td-sec {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.td-label {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  font-size: 13px;
  font-weight: 500;
  color: var(--ink-800);

  em {
    font-style: normal;
    font-size: 11.5px;
    font-family: var(--font-mono);
    color: var(--ink-400);
  }
}

/* ------------------------------------------------------------ 主题色 */
.swatches {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.sw {
  position: relative;
  width: 24px;
  height: 24px;
  padding: 0;
  border: none;
  border-radius: var(--r-full);
  cursor: pointer;
  box-shadow: 0 0 0 1px rgba(16, 24, 40, 0.12) inset;
  transition: transform 0.12s ease;

  &:hover {
    transform: scale(1.08);
  }

  /* 选中：外侧留一圈白 + 一圈主色描边，任何底色上都看得出 */
  &.on {
    box-shadow: 0 0 0 2px var(--bg-card), 0 0 0 4px var(--brand-600);
  }
}

.sw-auto {
  background: conic-gradient(
    from 180deg,
    var(--brand-500),
    var(--ok),
    var(--warn),
    var(--danger),
    var(--brand-500)
  );

  .sw-ring {
    position: absolute;
    inset: 5px;
    border-radius: var(--r-full);
    background: var(--bg-card);
  }
}

/* -------------------------------------------------------- 外壳缩略图 */
.surfaces {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 8px;
}

.sv {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
  padding: 6px 6px 7px;
  border: 1px solid var(--line);
  border-radius: var(--r-md);
  background: var(--bg-card);
  cursor: pointer;
  transition: border-color 0.14s ease, box-shadow 0.14s ease;

  em {
    font-style: normal;
    font-size: 11.5px;
    color: var(--ink-500);
  }

  &:hover {
    border-color: var(--ink-300);
  }

  &.on {
    border-color: var(--brand-600);
    box-shadow: 0 0 0 2px color-mix(in srgb, var(--brand-600) 16%, transparent);

    em {
      color: var(--brand-700);
      font-weight: 600;
    }
  }
}

/* 缩略图：左侧竖条 / 顶部横条 / 页面底 + 一张卡片，四个色块说清结构 */
.mock {
  position: relative;
  display: block;
  width: 100%;
  height: 42px;
  border-radius: var(--r-sm);
  overflow: hidden;
  box-shadow: 0 0 0 1px var(--line) inset;
}

.mock-side,
.mock-top {
  position: absolute;
  background: var(--side-bg);
}

/* 白色侧栏/顶栏与页面底色只差几个色阶，缩略图里几乎看不出边界，
   加一条发丝线说明「这一块是外壳」。线的颜色按外壳亮度选（--edge，由
   surfaceEdge 算），深色底上自动换成白线，两种底色都看得见。 */
.mock-side {
  inset: 0 auto 0 0;
  width: 13px;
  /* 两侧都描一道线：白色侧栏与白色卡片同色时，只靠右侧那条线仍像是「图没画到边」，
     加内描边之后它才读得出是一整块外壳 */
  box-shadow: 1px 0 0 var(--edge, rgba(16, 24, 40, 0.1)),
    inset 0 0 0 1px var(--edge, rgba(16, 24, 40, 0.1));
}

.mock-top {
  inset: 0 0 auto 0;
  height: 11px;
  box-shadow: 0 1px 0 var(--edge, rgba(16, 24, 40, 0.1)),
    inset 0 0 0 1px var(--edge, rgba(16, 24, 40, 0.1));
}

.mock-body {
  position: absolute;
  inset: 0;
  display: block;
  background: var(--bg-page);
}

.mock-side ~ .mock-body {
  left: 13px;
}

.mock-top ~ .mock-body {
  top: 11px;
}

.mock-card {
  position: absolute;
  inset: 8px 6px 6px;
  border-radius: 2px;
  background: var(--bg-card);
}

/* ------------------------------------------------------------ 分段控件 */
.seg {
  display: flex;
  gap: 4px;
  padding: 3px;
  border-radius: var(--r-md);
  background: var(--ink-100);

  button {
    flex: 1;
    height: 28px;
    border: none;
    border-radius: var(--r-sm);
    background: transparent;
    color: var(--ink-600);
    font-size: 12.5px;
    cursor: pointer;
    transition: background-color 0.14s ease, color 0.14s ease, box-shadow 0.14s ease;

    &:hover {
      color: var(--ink-900);
    }

    &.on {
      background: var(--bg-card);
      color: var(--ink-900);
      font-weight: 600;
      box-shadow: var(--sh-xs);
    }
  }
}

.td-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  height: 32px;
  font-size: 12.5px;
  color: var(--ink-500);
}

/* -------------------------------------------------------------- 开关行 */
.switch-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;

  strong {
    display: block;
    font-size: 13px;
    font-weight: 500;
    color: var(--ink-800);
  }

  em {
    display: block;
    margin-top: 2px;
    font-style: normal;
    font-size: 11.5px;
    line-height: 1.4;
    color: var(--ink-400);
  }
}

/* ---------------------------------------------------------- 系统默认 */
.td-sys {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.td-sys-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  font-size: 13px;
  font-weight: 500;
  color: var(--ink-800);

  em {
    font-style: normal;
    font-size: 11.5px;
    font-family: var(--font-mono);
    color: var(--ink-400);
  }
}

.td-hint {
  font-size: 12px;
  line-height: 1.6;
  color: var(--ink-400);
}

/* 选项底下的解释：比说明文字再轻一档，不抢缩略图的注意力 */
.td-note {
  font-size: 11.5px;
  line-height: 1.55;
  color: var(--ink-400);
}

.td-dim {
  color: var(--ink-300);
}

.td-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.td-foot {
  padding-top: 14px;
  border-top: 1px solid var(--line-soft);
  font-size: 11.5px;
  line-height: 1.6;
  color: var(--ink-400);
}
</style>
