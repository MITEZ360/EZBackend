<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { ArrowLeft, Key, Lock, Refresh, User } from '@element-plus/icons-vue'
import OtpInput from '@/components/OtpInput.vue'
import { authApi, oauthApi, type OAuthProvider } from '@/api/auth'
import { cnApi } from '@/api/cnauth'
import { ApiError } from '@/api/client'
import { hasModule } from '@/utils/modules'
import { useAuthStore } from '@/stores/auth'
import { useEnvironmentStore } from '@/stores/environment'
import { solveProof } from '@/utils/pow'

const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const isDev = import.meta.env.DEV
const auth = useAuthStore()
// 登录页也要能看出登录的是哪套环境：误登生产是所有多环境平台的头号事故。
const env = useEnvironmentStore()
/** 品牌名、图标与首字回退跟随参数配置的 site.name 与运行参数 app.icon，未取到或为空时回退默认品牌 */
const brandName = computed(() => env.siteName || 'Tenon')
const brandInitial = computed(() => brandName.value.slice(0, 1).toUpperCase())

const formRef = ref<FormInstance>()
const form = reactive({ username: '', password: '', captchaCode: '' })
const loading = ref(false)
const errorMsg = ref('')

const captcha = reactive({ enabled: false, id: '', image: '' })
// PoW 挑战：失败到阈值后由服务端下发，前端静默计算，用户看不到任何额外界面
const pow = reactive({ required: false, challenge: '', nonce: undefined as number | undefined })

/** 由后端配置下发的第三方登录渠道；未配置时整块不显示 */
const providers = ref<OAuthProvider[]>([])
/** 自助注册是否开放，由后端 public/cn-config 下发；未装配 cnauth 模块时恒为 false */
const registerEnabled = ref(false)
const oauthLoading = ref('')

/** credential：账号密码；totp：第二步动态码 */
const step = ref<'credential' | 'totp'>('credential')
const totpCode = ref('')
const recoveryMode = ref(false)
const recoveryCode = ref('')
const verifying = ref(false)

const rules = computed<FormRules>(() => ({
  username: [{ required: true, message: t('请输入用户名'), trigger: 'blur' }],
  password: [{ required: true, message: t('请输入密码'), trigger: 'blur' }],
  captchaCode: [{ required: true, message: t('请输入验证码'), trigger: 'blur' }],
}))

const redirect = computed(() => {
  const r = route.query.redirect
  return typeof r === 'string' && r.startsWith('/') ? r : '/dashboard'
})

async function loadCaptcha() {
  try {
    const res = await authApi.captcha()
    captcha.enabled = res.enabled
    captcha.id = res.captchaId
    captcha.image = res.image
    form.captchaCode = ''
  } catch {
    captcha.enabled = false
  }
}

/** 两步登录共用的凭据部分 */
function credentials(extra: { totpCode?: string; recoveryCode?: string }) {
  return {
    username: form.username.trim(),
    password: form.password,
    captchaId: captcha.enabled ? captcha.id : undefined,
    captchaCode: captcha.enabled ? form.captchaCode : undefined,
    powChallenge: pow.challenge || undefined,
    powNonce: pow.nonce,
    ...extra,
  }
}

function finish() {
  ElMessage.success(t('欢迎回来，{name}', { name: auth.displayName }))
  router.replace(redirect.value)
}

/** 统一处理登录失败：40104 进入第二步，其余展示后端文案 */
function handleFailure(err: unknown) {
  if (err instanceof ApiError && err.code === 40104) {
    step.value = 'totp'
    totpCode.value = ''
    recoveryCode.value = ''
    recoveryMode.value = false
    errorMsg.value = ''
    return
  }

  if (err instanceof ApiError) {
    errorMsg.value = err.message
    // 第二步失败时动态码已用掉，清空让用户重新输入
    if (step.value === 'totp') {
      totpCode.value = ''
      recoveryCode.value = ''
    }
    // 验证码被消费或过期，回到第一步重新取一张
    if (step.value === 'totp' && captcha.enabled && err.code === 40000) {
      backToCredential()
      errorMsg.value = t('验证已超时，请重新登录')
    }
    return
  }
  errorMsg.value = t('登录失败，请稍后重试')
}

