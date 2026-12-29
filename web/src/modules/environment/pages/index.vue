<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox, type FormInstance, type FormRules } from 'element-plus'
import { Link, Plus, Refresh, Search } from '@element-plus/icons-vue'
import { environmentApi, type EnvPayload } from '@/api/environment'
import { useEnvironmentStore } from '@/stores/environment'
import type { EnvRow } from '@/api/types'
import { usePagedList } from '@/composables/usePagedList'

const { t } = useI18n()
const env = useEnvironmentStore()

// 分页、竞态与越界回退由 usePagedList 统一处理；本环境那条记录由 self 算出。
const { rows, total, loading, pager, filters, load, reload, changePage, changePageSize } =
  usePagedList<EnvRow, { keyword: string }>({
    fetcher: (p) =>
      environmentApi.list({
        page: p.page,
        page_size: p.page_size,
        keyword: p.keyword || undefined,
      }),
    filters: { keyword: '' },
    pageSize: 20,
  })

/** 本环境那条记录：用来在顶部提示里展示，避免用户在一堆行里找自己 */
const self = computed(() => rows.value.find((r) => r.current) ?? null)

/* ---------------------------------------------------------------- 表单 */
const formVisible = ref(false)
const editingId = ref('')
const isEdit = computed(() => Boolean(editingId.value))
/** 正在编辑的是本环境：标识由 app.env 决定，不可改 */
const editingCurrent = computed(
  () => isEdit.value && Boolean(rows.value.find((r) => r.id === editingId.value)?.current),
)
/** 协议与端口由部署决定（本环境且没有前置网关），页面不可改；有网关时可覆盖 */
const addressLocked = computed(
  () => isEdit.value && Boolean(rows.value.find((r) => r.id === editingId.value)?.addressLocked),
)

/** 本机候选 IP：编辑本环境时给下拉用，省得运维去命令行查 ifconfig */
const localIPs = ref<string[]>([])
async function loadLocalIPs() {
  if (localIPs.value.length) return
  try {
    localIPs.value = (await environmentApi.localIPs()) ?? []
  } catch {
    localIPs.value = []
  }
}

function suggestHosts(query: string, cb: (items: { value: string }[]) => void) {
  const q = query.trim()
  cb(localIPs.value.filter((ip) => !q || ip.includes(q)).map((ip) => ({ value: ip })))
}
const formRef = ref<FormInstance>()
const submitting = ref(false)

const form = reactive<EnvPayload>({
  name: '',
  env: '',
  scheme: 'http',
  host: '',
  port: 9000,
  color: '',
  sort: 0,
  status: 1,
  remark: '',
})

/** 常用环境色：生产红、预发橙、测试黄、开发靛、本地绿 */
const PRESET_COLORS = ['#f04438', '#f79009', '#eaaa08', '#6366f1', '#12b76a', '#0ba5ec']

const rules = computed<FormRules>(() => ({
  name: [{ required: true, message: t('请输入环境名称'), trigger: 'blur' }],
  env: [
    { required: true, message: t('请输入环境标识'), trigger: 'blur' },
    {
      pattern: /^[a-z][a-z0-9_-]{0,31}$/,
      message: t('标识只能用小写字母开头，可含小写字母、数字、下划线、短横线'),
      trigger: 'blur',
    },
  ],
  color: [
    { pattern: /^$|^#[0-9a-fA-F]{6}$/, message: t('颜色需为 #RRGGBB'), trigger: 'blur' },
  ],
}))

function resetForm() {
  Object.assign(form, {
    name: '', env: '', scheme: 'http', host: '', port: 9000,
    color: '', sort: 0, status: 1, remark: '',
  })
  formRef.value?.clearValidate()
}

function openCreate() {
  editingId.value = ''
  resetForm()
  formVisible.value = true
}

function openEdit(row: EnvRow) {
  editingId.value = row.id
  if (row.current) loadLocalIPs()
  Object.assign(form, {
    name: row.name,
    env: row.env,
    scheme: row.scheme === 'https' ? 'https' : 'http',
    host: row.host,
    port: row.port,
    color: row.color ?? '',
    sort: row.sort,
    status: row.status,
    remark: row.remark ?? '',
  })
  formRef.value?.clearValidate()
  formVisible.value = true
}

async function submitForm() {
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) return

  submitting.value = true
  try {
    const payload: EnvPayload = { ...form }
    if (isEdit.value) {
      await environmentApi.update(editingId.value, payload)
      ElMessage.success(t('已保存'))
    } else {
      await environmentApi.create(payload)
      ElMessage.success(t('环境已创建'))
    }
    formVisible.value = false
    await afterMutate()
  } finally {
    submitting.value = false
  }
}

