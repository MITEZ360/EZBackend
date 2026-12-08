<script setup lang="ts">
/**
 * 重置密码弹窗。
 *
 * 独立成组件不是为复用，是为可测：这段逻辑曾经写在 1300 行的用户页里，
 * 唯一能验证它的手段是起服务、开浏览器、点进去看 —— 于是「确认按钮点了没反应」
 * 这种问题只能靠人工发现。现在它是个自带 props/emit 的组件，单测可以直接
 * 点按钮并断言「接口被调用了」。
 *
 * 三个行为是刻意的，改动前请先看 tests/components/ResetPasswordDialog.spec.ts：
 *   1. 两次输入不一致不发请求（在字段上拦下，不是提交后才报错）；
 *   2. 提交失败不关窗 —— 关掉等于把刚输的两遍口令丢掉；
 *   3. 提交中不可重复点击。
 */
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, type FormInstance } from 'element-plus'
import { userApi } from '@/api/user'
import { confirmFieldRules, isStrongPassword, passwordFieldRules } from '@/utils/password'

const props = defineProps<{
  /** 弹窗可见性，配合 v-model 使用 */
  modelValue: boolean
  /** 被重置的用户；null 表示还没选中（提交时直接忽略） */
  target: { id: string; nickname?: string } | null
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  /** 重置成功，调用方据此刷新列表或提示 */
  done: []
}>()

const { t } = useI18n()

const formRef = ref<FormInstance>()
const submitting = ref(false)
const form = reactive({ password: '', confirm: '' })

const visible = computed({
  get: () => props.modelValue,
  set: (v: boolean) => emit('update:modelValue', v),
})

const messages = computed(() => ({
  required: t('请输入新密码'),
  weak: t('密码需 8-64 位且包含大小写字母与数字'),
  confirmRequired: t('请再次输入新密码'),
  confirmMismatch: t('两次输入的密码不一致'),
}))

const rules = computed(() => ({
  ...passwordFieldRules(messages.value),
  ...confirmFieldRules('confirm', () => form.password, messages.value),
}))

// 先填确认、再回头改新密码时，确认框的结论要跟着变，
// 否则会留下一条过期的「一致」，提交时才炸。
watch(
  () => form.password,
  () => {
    if (form.confirm) formRef.value?.validateField('confirm').catch(() => {})
  },
)

watch(
  () => props.modelValue,
  (open) => {
    if (!open) return
    form.password = ''
    form.confirm = ''
    nextTick(() => formRef.value?.clearValidate())
  },
)

function reset() {
  form.password = ''
  form.confirm = ''
}

/**
 * 提交前自己再判一次。
 *
 * el-form 的规则只负责「红字提示」，不能当作唯一闸门：规则被改坏、或者
 * UI 框架的校验没生效时，空口令/两次不一致会被直接发到后端。这类失败在
 * 界面上表现为「点了确认没反应」，是最难查的一种。
 */
function invalidReason(): string | null {
  if (!isStrongPassword(form.password)) return t('密码需 8-64 位且包含大小写字母与数字')
  if (form.confirm !== form.password) return t('两次输入的密码不一致')
  return null
}

async function submit() {
  if (submitting.value) return
  const target = props.target
  if (!target) return

  const f = formRef.value
  // 先让字段级红字出来（el-form 顺带负责滚动到出错字段）
  const spotlighted = await f?.validate().catch(() => false)
  const reason = invalidReason()
  if (reason) {
    // 规则没拦住但确实不该提交：不能静默返回，否则就是用户口中的
    // 「按钮点了没反应」。正常情况红字已经出现，这里只兜底补一句提示。
    if (spotlighted) ElMessage.error(reason)
    return
  }

  submitting.value = true
  try {
    await userApi.resetPassword(target.id, form.password)
    ElMessage.success(t('密码已重置'))
    visible.value = false
    emit('done')
  } catch {
    // 全局拦截器已经弹过错误提示；这里只保证弹窗留着、按钮可再点。
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <el-dialog
    v-model="visible"
    :title="$t('重置密码')"
    width="460px"
    append-to-body
    :close-on-click-modal="false"
    @closed="reset"
  >
    <p class="pwd-tip">
      {{ $t('为用户「{name}」设置新密码，需包含大小写字母与数字，至少 8 位。', { name: target?.nickname || '' }) }}
    </p>
    <el-form
      ref="formRef"
      :model="form"
      :rules="rules"
      label-position="top"
      @submit.prevent="submit"
    >
      <el-form-item :label="$t('新密码')" prop="password">
        <el-input
          v-model="form.password"
          type="password"
          show-password
          autocomplete="new-password"
          :placeholder="$t('8-64 位，含大小写与数字')"
          data-test="pwd-new"
        />
      </el-form-item>
      <el-form-item :label="$t('确认新密码')" prop="confirm">
        <el-input
          v-model="form.confirm"
          type="password"
          show-password
          autocomplete="new-password"
          :placeholder="$t('请再次输入新密码')"
          data-test="pwd-confirm"
          @keyup.enter="submit"
        />
      </el-form-item>
    </el-form>
    <p class="pwd-hint">{{ $t('重置后该用户所有会话立即失效，需用新密码重新登录。') }}</p>

    <template #footer>
      <el-button data-test="pwd-cancel" @click="visible = false">{{ $t('取消') }}</el-button>
      <el-button data-test="pwd-submit" type="primary" :loading="submitting" @click="submit">
        {{ $t('确认重置') }}
      </el-button>
    </template>
  </el-dialog>
</template>

<style scoped>
.pwd-tip {
  margin: 0 0 14px;
  font-size: 13px;
  line-height: 1.6;
  color: var(--ink-600);
}

.pwd-hint {
  margin: 8px 0 0;
  font-size: 12px;
  line-height: 1.6;
  color: var(--ink-400);
}
</style>