/**
 * 登录失败后向服务端确认需要哪种人机校验。
 *
 * 服务端按失败次数阶梯下发，正常用户一次成功根本走不到这里。
 * 挑战一次一换：每次失败都要重新取，拿旧挑战重试会被拒。
 */
async function refreshVerification() {
  if (!form.username.trim()) return
  try {
    const v = await authApi.verification(form.username.trim())
    if (v.captchaRequired && !captcha.enabled) await loadCaptcha()
    if (!v.powRequired || !v.powChallenge) return

    pow.challenge = v.powChallenge
    pow.nonce = undefined
    // 计算期间给一句提示：难度随失败次数递增，极端情况下要等一两秒
    errorMsg.value = t('正在完成人机校验…')
    const nonce = solveProof(v.powChallenge, v.powDifficulty ?? 16)
    if (nonce < 0) {
      pow.challenge = ''
      errorMsg.value = t('人机校验计算失败，请重试')
      return
    }
    pow.nonce = nonce
    errorMsg.value = ''
  } catch {
    // 查询失败不阻断登录：下一次失败后还会再问一次
  }
}

async function submit() {
  errorMsg.value = ''
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) return

  loading.value = true
  try {
    await auth.login(credentials({}))
    finish()
  } catch (err) {
    handleFailure(err)
    if (step.value === 'credential') {
      // 先按服务端要求准备下一次尝试的校验，再刷新验证码图片
      await refreshVerification()
      if (captcha.enabled) await loadCaptcha()
    }
  } finally {
    loading.value = false
  }
}

async function verify() {
  const value = (recoveryMode.value ? recoveryCode.value : totpCode.value).trim()
  if (!value) {
    errorMsg.value = recoveryMode.value ? t('请输入恢复码') : t('请输入 6 位动态验证码')
    return
  }
  if (!recoveryMode.value && !/^\d{6}$/.test(value)) {
    errorMsg.value = t('动态验证码为 6 位数字')
    return
  }

  errorMsg.value = ''
  verifying.value = true
  try {
    await auth.login(
      credentials(
        recoveryMode.value ? { recoveryCode: value } : { totpCode: value },
      ),
    )
    finish()
  } catch (err) {
    handleFailure(err)
  } finally {
    verifying.value = false
  }
}

function backToCredential() {
  step.value = 'credential'
  errorMsg.value = ''
  totpCode.value = ''
  recoveryCode.value = ''
  recoveryMode.value = false
  if (captcha.enabled) void loadCaptcha()
}

function toggleRecovery() {
  recoveryMode.value = !recoveryMode.value
  errorMsg.value = ''
  totpCode.value = ''
  recoveryCode.value = ''
}

async function loadProviders() {
  try {
    const res = await oauthApi.providers()
    providers.value = res.providers ?? []
  } catch {
    providers.value = []
  }
}

/** 跳转到第三方授权页；回调会把令牌交回 /oauth/callback */
async function goOAuth(p: OAuthProvider) {
  oauthLoading.value = p.name
  try {
    const res = await oauthApi.authorize(p.name)
    window.location.href = res.url
  } catch {
    errorMsg.value = t('{name} 暂时不可用，请稍后重试', { name: p.label })
    oauthLoading.value = ''
  }
}

onMounted(() => {
  loadCaptcha()
  loadProviders()
  // 未装配 cnauth 模块时不探测，注册入口保持隐藏
  if (hasModule('cnauth')) {
    cnApi.publicConfig().then((cfg) => { registerEnabled.value = cfg.registerEnabled }).catch(() => {})
  }
  const err = route.query.oauth_error
  if (typeof err === 'string' && err) errorMsg.value = err
})
</script>

