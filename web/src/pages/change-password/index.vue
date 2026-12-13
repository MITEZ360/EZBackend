<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { authApi } from '@/api/auth'
import { useAuthStore } from '@/stores/auth'
import { translate } from '@/i18n'
import { confirmFieldRules, passwordFieldRules, type PasswordMessages } from '@/utils/password'

// 强制改密页：口令由管理员设定（或 prod 一次性初始口令）时，其他页面一律
// 被守卫拦回这里。后端在 middleware.RequirePasswordChanged 有同名闸门，
// 这一页只负责把流程走完，不承担安全判断。

const router = useRouter()
const auth = useAuthStore()
const formRef = ref<FormInstance>()
const saving = ref(false)

const form = reactive({ oldPassword: '', newPassword: '', confirm: '' })

const pwdMessages = computed<PasswordMessages>(() => ({
  required: translate('请输入新密码'),
  weak: translate('密码需 8-64 位且包含大小写字母与数字'),
  confirmRequired: translate('请再次输入新密码'),
  confirmMismatch: translate('两次输入的密码不一致'),
}))

// 复用与新建用户、重置密码同一套口令规则：策略只有一份，改后端时不会漏改。
const rules = computed<FormRules>(() => ({
  oldPassword: [{ required: true, message: translate('请输入当前密码'), trigger: 'blur' }],
  ...passwordFieldRules(pwdMessages.value),
  ...confirmFieldRules('confirm', () => form.newPassword, pwdMessages.value),
}))

async function submit() {
  const ok = await formRef.value?.validate().catch(() => false)
  if (!ok) return
  saving.value = true
  try {
    await authApi.changePassword({ oldPassword: form.oldPassword, newPassword: form.newPassword })
    ElMessage.success(translate('密码已修改，请重新登录'))
    // 后端改密会作废全部会话（含当前），本地令牌必须同步清掉，
    // 否则下一次请求拿着已失效的令牌，用户看到的是「莫名 401」。
    auth.reset()
    await router.replace({ name: 'login' })
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="force-reset">
    <el-card class="force-reset__card" shadow="never">
      <h1 class="force-reset__title">{{ translate('修改初始密码') }}</h1>
      <p class="force-reset__hint">
        {{ translate('当前密码由管理员设定，修改后才能继续使用系统。') }}
      </p>
      <el-form ref="formRef" :model="form" :rules="rules" label-position="top" @submit.prevent="submit">
        <el-form-item :label="translate('当前密码')" prop="oldPassword">
          <el-input v-model="form.oldPassword" type="password" show-password autocomplete="current-password" />
        </el-form-item>
        <el-form-item :label="translate('新密码')" prop="newPassword">
          <el-input v-model="form.newPassword" type="password" show-password autocomplete="new-password" />
        </el-form-item>
        <el-form-item :label="translate('确认新密码')" prop="confirm">
          <el-input v-model="form.confirm" type="password" show-password autocomplete="new-password" />
        </el-form-item>
        <el-button type="primary" native-type="submit" class="force-reset__submit" :loading="saving">
          {{ translate('确认修改') }}
        </el-button>
      </el-form>
    </el-card>
  </div>
</template>

<style scoped>
.force-reset {
  display: flex;
  min-height: 100vh;
  align-items: center;
  justify-content: center;
  background: var(--el-bg-color-page);
  padding: 24px;
}

.force-reset__card {
  width: 100%;
  max-width: 420px;
  border-radius: var(--el-border-radius-base);
}

.force-reset__title {
  margin: 0 0 8px;
  font-size: 18px;
  font-weight: 500;
  color: var(--el-text-color-primary);
}

.force-reset__hint {
  margin: 0 0 20px;
  font-size: 13px;
  line-height: 1.6;
  color: var(--el-text-color-secondary);
}

.force-reset__submit {
  width: 100%;
  margin-top: 4px;
}
</style>
