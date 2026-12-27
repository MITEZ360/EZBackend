<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, type UploadRequestOptions } from 'element-plus'
import { Delete, Upload } from '@element-plus/icons-vue'
import { fileApi } from '@/api/file'

/**
 * 系统图标（app.icon）编辑控件。
 *
 * 与业务图标（IconField）不同：站点图标没有主色配置，只负责上传/填写一个
 * 可公开访问的图片地址；预览在无图时用名称首字与品牌底色兜底，与线上
 * 侧栏、登录页的呈现保持一致。
 */
const props = withDefaults(
  defineProps<{
    modelValue?: string
    /** 无图标时显示的首字，通常传当前服务名称 */
    fallback?: string
    disabled?: boolean
  }>(),
  { modelValue: '', fallback: 'Tenon', disabled: false },
)

const emit = defineEmits<{ 'update:modelValue': [value: string] }>()
const { t } = useI18n()
const uploading = ref(false)

const initial = computed(() => (props.fallback || 'Tenon').trim().slice(0, 1).toUpperCase() || 'T')

async function doUpload(options: UploadRequestOptions) {
  const file = options.file
  if (!file.type.startsWith('image/')) {
    ElMessage.error(t('请选择图片文件'))
    return
  }
  if (file.size > 512 * 1024) {
    ElMessage.error(t('图标建议不超过 512KB'))
    return
  }
  uploading.value = true
  try {
    const form = new FormData()
    form.append('file', file)
    const res = await fileApi.upload(form)
    emit('update:modelValue', res.url)
    ElMessage.success(t('图标已上传'))
  } finally {
    uploading.value = false
  }
}

function clear() {
  emit('update:modelValue', '')
}
</script>

<template>
  <div class="icon-field">
    <div class="preview">
      <img v-if="modelValue" :src="modelValue" alt="" />
      <span v-else class="initial">{{ initial }}</span>
    </div>
    <div class="ops">
      <div class="row">
        <el-upload
          :show-file-list="false"
          :disabled="disabled"
          accept=".png,.jpg,.jpeg,.webp,.gif,.bmp"
          :http-request="doUpload"
        >
          <el-button size="small" :icon="Upload" :loading="uploading" :disabled="disabled">
            {{ $t('上传图标') }}
          </el-button>
        </el-upload>
        <el-button
          v-if="modelValue"
          size="small"
          link
          type="danger"
          :icon="Delete"
          :disabled="disabled"
          @click="clear"
        >
          {{ $t('移除') }}
        </el-button>
      </div>
      <el-input
        :model-value="modelValue"
        size="small"
        :disabled="disabled"
        :placeholder="$t('也可直接填写图片地址')"
        maxlength="512"
        clearable
        @update:model-value="emit('update:modelValue', $event)"
      />
    </div>
  </div>
</template>

<style scoped lang="scss">
.icon-field {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  width: 100%;
}

.preview {
  width: 48px;
  height: 48px;
  flex: none;
  overflow: hidden;
  display: grid;
  place-items: center;
  border-radius: 12px;
  background: linear-gradient(135deg, var(--brand-500), var(--brand-700));
  box-shadow: inset 0 0 0 1px rgba(0, 0, 0, 0.06);

  img {
    width: 100%;
    height: 100%;
    display: block;
    object-fit: cover;
  }
}

.initial {
  color: #fff;
  font-size: 20px;
  font-weight: 700;
  text-shadow: 0 1px 2px rgba(0, 0, 0, 0.18);
}

.ops {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.row {
  display: flex;
  align-items: center;
  gap: 8px;
}
</style>