<template>
  <div class="login">
    <!-- 环境标识：顶部色带 + 角标。跨环境跳转后第一眼要能确认自己站在哪 -->
    <span v-if="env.color" class="env-stripe" aria-hidden="true" />
    <div v-if="env.label" class="env-flag">
      <span class="env-dot" />
      {{ env.label }}
    </div>
    <!-- 左：品牌叙事区 -->
    <section class="brand-side">
      <div class="brand-inner">
        <div class="brand-top">
          <div class="logo">
            <img v-if="env.siteIcon" :src="env.siteIcon" alt="" />
            <template v-else>{{ brandInitial }}</template>
          </div>
          <span class="logo-text">{{ brandName }}</span>
        </div>

        <div class="brand-copy">
          <h1>{{ $t('把基础设施') }}<br />{{ $t('做成可以长期依赖的东西') }}</h1>
          <p>
            {{ $t('权限、审计、任务、文件与可观测能力开箱可用，单二进制交付，也能按需拆成微服务。') }}
          </p>

          <ul class="points">
            <li>
              <span class="idx">01</span>
              <div>
                <strong>{{ $t('RBAC 与数据权限') }}</strong>
                <em>{{ $t('用户、角色、菜单三级模型，支持按部门范围过滤数据') }}</em>
              </div>
            </li>
            <li>
              <span class="idx">02</span>
              <div>
                <strong>{{ $t('全链路可观测') }}</strong>
                <em>{{ $t('结构化日志、Prometheus 指标与慢请求追踪') }}</em>
              </div>
            </li>
            <li>
              <span class="idx">03</span>
              <div>
                <strong>{{ $t('单体 / 微服务同一套代码') }}</strong>
                <em>{{ $t('切换配置即可在单进程与网关模式之间迁移') }}</em>
              </div>
            </li>
          </ul>
        </div>

        <div class="brand-foot">
          <span>© 2026 {{ brandName }}</span>
          <span class="ver">v1.0.0</span>
        </div>
      </div>
    </section>

    <!-- 右：登录表单 -->
    <section class="form-side">
      <div class="form-inner">
        <header class="form-head">
          <h2>{{ step === 'credential' ? $t('欢迎回来') : $t('两步验证') }}</h2>
          <p>
            {{
              step === 'credential'
                ? $t('登录以继续管理你的服务')
                : $t('该账号已开启两步验证，请完成安全校验')
            }}
          </p>
        </header>

        <el-form
          v-if="step === 'credential'"
          ref="formRef"
          :model="form"
          :rules="rules"
          label-position="top"
          size="large"
          @submit.prevent="submit"
        >
          <el-form-item :label="t('账号')" prop="username">
            <el-input
              v-model="form.username"
              :placeholder="t('请输入用户名')"
              autocomplete="username"
              :prefix-icon="User"
            />
          </el-form-item>

          <el-form-item :label="t('密码')" prop="password">
            <el-input
              v-model="form.password"
              type="password"
              :placeholder="t('请输入密码')"
              autocomplete="current-password"
              show-password
              :prefix-icon="Lock"
              @keyup.enter="submit"
            />
          </el-form-item>

          <el-form-item v-if="captcha.enabled" :label="t('验证码')" prop="captchaCode">
            <div class="captcha-row">
              <el-input
                v-model="form.captchaCode"
                :placeholder="t('请输入验证码')"
                maxlength="6"
                @keyup.enter="submit"
              />
              <button type="button" class="captcha-img" :title="t('点击刷新')" @click="loadCaptcha">
                <img v-if="captcha.image" :src="captcha.image" :alt="$t('验证码')" />
                <el-icon v-else><Refresh /></el-icon>
              </button>
            </div>
          </el-form-item>

          <p v-if="errorMsg" class="error">{{ errorMsg }}</p>

          <el-button type="primary" class="submit" :loading="loading" @click="submit">
            {{ loading ? t('登录中…') : t('登 录') }}
          </el-button>
        </el-form>

        <!-- 第二步：动态码 / 恢复码 -->
        <div v-else class="totp-panel">
          <button type="button" class="back" @click="backToCredential">
            <el-icon :size="13"><ArrowLeft /></el-icon>
            {{ t('返回重新登录') }}
          </button>

          <div class="totp-hint">
            <div class="totp-icon"><el-icon :size="18"><Key /></el-icon></div>
            <div class="totp-copy">
              <strong>{{ recoveryMode ? $t('输入恢复码') : $t('输入 6 位动态码') }}</strong>
              <p v-if="!recoveryMode">
                {{ $t('打开 Google Authenticator、Microsoft Authenticator、Duo、Bitwarden 等认证器查看当前验证码。') }}
              </p>
              <p v-else>{{ $t('恢复码为 10 位，格式如 7K3M9-QP2XR，每个只能使用一次。') }}</p>
            </div>
          </div>

          <OtpInput
            v-if="!recoveryMode"
            v-model="totpCode"
            class="otp-wrap"
            autofocus
            :disabled="verifying"
            @complete="verify"
          />
          <el-input
            v-else
            v-model="recoveryCode"
            class="recovery-input"
            size="large"
            maxlength="12"
            placeholder="XXXXX-XXXXX"
            @keyup.enter="verify"
          />

          <p v-if="errorMsg" class="error">{{ errorMsg }}</p>

          <el-button type="primary" class="submit" :loading="verifying" @click="verify">
            {{ verifying ? t('验证中…') : t('验证并登录') }}
          </el-button>

          <button type="button" class="switch-mode" @click="toggleRecovery">
            {{ recoveryMode ? $t('使用动态验证码') : $t('无法使用认证器？改用恢复码') }}
          </button>
        </div>

        <div v-if="step === 'credential' && providers.length" class="oauth">
          <div class="oauth-divider"><span>{{ t('或使用第三方账号') }}</span></div>
          <div class="oauth-list">
            <button
              v-for="p in providers"
              :key="p.name"
              type="button"
              class="oauth-btn"
              :disabled="oauthLoading !== ''"
              @click="goOAuth(p)"
            >
              <img v-if="p.icon" :src="p.icon" alt="" class="oauth-icon" />
              <span v-else class="oauth-fallback">{{ (p.label || p.name).slice(0, 1).toUpperCase() }}</span>
              <span>{{ oauthLoading === p.name ? $t('跳转中…') : p.label }}</span>
            </button>
          </div>
        </div>

        <div v-if="step === 'credential' && registerEnabled" class="register-entry">
          {{ $t('还没有账号？') }} <router-link to="/register">{{ $t('立即注册') }}</router-link>
        </div>

        <!-- 默认凭据只在开发环境提示，生产环境展示等于公开超管账号密码 -->
        <div v-if="step === 'credential' && isDev" class="hint">
          {{ $t('默认账号') }} <code>admin</code> / <code>Admin@123456</code>{{ $t('，登录后请尽快修改密码') }}
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped lang="scss">
.login {
  display: grid;
  grid-template-columns: 1.15fr 0.85fr;
  height: 100vh;
  height: 100dvh;
  background: var(--bg-card);
}

