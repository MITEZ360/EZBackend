<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { EditorContent, useEditor } from '@tiptap/vue-3'
import StarterKit from '@tiptap/starter-kit'
import { ElMessage, ElMessageBox } from 'element-plus'

const props = defineProps<{ modelValue: string }>()
const emit = defineEmits<{ (e: 'update:modelValue', v: string): void }>()

/**
 * tiptap 的 isActive 不参与响应式，事务发生后靠这个计数让工具栏重算高亮。
 * 少了它，按钮永远是灰的，看起来像编辑器没生效。
 */
const tick = ref(0)

const editor = useEditor({
  content: props.modelValue,
  extensions: [
    StarterKit.configure({
      // 正文标题从 h2 起：h1 留给文章标题，避免正文里出现两个同级大标题
      heading: { levels: [2, 3] },
    }),
  ],
  editorProps: {
    attributes: { class: 'rich-body' },
  },
  onUpdate: ({ editor }) => {
    emit('update:modelValue', editor.getHTML())
  },
  onTransaction: () => {
    tick.value++
  },
})

// 外部改值（切换文章、点取消）时才回写；自己 emit 出去的 HTML 直接跳过，
// 否则每敲一个字都会 setContent 一次，光标被打回开头。
watch(
  () => props.modelValue,
  (v) => {
    const ed = editor.value
    if (!ed || ed.getHTML() === v) return
    ed.commands.setContent(v || '', { emitUpdate: false })
  },
)

onBeforeUnmount(() => editor.value?.destroy())

function on(name: string, attrs?: Record<string, unknown>) {
  tick.value // 读一下，让模板依赖这个计数
  return editor.value?.isActive(name, attrs) ?? false
}

function run(fn: () => void) {
  fn()
  tick.value++
}

function chain() {
  return editor.value?.chain().focus()
}

async function setLink() {
  const ed = editor.value
  if (!ed) return
  const prev = ed.getAttributes('link').href as string | undefined
  try {
    const { value } = await ElMessageBox.prompt('留空则移除链接', '设置链接', {
      inputValue: prev ?? '',
      inputPlaceholder: 'https://',
      confirmButtonText: '确定',
      cancelButtonText: '取消',
    })
    if (!value) {
      chain()?.extendMarkRange('link').unsetLink().run()
      return
    }
    if (!/^https?:\/\//i.test(value)) {
      ElMessage.warning('链接必须以 http:// 或 https:// 开头')
      return
    }
    chain()?.extendMarkRange('link').setLink({ href: value }).run()
  } catch {
    // 用户取消，不需要提示
  }
}
</script>

<template>
  <div class="rich">
    <div v-if="editor" class="rich-bar">
      <button type="button" :class="{ on: on('bold') }" title="加粗" @click="run(() => chain()?.toggleBold().run())">
        <b>B</b>
      </button>
      <button type="button" :class="{ on: on('italic') }" title="斜体" @click="run(() => chain()?.toggleItalic().run())">
        <i>I</i>
      </button>
      <button type="button" :class="{ on: on('strike') }" title="删除线" @click="run(() => chain()?.toggleStrike().run())">
        <s>S</s>
      </button>
      <button type="button" :class="{ on: on('code') }" title="行内代码" @click="run(() => chain()?.toggleCode().run())">
        <code>&lt;/&gt;</code>
      </button>
      <span class="sep" />
      <button type="button" :class="{ on: on('heading', { level: 2 }) }" title="二级标题" @click="run(() => chain()?.toggleHeading({ level: 2 }).run())">
        H2
      </button>
      <button type="button" :class="{ on: on('heading', { level: 3 }) }" title="三级标题" @click="run(() => chain()?.toggleHeading({ level: 3 }).run())">
        H3
      </button>
      <button type="button" :class="{ on: on('bulletList') }" title="无序列表" @click="run(() => chain()?.toggleBulletList().run())">
        • 列表
      </button>
      <button type="button" :class="{ on: on('orderedList') }" title="有序列表" @click="run(() => chain()?.toggleOrderedList().run())">
        1. 列表
      </button>
      <button type="button" :class="{ on: on('blockquote') }" title="引用" @click="run(() => chain()?.toggleBlockquote().run())">
        引用
      </button>
      <button type="button" :class="{ on: on('codeBlock') }" title="代码块" @click="run(() => chain()?.toggleCodeBlock().run())">
        代码块
      </button>
      <button type="button" :class="{ on: on('link') }" title="链接" @click="setLink">
        链接
      </button>
      <span class="sep" />
      <button type="button" title="清除格式" @click="run(() => chain()?.unsetAllMarks().clearNodes().run())">
        清除格式
      </button>
      <button type="button" title="撤销" @click="run(() => chain()?.undo().run())">撤销</button>
      <button type="button" title="重做" @click="run(() => chain()?.redo().run())">重做</button>
    </div>
    <EditorContent :editor="editor" class="rich-body-wrap" />
  </div>
</template>

<style scoped lang="scss">
.rich {
  border: 1px solid var(--line);
  border-radius: var(--r-md);
  overflow: hidden;
  background: var(--bg-card);
}

.rich-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 2px;
  padding: 6px 8px;
  border-bottom: 1px solid var(--line);
  background: var(--bg-subtle);

  button {
    padding: 4px 8px;
    font-size: 12px;
    line-height: 1.4;
    color: var(--ink-700);
    background: transparent;
    border: 1px solid transparent;
    border-radius: var(--r-sm, 4px);
    cursor: pointer;

    &:hover {
      background: var(--bg-card);
      border-color: var(--line);
    }

    &.on {
      color: var(--brand, #2563eb);
      background: var(--bg-card);
      border-color: currentColor;
    }
  }
}

.sep {
  width: 1px;
  height: 16px;
  margin: 0 4px;
  background: var(--line);
}

.rich-body-wrap {
  :deep(.rich-body) {
    min-height: 380px;
    max-height: 520px;
    overflow-y: auto;
    padding: 12px 16px;
    font-size: 14.5px;
    line-height: 1.9;
    color: var(--ink-800);
    outline: none;

    p {
      margin: 0 0 10px;
    }

    h2 {
      margin: 18px 0 10px;
      font-size: 19px;
    }

    h3 {
      margin: 16px 0 8px;
      font-size: 16px;
    }

    ul,
    ol {
      padding-left: 22px;
      margin: 0 0 10px;
    }

    blockquote {
      padding-left: 12px;
      margin: 0 0 10px;
      color: var(--ink-600);
      border-left: 3px solid var(--line);
    }

    pre {
      padding: 10px 12px;
      overflow-x: auto;
      background: var(--bg-subtle);
      border-radius: var(--r-sm, 4px);
    }

    code {
      font-family: var(--font-mono, monospace);
      font-size: 13px;
    }

    a {
      color: var(--brand, #2563eb);
      text-decoration: underline;
    }
  }
}
</style>