async function removeEnv(row: EnvRow) {
  try {
    await ElMessageBox.confirm(
      t('删除后页头的切换列表里不再出现它，不影响已经打开的其他环境页面。'),
      t('确定删除环境「{name}」？', { name: row.name }),
      { confirmButtonText: t('删除'), cancelButtonText: t('取消'), type: 'error' },
    )
  } catch {
    return
  }
  await environmentApi.remove(row.id)
  ElMessage.success(t('已删除'))
  await afterMutate()
}

/** 改动后页头下拉与徽标要立刻跟上，否则用户改完名字切回页面还是旧的 */
async function afterMutate() {
  env.invalidate()
  await Promise.all([load(), env.loadCurrent(), env.loadList()])
}

function openEnv(row: EnvRow) {
  if (row.url) window.open(row.url, '_blank', 'noopener')
}

onMounted(load)
</script>

<template>
  <div class="page">
    <div class="page-head">
      <div>
        <h1 class="page-title">{{ $t('环境设置') }}</h1>
        <p class="page-desc">{{ $t('配置本环境名称与主题色，并维护可一键跳转的其他环境') }}</p>
      </div>
      <div class="page-actions">
        <el-button v-perm="'system:env:create'" type="primary" :icon="Plus" @click="openCreate">
          {{ $t('新增环境') }}
        </el-button>
      </div>
    </div>

    <!-- 本环境摘要：环境名/配色是"我是谁"，与下面那张"还有谁"的表分开说 -->
    <div v-if="self" class="self-card">
      <span class="self-bar" :style="{ background: self.color || 'var(--brand-500)' }" />
      <div class="self-main">
        <div class="self-title">
          {{ self.name }}
          <el-tag size="small" effect="plain">{{ $t('本环境') }}</el-tag>
          <code class="self-env">{{ self.env }}</code>
        </div>
        <p class="self-desc">{{ $t('本环境由 app.env 决定，端口与协议来自 server 配置，名称、主机名与主题色可改') }}</p>
      </div>
      <el-button v-if="self.url" :icon="Link" text type="primary" @click="openEnv(self)">
        {{ $t('打开该环境') }}
      </el-button>
    </div>

    <div class="card">
      <div class="toolbar">
        <div class="toolbar-left">
          <el-input
            v-model="filters.keyword"
            :placeholder="$t('搜索环境名称 / 标识 / 地址')"
            :prefix-icon="Search"
            clearable
            style="width: 256px"
            @keyup.enter="reload"
            @clear="reload"
          />
          <el-button @click="reload">{{ $t('查询') }}</el-button>
        </div>
        <div class="toolbar-right">
          <el-button :icon="Refresh" circle :title="$t('刷新')" @click="load" />
        </div>
      </div>

      <el-table v-loading="loading" :data="rows" row-key="id" stripe>
        <el-table-column :label="$t('环境名称')" min-width="180">
          <template #default="{ row }">
            <span class="name-cell">
              <span class="swatch" :style="{ background: row.color || 'var(--ink-300)' }" />
              {{ row.name }}
              <el-tag v-if="row.current" size="small" type="primary" effect="plain">
                {{ $t('本环境') }}
              </el-tag>
              <el-tooltip
                v-if="row.source === 'auto'"
                :content="$t('地址是启动时探测本机 IP 填入的，换网段会自动跟进；手填后不再覆盖')"
                placement="top"
              >
                <el-tag size="small" type="info" effect="plain">{{ $t('自动地址') }}</el-tag>
              </el-tooltip>
            </span>
          </template>
        </el-table-column>
        <el-table-column prop="env" :label="$t('环境标识')" width="120">
          <template #default="{ row }"><code>{{ row.env }}</code></template>
        </el-table-column>
        <el-table-column :label="$t('访问地址')" min-width="220">
          <template #default="{ row }">
            <span v-if="row.url" class="mono">{{ row.url }}</span>
            <span v-else class="muted">{{ $t('未配置地址') }}</span>
          </template>
        </el-table-column>
        <el-table-column :label="$t('主题色')" width="120">
          <template #default="{ row }">
            <span v-if="row.color" class="mono">{{ row.color }}</span>
            <span v-else class="muted">—</span>
          </template>
        </el-table-column>
        <el-table-column :label="$t('状态')" width="90">
          <template #default="{ row }">
            <el-tag :type="row.status === 1 ? 'success' : 'info'" size="small">
              {{ row.status === 1 ? $t('启用') : $t('停用') }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="sort" :label="$t('排序')" width="80" />
        <el-table-column :label="$t('操作')" width="150" fixed="right" align="left">
          <template #default="{ row }">
            <div class="row-actions">
              <el-button
                v-perm="'system:env:update'"
                link
                type="primary"
                size="small"
                @click="openEdit(row)"
              >{{ $t('编辑') }}</el-button>
              <el-button
                :icon="Link"
                link
                size="small"
                :disabled="!row.url"
                @click="openEnv(row)"
              >{{ $t('打开') }}</el-button>
              <el-tooltip
                v-if="row.current"
                :content="$t('本环境不可删除：它由 app.env 决定，换标识请改配置')"
                placement="top"
              >
                <span class="row-actions__lock">
                  <el-button link size="small" disabled>{{ $t('删除') }}</el-button>
                </span>
              </el-tooltip>
              <el-button
                v-else
                v-perm="'system:env:delete'"
                link
                type="danger"
                size="small"
                @click="removeEnv(row)"
              >{{ $t('删除') }}</el-button>
            </div>
          </template>
        </el-table-column>
      </el-table>

      <div class="pager">
        <el-pagination
          v-model:current-page="pager.page"
          v-model:page-size="pager.pageSize"
          :total="total"
          :page-sizes="[20, 50, 100]"
          layout="total, sizes, prev, pager, next"
          background
          @current-change="changePage"
          @size-change="changePageSize"
        />
      </div>
    </div>

    <el-dialog
      v-model="formVisible"
      :title="isEdit ? $t('编辑环境') : $t('新增环境')"
      width="560px"
      destroy-on-close
    >
      <el-form ref="formRef" :model="form" :rules="rules" label-width="96px">
        <el-form-item :label="$t('环境名称')" prop="name">
          <el-input v-model="form.name" :placeholder="$t('例如：生产环境')" maxlength="64" />
        </el-form-item>
        <el-form-item :label="$t('环境标识')" prop="env">
          <el-input
            v-model="form.env"
            :placeholder="$t('例如：prod')"
            :disabled="editingCurrent"
            maxlength="32"
          />
          <p class="hint">{{ $t('与 app.env 一致才能被认作本环境；同一标识只能有一条') }}</p>
        </el-form-item>
        <el-form-item :label="$t('访问地址')">
          <div class="addr">
            <el-select v-model="form.scheme" style="width: 100px" :disabled="addressLocked">
              <el-option label="http" value="http" />
              <el-option label="https" value="https" />
            </el-select>
            <el-autocomplete
              v-if="editingCurrent"
              v-model="form.host"
              :fetch-suggestions="suggestHosts"
              :placeholder="$t('本机地址，可改成域名或另一块网卡')"
              style="flex: 1"
            />
            <el-input
              v-else
              v-model="form.host"
              :placeholder="$t('只填 IP 或域名，不要带协议与路径')"
            />
            <el-input-number
              v-model="form.port"
              :min="0"
              :max="65535"
              :controls="false"
              style="width: 96px"
              :disabled="addressLocked"
            />
          </div>
          <p v-if="addressLocked" class="hint">
            {{ $t('协议与端口由 server 的 tls 与 port 决定，改配置文件才生效；这里只调整主机名') }}
          </p>
          <p v-else-if="editingCurrent" class="hint">
            {{ $t('已开启前置网关（server.trust_proxy），这里填对外入口，可能与进程监听端口不同') }}
          </p>
        </el-form-item>
        <el-form-item :label="$t('主题色')" prop="color">
          <div class="color-row">
            <el-color-picker v-model="form.color" :predefine="PRESET_COLORS" />
            <el-input v-model="form.color" :placeholder="$t('留空表示不覆盖默认品牌色')" style="width: 200px" />
          </div>
        </el-form-item>
        <el-form-item :label="$t('排序')">
          <el-input-number v-model="form.sort" :min="0" :max="999" :controls="false" style="width: 110px" />
          <span class="hint inline">{{ $t('数值小的靠前，本环境始终排第一') }}</span>
        </el-form-item>
        <el-form-item :label="$t('状态')">
          <el-switch v-model="form.status" :active-value="1" :inactive-value="0" />
          <span class="hint inline">{{ $t('停用后不出现在页头切换列表里') }}</span>
        </el-form-item>
        <el-form-item :label="$t('备注')">
          <el-input v-model="form.remark" type="textarea" :rows="2" maxlength="255" show-word-limit />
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
.self-card {
  position: relative;
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 16px 18px 16px 22px;
  margin-bottom: 16px;
  border: 1px solid var(--line);
  border-radius: var(--r-lg);
  background: var(--bg-card);
  overflow: hidden;
}

.self-bar {
  position: absolute;
  left: 0;
  top: 0;
  bottom: 0;
  width: 4px;
}

.self-main {
  flex: 1;
  min-width: 0;
}

.self-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 15px;
  font-weight: 600;
  color: var(--ink-900);
}

