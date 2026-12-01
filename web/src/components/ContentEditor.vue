<script setup lang="ts">
import { computed, defineAsyncComponent } from 'vue'
import { ElMessage } from 'element-plus'
import { CONTENT_FORMATS, FORMAT_LABEL, type ContentFormat } from '@/utils/content'

/**
 * 两个编辑器都不小：md-editor 带 codemirror + markdown-it，tiptap 带 prosemirror。
 * 异步加载，不开编辑抽屉就不下载——后台首屏不该为一次偶发编辑背上 400KB。
 */
const MarkdownEditor = defineAsyncComponent(() => import('./MarkdownEditor.vue'))
const RichTextEditor = defineAsyncComponent(() => import('./RichTextEditor.vue'))

const props = withDefaults(
  defineProps<{ modelValue: string; format?: string; rows?: number }>(),
  { format: 'plain', rows: 14 },
)

const emit = defineEmits<{
  (e: 'update:modelValue', v: string): void
  (e: 'update:format', v: ContentFormat): void
}>()

const current = computed<ContentFormat>(() =>
  (CONTENT_FORMATS as string[]).includes(props.format) ? (props.format as ContentFormat) : 'plain',
)

const HINTS: Record<ContentFormat, string> = {
  plain: '原样存储，换行即分段。爬虫抓来的纯文字稿用这个。',
  markdown: '存 Markdown 源码，右侧实时预览。',
  html: '所见即所得，存 HTML 片段。需要排版时用这个。',
}

/**
 * 切换格式不自动转换内容。
 *
 * md→html 有损（脚注、代码语言标签会丢），html→md 更不可逆，
 * 自动转一把再让运营保存，等于悄悄改稿子。只改解释方式，由人决定要不要重写。
 */
function switchFormat(v: string | number | boolean | undefined) {
  const next = String(v) as ContentFormat
  if (next === current.value) return
  emit('update:format', next)
  if (props.modelValue.trim()) {
    ElMessage.info(`已切到${FORMAT_LABEL[next]}：正文没有被转换，将按新格式解释`)
  }
}
</script>

<template>
  <div class="ce">
    <div class="ce-head">
      <el-radio-group :model-value="current" size="small" @update:model-value="switchFormat">
        <el-radio-button v-for="f in CONTENT_FORMATS" :key="f" :value="f">
          {{ FORMAT_LABEL[f] }}
        </el-radio-button>
      </el-radio-group>
      <span class="ce-hint">{{ HINTS[current] }}</span>
    </div>

    <el-input
      v-if="current === 'plain'"
      :model-value="modelValue"
      type="textarea"
      :rows="rows"
      maxlength="200000"
      show-word-limit
      placeholder="正文内容"
      @update:model-value="emit('update:modelValue', $event)"
    />

    <MarkdownEditor
      v-else-if="current === 'markdown'"
      :model-value="modelValue"
      @update:model-value="emit('update:modelValue', $event)"
    />

    <RichTextEditor
      v-else
      :model-value="modelValue"
      @update:model-value="emit('update:modelValue', $event)"
    />
  </div>
</template>

<style scoped lang="scss">
.ce-head {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 10px;
}

.ce-hint {
  font-size: 12px;
  color: var(--ink-500);
}
</style>
