<script setup lang="ts">
import { MdEditor } from 'md-editor-v3'
import type { ToolbarNames } from 'md-editor-v3'
import 'md-editor-v3/lib/style.css'

withDefaults(defineProps<{ modelValue: string; height?: string }>(), {
  height: '440px',
})
const emit = defineEmits<{ (e: 'update:modelValue', v: string): void }>()

/**
 * 只保留写作真正会用到的项。
 *
 * 图片按钮刻意不给：项目里没有独立的图床，点了会弹上传面板却无处可传，
 * 比根本没有这个按钮更糟。要插图就先走「封面地址」或富文本模式。
 */
const toolbars: ToolbarNames[] = [
  'bold', 'italic', 'strikeThrough', 'title', 'quote',
  'unorderedList', 'orderedList', 'task', '-',
  'code', 'codeRow', 'link', 'table', '-',
  'revoke', 'next', '=', 'preview', 'catalog',
]
</script>

<template>
  <MdEditor
    :model-value="modelValue"
    :toolbars="toolbars"
    :no-upload-img="true"
    :no-mermaid="true"
    :no-katex="true"
    :height="height"
    language="zh-CN"
    preview-theme="github"
    placeholder="用 Markdown 写正文，右侧实时预览。保存的是源码本身。"
    @update:model-value="emit('update:modelValue', $event)"
  />
</template>

<style scoped>
:deep(.md-editor) {
  border-radius: var(--r-md);
  border-color: var(--line);
}
</style>