.self-env {
  padding: 1px 6px;
  border-radius: var(--r-xs);
  background: var(--ink-100);
  font-family: var(--font-mono);
  font-size: 11.5px;
  font-weight: 500;
  color: var(--ink-500);
}

.self-desc {
  margin-top: 4px;
  font-size: 12.5px;
  color: var(--ink-500);
}

.name-cell {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

/* 操作列间距走全局的 .row-actions（styles/element.scss），页面里不再重复定义。 */
.row-actions__lock {
  display: inline-flex;
}

.swatch {
  width: 10px;
  height: 10px;
  border-radius: 3px;
  flex-shrink: 0;
}

.mono {
  font-family: var(--font-mono);
  font-size: 12.5px;
}

.muted {
  color: var(--ink-400);
}

.addr {
  display: flex;
  gap: 8px;
  width: 100%;
}

.color-row {
  display: flex;
  align-items: center;
  gap: 10px;
}

.hint {
  margin-top: 4px;
  font-size: 12px;
  line-height: 1.5;
  color: var(--ink-400);

  &.inline {
    margin: 0 0 0 10px;
  }
}

.pager {
  display: flex;
  justify-content: flex-end;
  padding: 14px 0 2px;
}

@media (max-width: 767px) {
  /* 访问地址：协议 + 端口一行，主机输入独占下一行 */
  .addr {
    flex-wrap: wrap;
  }

  .addr > .el-select {
    order: 1;
    flex: 0 0 88px;
    width: 88px !important;
  }

  .addr > .el-input-number {
    order: 2;
    flex: 1 1 0;
    width: auto !important;
    min-width: 0;
  }

  .addr > .el-autocomplete,
  .addr > .el-input {
    order: 3;
    flex: 1 1 100%;
    width: 100% !important;
    min-width: 0;
  }

  .color-row {
    flex-wrap: wrap;
  }

  .color-row .el-input {
    flex: 1 1 140px;
    width: auto !important;
    min-width: 0;
  }

  .hint.inline {
    margin: 4px 0 0;
  }
}
</style>