/* ---------------------------------------------------------- 品牌区 */
.brand-side {
  position: relative;
  overflow: hidden;
  background: #0a0c13;
  color: #fff;
  display: flex;

  /* 光晕 */
  &::before {
    content: '';
    position: absolute;
    top: -30%;
    left: -20%;
    width: 120%;
    height: 900px;
    /* 光晕：由品牌基色派生，系统默认换色后登录页跟着变 */
    background:
      radial-gradient(circle at 30% 34%, color-mix(in srgb, var(--brand-500) 52%, transparent), transparent 56%),
      radial-gradient(circle at 76% 10%, color-mix(in srgb, var(--brand-400) 26%, transparent), transparent 50%),
      radial-gradient(circle at 12% 92%, color-mix(in srgb, var(--brand-700) 32%, transparent), transparent 52%),
      radial-gradient(circle at 88% 78%, color-mix(in srgb, var(--brand-500) 14%, transparent), transparent 46%);
    filter: blur(8px);
  }

  /* 网格纹理，边缘渐隐 */
  &::after {
    content: '';
    position: absolute;
    inset: 0;
    background-image:
      linear-gradient(rgba(255, 255, 255, 0.05) 1px, transparent 1px),
      linear-gradient(90deg, rgba(255, 255, 255, 0.05) 1px, transparent 1px);
    background-size: 50px 50px;
    mask-image: radial-gradient(circle at 38% 40%, #000 28%, transparent 76%);
    -webkit-mask-image: radial-gradient(circle at 38% 40%, #000 28%, transparent 76%);
  }
}

.brand-inner {
  position: relative;
  z-index: 1;
  display: flex;
  flex-direction: column;
  width: 100%;
  padding: 40px 56px 36px;
}

.brand-top {
  display: flex;
  align-items: center;
  gap: 10px;
}

.logo {
  width: 32px;
  height: 32px;
  flex-shrink: 0;
  overflow: hidden;
  border-radius: 10px;
  display: grid;
  place-items: center;
  font-size: 16px;
  font-weight: 700;
  background: linear-gradient(135deg, var(--brand-500), var(--brand-700));
  box-shadow: 0 4px 14px color-mix(in srgb, var(--brand-600) 45%, transparent);

  img {
    width: 100%;
    height: 100%;
    display: block;
    object-fit: cover;
  }
}

.logo-text {
  font-size: 15px;
  font-weight: 600;
  letter-spacing: 0.02em;
}

.brand-copy {
  margin: auto 0;
  max-width: 480px;

  h1 {
    font-size: 34px;
    line-height: 1.32;
    font-weight: 600;
    letter-spacing: -0.018em;
    background: linear-gradient(180deg, #fff 30%, rgba(255, 255, 255, 0.72));
    -webkit-background-clip: text;
    background-clip: text;
    color: transparent;
  }

  > p {
    margin-top: 18px;
    font-size: 14px;
    line-height: 1.75;
    color: rgba(255, 255, 255, 0.56);
    max-width: 400px;
  }
}

.points {
  margin-top: 40px;
  display: flex;
  flex-direction: column;
  gap: 20px;

  li {
    display: flex;
    gap: 14px;
  }

  .idx {
    flex-shrink: 0;
    width: 26px;
    padding-top: 1px;
    font-size: 11px;
    font-weight: 600;
    letter-spacing: 0.04em;
    color: rgba(129, 140, 248, 0.9);
    font-variant-numeric: tabular-nums;
  }

  strong {
    display: block;
    font-size: 13.5px;
    font-weight: 500;
    color: rgba(255, 255, 255, 0.92);
  }

  em {
    display: block;
    margin-top: 3px;
    font-size: 12.5px;
    font-style: normal;
    line-height: 1.6;
    color: rgba(255, 255, 255, 0.42);
  }
}

.brand-foot {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 11.5px;
  color: rgba(255, 255, 255, 0.34);

  .ver {
    padding: 1px 7px;
    border-radius: 999px;
    border: 1px solid rgba(255, 255, 255, 0.12);
  }
}

/* ---------------------------------------------------------- 表单区 */
.form-side {
  display: grid;
  place-items: center;
  padding: 40px;
  background: var(--bg-card);
}

.form-inner {
  width: 100%;
  max-width: 352px;
}

.form-head {
  margin-bottom: 28px;

  h2 {
    font-size: 24px;
    font-weight: 650;
    letter-spacing: -0.02em;
    color: var(--ink-900);
  }

  p {
    margin-top: 7px;
    font-size: 13px;
    color: var(--ink-500);
  }
}

:deep(.el-form-item__label) {
  font-size: 12.5px;
  font-weight: 500;
  color: var(--ink-700);
  padding-bottom: 6px;
}

:deep(.el-input__wrapper) {
  min-height: 44px;
  border-radius: 10px;
  padding: 1px 13px;
}

.captcha-row {
  display: flex;
  gap: 10px;
  width: 100%;

  :deep(.el-input) {
    flex: 1;
  }
}

.captcha-img {
  width: 104px;
  height: 44px;
  flex-shrink: 0;
  padding: 0;
  border: 1px solid var(--ink-200);
  border-radius: 10px;
  background: var(--ink-50);
  cursor: pointer;
  overflow: hidden;
  display: grid;
  place-items: center;
  color: var(--ink-400);
  transition: border-color 0.15s ease;

  &:hover {
    border-color: var(--ink-300);
  }

  img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
}

.error {
  margin: -4px 0 14px;
  padding: 9px 12px;
  border-radius: 8px;
  background: var(--danger-bg);
  color: var(--danger-deep);
  font-size: 12.5px;
}

.submit {
  width: 100%;
  height: 44px;
  margin-top: 6px;
  border-radius: 10px;
  font-size: 14px;
  font-weight: 500;
  letter-spacing: 0.04em;
}

/* ------------------------------------------------------------ 两步验证 */
.totp-panel {
  display: flex;
  flex-direction: column;
  gap: 14px;

  .error {
    margin: 0;
  }
}

.back {
  align-self: flex-start;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 0;
  border: none;
  background: none;
  font-size: 12.5px;
  color: var(--ink-500);
  cursor: pointer;

  &:hover {
    color: var(--ink-800);
  }
}

.totp-hint {
  display: flex;
  gap: 11px;
  padding: 13px 14px;
  border-radius: var(--r-md);
  background: var(--ink-50);
}

.totp-icon {
  width: 36px;
  height: 36px;
  flex-shrink: 0;
  display: grid;
  place-items: center;
  border-radius: 10px;
  color: #fff;
  background: linear-gradient(135deg, var(--brand-500), var(--brand-700));
  box-shadow: 0 3px 10px color-mix(in srgb, var(--brand-600) 24%, transparent);
}

.totp-copy {
  min-width: 0;

  strong {
    display: block;
    font-size: 13px;
    font-weight: 600;
    color: var(--ink-900);
  }

  p {
    margin-top: 4px;
    font-size: 12px;
    line-height: 1.6;
    color: var(--ink-500);
  }
}

.otp-wrap {
  justify-content: space-between;
}

.recovery-input {
  :deep(.el-input__inner) {
    font-family: var(--font-mono);
    letter-spacing: 0.16em;
    text-transform: uppercase;
  }
}

.switch-mode {
  align-self: center;
  padding: 2px 4px;
  border: none;
  background: none;
  font-size: 12.5px;
  color: var(--brand-600);
  cursor: pointer;

  &:hover {
    color: var(--brand-700);
    text-decoration: underline;
  }
}

/* ---------------------------------------------------------- 第三方登录 */
.oauth {
  margin-top: 26px;
}

/* 自助注册入口：只在后端开启注册时出现 */
.register-entry {
  margin-top: 18px;
  text-align: center;
  font-size: 13px;
  color: var(--ink-400);

  a {
    color: var(--brand-600);
    font-weight: 500;
    text-decoration: none;

    &:hover {
      text-decoration: underline;
    }
  }
}

.oauth-divider {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 16px;
  font-size: 12px;
  color: var(--ink-400);

  &::before,
  &::after {
    content: '';
    flex: 1;
    height: 1px;
    background: var(--ink-100);
  }
}

.oauth-list {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
}

.oauth-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  min-width: 132px;
  padding: 9px 14px;
  border: 1px solid var(--ink-100);
  border-radius: 8px;
  background: var(--bg-card);
  font-size: 13px;
  color: var(--ink-700);
  cursor: pointer;
  transition: border-color 0.18s, box-shadow 0.18s, transform 0.18s;

  &:hover:not(:disabled) {
    border-color: var(--brand-600);
    box-shadow: 0 2px 10px rgba(15, 23, 42, 0.06);
    transform: translateY(-1px);
  }

  &:disabled {
    opacity: 0.6;
    cursor: not-allowed;
  }
}

.oauth-icon,
.oauth-fallback {
  width: 20px;
  height: 20px;
  flex-shrink: 0;
  border-radius: 5px;
  object-fit: contain;
}

.oauth-fallback {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: var(--brand-600);
  color: #fff;
  font-size: 11px;
  font-weight: 600;
}

.hint {
  margin-top: 16px;
  font-size: 12px;
  line-height: 1.7;
  color: var(--ink-400);
  text-align: center;

  code {
    padding: 1px 5px;
    border-radius: 4px;
    background: var(--ink-100);
    font-family: var(--font-mono);
    font-size: 11.5px;
    color: var(--ink-600);
  }
}

/* ---------------------------------------------------------- 环境标识 */
.env-stripe {
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  height: 3px;
  z-index: 20;
  background: var(--env-color, var(--brand-500));
}

.env-flag {
  position: fixed;
  top: 16px;
  right: 18px;
  z-index: 20;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 11px;
  border-radius: var(--r-full);
  background: var(--env-color-soft, var(--ink-100));
  color: var(--env-color, var(--ink-600));
  font-size: 12px;
  font-weight: 600;
}

.env-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--env-color, var(--brand-500));
}

/* ---------------------------------------------------------- 响应式 */
@media (max-width: 900px) {
  .login {
    grid-template-columns: 1fr;
  }

  .brand-side {
    display: none;
  }
}
</style>
