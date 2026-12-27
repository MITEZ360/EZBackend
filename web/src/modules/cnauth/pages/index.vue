<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { cnApi } from '@/api/cnauth'
import { tokenStore } from '@/api/client'
import { useAuthStore } from '@/stores/auth'

const { t } = useI18n()
const router = useRouter()
const auth = useAuthStore()

const formRef = ref<FormInstance>()
const form = reactive({
  username: '',
  password: '',
  nickname: '',
  phone: '',
  code: '',
  email: '',
  emailCode: '',
})
const loading = ref(false)
const sending = ref(false)
const countdown = ref(0)
let timer: ReturnType<typeof setInterval> | undefined
/** 注册渠道由后端开关决定：优先邮箱；未开放邮箱时回退短信 */
const mode = ref<'email' | 'sms'>('sms')

const rules = computed<FormRules>(() => {
  const base: FormRules = {
    username: [{ required: true, message: t('请输入用户名'), trigger: 'blur' }],
    password: [{ required: true, message: t('请输入密码'), trigger: 'blur' }],
  }
  if (mode.value === 'email') {
    base.email = [
      { required: true, message: t('请输入邮箱'), trigger: 'blur' },
      { type: 'email', message: t('请输入正确的邮箱'), trigger: 'blur' },
    ]
    base.emailCode = [{ required: true, message: t('请输入邮箱验证码'), trigger: 'blur' }]
  } else {
    base.phone = [{ required: true, message: t('请输入手机号'), trigger: 'blur' }]
    base.code = [{ required: true, message: t('请输入短信验证码'), trigger: 'blur' }]
  }
  return base
})

const codeLabel = computed(() =>
  countdown.value > 0 ? `${countdown.value}${t('秒后重试')}` : t('获取验证码'),
)

function startCountdown() {
  countdown.value = 60
  timer = setInterval(() => {
    if (--countdown.value <= 0 && timer) clearInterval(timer)
  }, 1000)
}

onMounted(async () => {
  try {
    const cfg = await cnApi.publicConfig()
    if (cfg.emailRegisterEnabled) mode.value = 'email'
    if (!cfg.registerEnabled || (!cfg.emailRegisterEnabled && !cfg.smsLoginEnabled)) {
      ElMessage.warning(t('注册未开放'))
      router.replace('/login')
    }
  } catch {
    router.replace('/login')
  }
})

onUnmounted(() => timer && clearInterval(timer))

async function sendCode() {
  if (mode.value === 'email') {
    if (!form.email || !/^\S+@\S+\.\S+$/.test(form.email)) {
      ElMessage.warning(t('请输入正确的邮箱'))
      return
    }
    sending.value = true
    try {
      await cnApi.sendEmailCode({ email: form.email, scene: 'register' })
      ElMessage.success(t('验证码已发送'))
      startCountdown()
    } finally {
      sending.value = false
    }
    return
  }
  if (!/^1[3-9]\d{9}$/.test(form.phone)) {
    ElMessage.warning(t('请输入正确的手机号'))
    return
  }
  sending.value = true
  try {
    await cnApi.sendCode({ phone: form.phone, scene: 'register' })
    ElMessage.success(t('验证码已发送'))
    startCountdown()
  } finally {
    sending.value = false
  }
}

async function submit() {
  if (!formRef.value) return
  await formRef.value.validate()
  loading.value = true
  try {
    const payload =
      mode.value === 'email'
        ? {
            username: form.username,
            password: form.password,
            nickname: form.nickname,
            email: form.email,
            emailCode: form.emailCode,
          }
        : {
            username: form.username,
            password: form.password,
            nickname: form.nickname,
            phone: form.phone,
            code: form.code,
          }
    const res = await cnApi.register(payload)
    tokenStore.save(res.token.accessToken, res.token.refreshToken)
    await auth.loadProfile()
    ElMessage.success(t('注册成功'))
    router.replace('/dashboard')
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="register-page">
    <el-card class="register-card">
      <h2>{{ t('用户注册') }}</h2>
      <p class="subtle">
        {{ t('已有账号？') }}
        <router-link to="/login">{{ t('返回登录') }}</router-link>
      </p>
      <el-form ref="formRef" :model="form" :rules="rules" label-position="top" @submit.prevent="submit">
        <el-form-item :label="t('用户名')" prop="username">
          <el-input v-model="form.username" autocomplete="username" />
        </el-form-item>
        <el-form-item :label="t('密码')" prop="password">
          <el-input v-model="form.password" type="password" show-password autocomplete="new-password" />
        </el-form-item>
        <el-form-item :label="t('昵称')">
          <el-input v-model="form.nickname" />
        </el-form-item>
        <template v-if="mode === 'email'">
          <el-form-item :label="t('邮箱')" prop="email">
            <el-input v-model="form.email" autocomplete="email" />
          </el-form-item>
          <el-form-item :label="t('邮箱验证码')" prop="emailCode">
            <el-input v-model="form.emailCode" inputmode="numeric" maxlength="6">
              <template #append>
                <el-button :loading="sending" :disabled="countdown > 0" @click="sendCode">
                  {{ codeLabel }}
                </el-button>
              </template>
            </el-input>
          </el-form-item>
        </template>
        <template v-else>
          <el-form-item :label="t('手机号')" prop="phone">
            <el-input v-model="form.phone" inputmode="numeric" maxlength="11" />
          </el-form-item>
          <el-form-item :label="t('短信验证码')" prop="code">
            <el-input v-model="form.code" inputmode="numeric" maxlength="6">
              <template #append>
                <el-button :loading="sending" :disabled="countdown > 0" @click="sendCode">
                  {{ codeLabel }}
                </el-button>
              </template>
            </el-input>
          </el-form-item>
        </template>
        <el-button type="primary" class="submit" :loading="loading" @click="submit">
          {{ t('注册') }}
        </el-button>
      </el-form>
    </el-card>
  </div>
</template>

<style scoped lang="scss">
.register-page {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
}
.register-card {
  width: 440px;
  max-width: 100%;
  h2 { margin: 0 0 4px; }
  .subtle { color: var(--el-text-color-secondary); font-size: 13px; margin-bottom: 20px; }
  .submit { width: 100%; }
}
</style>
