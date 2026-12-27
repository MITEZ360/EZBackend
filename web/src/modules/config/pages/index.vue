<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox, type FormInstance, type FormRules } from 'element-plus'
import { Plus, Refresh, Search } from '@element-plus/icons-vue'
import { configApi, type ConfigPayload } from '@/api/config'
import type { ConfigRow, ConfigValueType } from '@/api/types'
import { usePagedList } from '@/composables/usePagedList'
import { useEnvironmentStore } from '@/stores/environment'

const { t } = useI18n()
const env = useEnvironmentStore()

const groups = ref<string[]>([])

const { rows, total, loading, pager, filters, load, reload, changePage, changePageSize, resetFilters } =
  usePagedList<ConfigRow, { keyword: string; group?: string }>({
    fetcher: async (p) => {
      const res = await configApi.list({
        page: p.page,
        page_size: p.page_size,
        keyword: p.keyword || undefined,
        group: p.group || undefined,
      })
      // 分组候选项随列表累积：表里可能新增了分组，下拉要跟上
      const set = new Set(groups.value)
      for (const r of res.list ?? []) if (r.group) set.add(r.group)
      groups.value = [...set].sort()
      return res
    },
    filters: { keyword: '', group: '' },
    pageSize: 20,
  })

/* ---------------------------------------------------------------- 表单 */
const formVisible = ref(false)
const editingId = ref('')
const editingRow = ref<ConfigRow | null>(null)
const isEdit = computed(() => Boolean(editingId.value))
const isBuiltin = computed(() => Boolean(editingRow.value?.builtin))
const formRef = ref<FormInstance>()
const submitting = ref(false)

const typeOptions: { value: ConfigValueType; label: string }[] = [
  { value: 'string', label: '文本' },
  { value: 'text', label: '长文本' },
  { value: 'int', label: '整数' },
  { value: 'float', label: '小数' },
  { value: 'bool', label: '开关 (true/false)' },
  { value: 'select', label: '下拉选择' },
  { value: 'json', label: 'JSON' },
  { value: 'theme', label: '外观 JSON' },
]

const form = reactive<ConfigPayload>({
  key: '',
  value: '',
  name: '',
  group: 'default',
  encrypted: false,
  public: false,
  remark: '',
  type: 'string',
  options: [],
})

function validateValue(_rule: unknown, value: string, cb: (error?: Error) => void) {
  const v = String(value ?? '').trim()
  if (form.encrypted && v === '******') return cb()
  switch (form.type) {
    case 'bool':
      return v === 'true' || v === 'false'
        ? cb()
        : cb(new Error(t('布尔参数值只能是 true 或 false')))
    case 'int': {
      if (!/^-?\d+$/.test(v)) return cb(new Error(t('参数值必须是整数')))
      const n = Number(v)
      const min = editingRow.value?.min
      const max = editingRow.value?.max
      if (min !== undefined && n < min) return cb(new Error(t('参数值不能小于 {min}', { min })))
      if (max !== undefined && n > max) return cb(new Error(t('参数值不能大于 {max}', { max })))
      return cb()
    }
    case 'float':
      return v !== '' && Number.isFinite(Number(v))
        ? cb()
        : cb(new Error(t('参数值必须是数字')))
    case 'select':
      return v && (form.options ?? []).includes(v)
        ? cb()
        : cb(new Error(t('请选择有效的候选项')))
    case 'json':
    case 'theme':
      if (!v) return cb()
      try {
        JSON.parse(v)
        return cb()
      } catch {
        return cb(new Error(t('参数值必须是合法 JSON')))
      }
    default:
      return cb()
  }
}

const rules = computed<FormRules>(() => ({
  key: [
    { required: true, message: t('请输入配置键'), trigger: 'blur' },
    {
      pattern: /^[a-zA-Z][a-zA-Z0-9_.]{1,63}$/,
      message: t('字母开头，可含字母、数字、下划线与点'),
      trigger: 'blur',
    },
  ],
  name: [{ required: true, message: t('请输入配置名称'), trigger: 'blur' }],
  value: [{ validator: validateValue, trigger: 'blur' }],
}))

function resetForm() {
  Object.assign(form, {
    key: '',
    value: '',
    name: '',
    group: 'default',
    encrypted: false,
    public: false,
    remark: '',
    type: 'string',
    options: [],
  })
  formRef.value?.clearValidate()
}

function openCreate() {
  editingId.value = ''
  editingRow.value = null
  resetForm()
  if (filters.group) form.group = filters.group
  formVisible.value = true
}

function openEdit(row: ConfigRow) {
  editingId.value = row.id
  editingRow.value = row
  Object.assign(form, {
    key: row.key,
    // 后端约定：敏感项提交 ****** 表示保持原值不动
    value: row.encrypted ? '******' : row.value,
    name: row.name,
    group: row.group || 'default',
    encrypted: row.encrypted,
    public: row.public,
    remark: row.remark ?? '',
    type: row.type ?? 'string',
    options: [...(row.options ?? [])],
  })
  formRef.value?.clearValidate()
  formVisible.value = true
}

function onTypeChange() {
  if (form.type === 'bool' && form.value !== 'true' && form.value !== 'false') {
    form.value = 'true'
  } else if (form.type === 'select') {
    const opts = form.options ?? []
    if (!opts.includes(form.value)) form.value = opts[0] ?? ''
  }
  formRef.value?.clearValidate('value')
}

async function submitForm() {
  if (form.type === 'select' && !(form.options ?? []).length) {
    ElMessage.warning(t('请填写下拉候选项'))
    return
  }
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) return

  const payload: ConfigPayload = {
    ...form,
    options:
      form.type === 'select'
        ? (form.options ?? []).map((v) => v.trim()).filter(Boolean)
        : [],
  }
  submitting.value = true
  try {
    if (isEdit.value) {
      await configApi.update(editingId.value, payload)
      ElMessage.success(t('已保存'))
    } else {
      await configApi.create(payload)
      ElMessage.success(t('参数已创建'))
    }
    // 站点名称同时驱动浏览器标题、登录页与侧栏品牌，保存后立刻刷新公开环境信息。
    if (payload.key === 'site.name') {
      await env.loadCurrent(true)
    }
    formVisible.value = false
    load()
  } finally {
    submitting.value = false
  }
}

async function removeConfig(row: ConfigRow) {
  try {
    await ElMessageBox.confirm(
      t('删除参数「{name}」后，读取该键的业务将回退到默认值或报错。确定删除吗？', { name: row.name }),
      t('删除参数'),
      { confirmButtonText: t('删除'), cancelButtonText: t('取消'), type: 'error' },
    )
  } catch {
    return
  }
  await configApi.remove(row.id)
  ElMessage.success(t('已删除'))
  load()
}

onMounted(load)
</script>

<template>
  <div class="page">
    <div class="page-head">
      <div>
        <h1 class="page-title">{{ $t('参数配置') }}</h1>
        <p class="page-desc">{{ $t('集中管理运行期可调参数，支持敏感值加密与前端公开读取') }}</p>
      </div>
      <div class="page-actions">
        <el-button v-perm="'system:config:update'" type="primary" :icon="Plus" @click="openCreate">
          {{ $t('新增参数') }}
        </el-button>
      </div>
    </div>

    <div class="card">
      <div class="toolbar">
        <div class="toolbar-left">
          <el-input
            v-model="filters.keyword"
            :placeholder="$t('搜索参数名 / 键 / 备注')"
            :prefix-icon="Search"
            clearable
            style="width: 248px"
            @keyup.enter="reload"
            @clear="reload"
          />
          <el-select
            v-model="filters.group"
            :placeholder="$t('全部分组')"
            clearable
            filterable
            allow-create
            style="width: 150px"
            @change="reload"
          >
            <el-option v-for="g in groups" :key="g" :label="g" :value="g" />
          </el-select>
          <el-button @click="reload">{{ $t('查询') }}</el-button>
          <el-button text @click="resetFilters">{{ $t('重置') }}</el-button>
        </div>
        <div class="toolbar-right">
          <el-button :icon="Refresh" circle :title="$t('刷新')" @click="load" />
        </div>
      </div>

      <el-table v-loading="loading" :data="rows" row-key="id">
        <el-table-column :label="$t('参数名称')" min-width="180">
          <template #default="{ row }">
            <div class="cfg-cell">
              <span class="c-name">{{ row.name }}</span>
              <div class="c-tags">
                <span v-if="row.builtin" class="mini-tag is-builtin">{{ $t('内置') }}</span>
                <span v-if="row.public" class="mini-tag is-public">{{ $t('公开') }}</span>
                <span v-if="row.encrypted" class="mini-tag is-secret">{{ $t('加密') }}</span>
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column :label="$t('配置键')" min-width="200">
          <template #default="{ row }">
            <code class="cfg-key">{{ row.key }}</code>
          </template>
        </el-table-column>

        <el-table-column :label="$t('配置值')" min-width="220">
          <template #default="{ row }">
            <span v-if="row.encrypted" class="secret">••••••••</span>
            <el-switch
              v-else-if="row.type === 'bool'"
              :model-value="row.value === 'true'"
              disabled
              size="small"
            />
            <span v-else class="cfg-value" :title="row.value">{{ row.value || '—' }}</span>
          </template>
        </el-table-column>

        <el-table-column :label="$t('分组')" width="120">
          <template #default="{ row }">
            <el-tag size="small" type="info" effect="plain">{{ row.group || 'default' }}</el-tag>
          </template>
        </el-table-column>

        <el-table-column :label="$t('备注')" min-width="180">
          <template #default="{ row }">
            <span :class="row.remark ? 'muted' : 'dim'">{{ row.remark || '—' }}</span>
          </template>
        </el-table-column>

        <el-table-column :label="$t('操作')" width="120" align="left" fixed="right">
          <template #default="{ row }">
            <el-button v-perm="'system:config:update'" link type="primary" @click="openEdit(row)">
              {{ $t('编辑') }}
            </el-button>
            <el-button
              v-if="!row.builtin"
              v-perm="'system:config:update'"
              link
              type="danger"
              @click="removeConfig(row)"
            >
              {{ $t('删除') }}
            </el-button>
          </template>
        </el-table-column>
      </el-table>

      <div class="pager">
        <span class="total">{{ $t('共 {count} 项参数', { count: total }) }}</span>
        <el-pagination
          v-model:current-page="pager.page"
          v-model:page-size="pager.pageSize"
          :total="total"
          :page-sizes="[20, 50, 100]"
          layout="sizes, prev, pager, next"
          background
          @current-change="changePage"
          @size-change="changePageSize"
        />
      </div>
    </div>

    <el-dialog
      v-model="formVisible"
      :title="isEdit ? (isBuiltin ? $t('修改参数值') : $t('编辑参数')) : $t('新增参数')"
      width="620px"
      append-to-body
      :close-on-click-modal="false"
      destroy-on-close
    >
      <el-alert
        v-if="isBuiltin"
        class="builtin-alert"
        type="info"
        :closable="false"
        show-icon
        :title="$t('系统内置参数不支持删除或修改参数名，只能修改参数值')"
      />
      <el-form ref="formRef" :model="form" :rules="rules" label-position="top">
        <div class="form-grid">
          <el-form-item :label="$t('配置键')" prop="key">
            <el-input v-model="form.key" :disabled="isEdit" :placeholder="$t('如 site.title')" class="mono-input" />
          </el-form-item>
          <el-form-item :label="$t('参数名称')" prop="name">
            <el-input v-model="form.name" :disabled="isBuiltin" :placeholder="$t('如 站点标题')" />
          </el-form-item>
        </div>

        <div class="form-grid">
          <el-form-item :label="$t('值类型')">
            <el-select v-model="form.type" class="w-full" :disabled="isBuiltin" @change="onTypeChange">
              <el-option v-for="o in typeOptions" :key="o.value" :label="$t(o.label)" :value="o.value" />
            </el-select>
          </el-form-item>
          <el-form-item v-if="form.type === 'select'" :label="$t('候选项')">
            <el-select
              v-model="form.options"
              class="w-full"
              multiple
              filterable
              allow-create
              default-first-option
              :disabled="isBuiltin"
              :placeholder="$t('输入候选项后回车')"
            />
          </el-form-item>
        </div>

        <el-form-item :label="$t('配置值')" prop="value">
          <el-switch
            v-if="form.type === 'bool'"
            :model-value="form.value === 'true'"
            :active-text="$t('开启')"
            :inactive-text="$t('关闭')"
            @change="(v: any) => (form.value = v ? 'true' : 'false')"
          />
          <el-input-number
            v-else-if="form.type === 'int' || form.type === 'float'"
            :model-value="form.value === '' ? undefined : Number(form.value)"
            :min="editingRow?.min"
            :max="editingRow?.max"
            :step="form.type === 'float' ? 0.1 : 1"
            controls-position="right"
            style="width: 100%"
            @change="(v: any) => (form.value = v === undefined || v === null ? '' : String(v))"
          />
          <el-select v-else-if="form.type === 'select'" v-model="form.value" class="w-full" filterable>
            <el-option v-for="o in form.options ?? []" :key="o" :label="o" :value="o" />
          </el-select>
          <el-input
            v-else-if="form.type === 'text' || form.type === 'theme' || form.type === 'json'"
            v-model="form.value"
            type="textarea"
            :rows="form.type === 'theme' ? 3 : 2"
            :placeholder="form.type === 'json' || form.type === 'theme' ? $t('请输入合法 JSON') : $t('请输入参数值')"
          />
          <el-input
            v-else
            v-model="form.value"
            :type="form.encrypted ? 'password' : 'text'"
            :show-password="form.encrypted"
            :placeholder="form.encrypted ? $t('敏感值，保持 ****** 则不变更') : $t('请输入参数值')"
          />
        </el-form-item>

        <div class="form-grid">
          <el-form-item :label="$t('分组')">
            <el-input v-model="form.group" :disabled="isBuiltin" placeholder="default" />
          </el-form-item>
          <el-form-item :label="$t('权限属性')">
            <div class="switch-col">
              <el-switch v-model="form.public" :disabled="isBuiltin" :active-text="$t('公开')" :inactive-text="$t('私有')" />
              <span class="switch-hint">{{ $t('公开参数允许未登录读取') }}</span>
            </div>
          </el-form-item>
        </div>

        <el-form-item :label="$t('加密存储')">
          <el-switch v-model="form.encrypted" :disabled="isBuiltin" :active-text="$t('加密')" :inactive-text="$t('明文')" />
          <span class="switch-hint">{{ $t('密钥、令牌等敏感值建议加密，列表中将以掩码展示') }}</span>
        </el-form-item>

        <el-form-item :label="$t('备注')">
          <el-input v-model="form.remark" type="textarea" :rows="2" :disabled="isBuiltin" maxlength="255" show-word-limit />
        </el-form-item>
      </el-form>

      <template #footer>
        <el-button @click="formVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="submitting" @click="submitForm">{{ $t('保存') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped lang="scss">
.cfg-cell {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.c-name {
  font-size: 13px;
  color: var(--ink-900);
}

.c-tags {
  display: flex;
  gap: 4px;
  flex-shrink: 0;
}

.mini-tag {
  padding: 0 5px;
  border-radius: 4px;
  font-size: 10px;
  line-height: 16px;

  &.is-public {
    color: #0f766e;
    background: #e6f6f4;
  }

  &.is-secret {
    color: #b45309;
    background: #fef7e6;
  }

  &.is-builtin {
    color: var(--brand-700);
    background: var(--brand-50);
  }
}

.builtin-alert {
  margin-bottom: 14px;
}

.cfg-key,
.cfg-value {
  font-family: var(--font-mono);
  font-size: 12px;
  color: var(--ink-600);
}

.cfg-value {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 300px;
}

.secret {
  font-size: 12px;
  letter-spacing: 2px;
  color: var(--ink-400);
}

.pager {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 14px 18px;
  border-top: 1px solid var(--line-soft);
}

.total {
  font-size: 12.5px;
  color: var(--ink-500);
}

.form-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 0 16px;
}

.switch-col {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.switch-hint {
  font-size: 11.5px;
  color: var(--ink-400);
}

.mono-input :deep(.el-input__inner) {
  font-family: var(--font-mono);
  font-size: 12.5px;
}

@media (max-width: 720px) {
  .form-grid {
    grid-template-columns: 1fr;
  }
}
</style>
