<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Delete, Refresh, Search } from '@element-plus/icons-vue'
import { logApi } from '@/api/ops'
import type { OperationLogRow } from '@/api/types'
import { fmtShortTime, fmtTime, fromNow } from '@/utils/format'
import { useI18n } from 'vue-i18n'

const { t } = useI18n()

const rows = ref<OperationLogRow[]>([])
const total = ref(0)
const loading = ref(false)
const clearing = ref(false)

const query = reactive({
  page: 1,
  page_size: 20,
  keyword: '',
  module: '',
  method: '',
  status: '' as '' | 'success' | 'fail',
  range: [] as string[],
})

// value 保持后端约定的中文模块名，label 仅用于展示
const MODULES = computed(() => [
  { label: t('用户管理'), value: '用户管理' },
  { label: t('角色管理'), value: '角色管理' },
  { label: t('菜单管理'), value: '菜单管理' },
  { label: t('部门管理'), value: '部门管理' },
  { label: t('字典管理'), value: '字典管理' },
  { label: t('参数配置'), value: '参数配置' },
  { label: t('通知公告'), value: '通知公告' },
  { label: t('定时任务'), value: '定时任务' },
  { label: t('文件管理'), value: '文件管理' },
  { label: t('登录日志'), value: '登录日志' },
  { label: t('操作日志'), value: '操作日志' },
  { label: t('在线用户'), value: '在线用户' },
])

async function load() {
  loading.value = true
  try {
    const res = await logApi.operations({
      page: query.page,
      page_size: query.page_size,
      keyword: query.keyword || undefined,
      module: query.module || undefined,
      status_in: statusCodes(query.status),
      created_at_gte: query.range?.[0] || undefined,
      created_at_lte: query.range?.[1] || undefined,
    })
    rows.value = res.list ?? []
    total.value = res.total ?? 0
  } finally {
    loading.value = false
  }
}

/** 后端按 HTTP 状态码存储，成功/失败各自映射为状态码集合 */
function statusCodes(v: '' | 'success' | 'fail') {
  if (v === 'success') return '200,201,204'
  if (v === 'fail') return '400,401,403,404,409,429,500,501,503'
  return undefined
}

function reload() {
  query.page = 1
  load()
}

function resetQuery() {
  query.keyword = ''
  query.module = ''
  query.method = ''
  query.status = ''
  query.range = []
  reload()
}

async function clearLogs() {
  let days = 30
  try {
    const res = await ElMessageBox.prompt(
      t('将删除该天数之前的操作记录，此操作不可恢复。请输入保留天数：'),
      t('清理操作日志'),
      {
        confirmButtonText: t('确认清理'),
        cancelButtonText: t('取消'),
        inputValue: '90',
        inputPattern: /^\d{1,4}$/,
        inputErrorMessage: t('请输入 1-9999 的整数'),
        type: 'warning',
      },
    )
    days = Number(res.value)
  } catch {
    return
  }
  clearing.value = true
  try {
    const res = await logApi.clearOperations(days)
    ElMessage.success(t('已清理 {count} 条操作日志', { count: res.deleted }))
    reload()
  } finally {
    clearing.value = false
  }
}

/* ---------------------------------------------------------------- 详情 */
const detailVisible = ref(false)
const detail = ref<OperationLogRow | null>(null)
const detailLoading = ref(false)

async function openDetail(row: OperationLogRow) {
  detail.value = row
  detailVisible.value = true
  detailLoading.value = true
  try {
    detail.value = await logApi.operation(row.id)
  } finally {
    detailLoading.value = false
  }
}

/* ------------------------------------------------------------ 链路视图 */
const traceVisible = ref(false)
const traceId = ref('')
const traceRows = ref<OperationLogRow[]>([])
const traceLoading = ref(false)

/**
 * 打开链路视图。
 *
 * 详情里只看得见「这一次操作」，而一次请求常常留下多条审计（例如批量导入
 * 会先校验再写入）。按 traceId 拉全序列，才能看清先后与失败点。
 */
async function openTrace(id?: string) {
  if (!id) return
  traceId.value = id
  traceVisible.value = true
  traceLoading.value = true
  traceRows.value = []
  try {
    const res = await logApi.trace(id)
    traceRows.value = res.list ?? []
  } finally {
    traceLoading.value = false
  }
}

/** 体量可能很大，格式化失败时原样展示 */
function pretty(raw?: string) {
  if (!raw) return ''
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

// 走统一格式化入口：页面自己 new Date 会绕开用户时区偏好，
// 服务器与浏览器时区不同时同一行数据会显示两个时间。
const shortTime = fmtShortTime

function methodTone(m: string) {
  const map: Record<string, string> = { GET: 'is-get', POST: 'is-post', PUT: 'is-put', DELETE: 'is-del', PATCH: 'is-put' }
  return map[m?.toUpperCase()] ?? 'is-get'
}

onMounted(load)
</script>

<template>
  <div class="page">
    <div class="page-head">
      <div>
        <h1 class="page-title">{{ $t('操作日志') }}</h1>
        <p class="page-desc">{{ $t('记录写操作的行为、耗时与请求响应，敏感字段已在落库前脱敏') }}</p>
      </div>
      <div class="page-actions">
        <el-button :icon="Delete" :loading="clearing" @click="clearLogs">{{ $t('清理历史') }}</el-button>
      </div>
    </div>

    <div class="card">
      <div class="toolbar">
        <div class="toolbar-left">
          <el-input
            v-model="query.keyword"
            :placeholder="$t('搜索账号 / 路径 / 动作 / 链路号')"
            :prefix-icon="Search"
            clearable
            style="width: 236px"
            @keyup.enter="reload"
            @clear="reload"
          />
          <el-select v-model="query.module" :placeholder="$t('全部模块')" clearable filterable style="width: 130px" @change="reload">
            <el-option v-for="m in MODULES" :key="m.value" :label="m.label" :value="m.value" />
          </el-select>
          <el-select v-model="query.status" :placeholder="$t('全部结果')" clearable style="width: 118px" @change="reload">
            <el-option :label="$t('成功')" value="success" />
            <el-option :label="$t('失败')" value="fail" />
          </el-select>
          <el-date-picker
            v-model="query.range"
            type="daterange"
            value-format="YYYY-MM-DD"
            :range-separator="$t('至')"
            :start-placeholder="$t('开始日期')"
            :end-placeholder="$t('结束日期')"
            style="width: 240px"
            @change="reload"
          />
          <el-button @click="reload">{{ $t('查询') }}</el-button>
          <el-button text @click="resetQuery">{{ $t('重置') }}</el-button>
        </div>
        <div class="toolbar-right">
          <el-button :icon="Refresh" circle :title="$t('刷新')" @click="load" />
        </div>
      </div>

      <el-table v-loading="loading" :data="rows" row-key="id">
        <el-table-column :label="$t('操作内容')" min-width="185">
          <template #default="{ row }">
            <div class="act-cell">
              <span class="module">{{ row.module || $t('未归类') }}</span>
              <span class="action">{{ row.action || '—' }}</span>
            </div>
            <div class="actor">
              <span :class="row.username ? 'muted' : 'dim'">{{ row.username || '—' }}</span>
              <span class="num dim">{{ row.ip || '' }}</span>
            </div>
          </template>
        </el-table-column>

        <el-table-column :label="$t('请求')" min-width="230">
          <template #default="{ row }">
            <div class="req-line">
              <span class="method" :class="methodTone(row.method)">{{ row.method }}</span>
              <span class="path mono">{{ row.path }}</span>
            </div>
          </template>
        </el-table-column>

        <el-table-column :label="$t('结果')" width="78" align="center">
          <template #default="{ row }">
            <span class="status-dot" :class="row.status < 400 ? 'is-on' : 'is-off'">
              {{ row.status }}
            </span>
          </template>
        </el-table-column>

        <el-table-column :label="$t('耗时')" width="80" align="right">
          <template #default="{ row }">
            <span class="num cost" :class="{ slow: row.costMs > 500 }">{{ row.costMs }} ms</span>
          </template>
        </el-table-column>

        <el-table-column :label="$t('时间')" width="116">
          <template #default="{ row }">
            <div class="cell-time" :title="fmtTime(row.createdAt)">{{ fromNow(row.createdAt) }}</div>
            <div class="cell-sub num">{{ shortTime(row.createdAt) }}</div>
          </template>
        </el-table-column>

        <el-table-column label="" width="70" align="right" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="openDetail(row)">{{ $t('详情') }}</el-button>
          </template>
        </el-table-column>
      </el-table>

      <div class="pager">
        <span class="total">{{ $t('共 {count} 条记录', { count: total }) }}</span>
        <el-pagination
          v-model:current-page="query.page"
          v-model:page-size="query.page_size"
          :total="total"
          :page-sizes="[20, 50, 100]"
          layout="sizes, prev, pager, next, jumper"
          background
          @current-change="load"
          @size-change="reload"
        />
      </div>
    </div>

    <!-- 详情 -->
    <el-drawer v-model="detailVisible" :size="640" append-to-body>
      <template #header>
        <div class="d-head">
          <h3>{{ detail?.action || $t('操作详情') }}</h3>
          <p>
            <span class="method" :class="methodTone(detail?.method ?? '')">{{ detail?.method }}</span>
            <code class="mono">{{ detail?.path }}</code>
          </p>
        </div>
      </template>

      <div v-loading="detailLoading" v-if="detail" class="d-body">
        <dl class="meta-grid">
          <div><dt>{{ $t('操作人') }}</dt><dd>{{ detail.username || '—' }}</dd></div>
          <div><dt>{{ $t('所属模块') }}</dt><dd>{{ detail.module || '—' }}</dd></div>
          <div><dt>{{ $t('来源 IP') }}</dt><dd class="num">{{ detail.ip || '—' }}</dd></div>
          <div><dt>{{ $t('响应状态') }}</dt><dd>{{ detail.status }}</dd></div>
          <div><dt>{{ $t('耗时') }}</dt><dd class="num">{{ detail.costMs }} ms</dd></div>
          <div><dt>{{ $t('发生时间') }}</dt><dd class="num">{{ fmtTime(detail.createdAt) }}</dd></div>
          <div class="span-2">
            <dt>Trace ID</dt>
            <dd class="mono">
              <el-link v-if="detail.traceId" type="primary" @click="openTrace(detail.traceId)">
                {{ detail.traceId }}
              </el-link>
              <span v-else>—</span>
            </dd>
          </div>
        </dl>

        <div v-if="detail.error" class="block">
          <div class="block-head">{{ $t('错误信息') }}</div>
          <pre class="code-block is-error">{{ detail.error }}</pre>
        </div>

        <div class="block">
          <div class="block-head">
            {{ $t('请求参数') }}
            <span class="bh-hint">{{ $t('敏感字段已脱敏，超长内容已截断') }}</span>
          </div>
          <pre class="code-block">{{ pretty(detail.request) || $t('（无请求体）') }}</pre>
        </div>

        <div class="block">
          <div class="block-head">{{ $t('响应内容') }}</div>
          <pre class="code-block">{{ pretty(detail.response) || $t('（无响应体）') }}</pre>
        </div>
      </div>
    </el-drawer>

    <!-- 同一链路的全部操作：详情回答「这一条做了什么」，这里回答「这个请求都做了什么」 -->
    <el-drawer v-model="traceVisible" :size="680" append-to-body>
      <template #header>
        <div class="d-head">
          <h3>{{ $t('同一链路') }}</h3>
          <p><code class="mono">{{ traceId }}</code></p>
        </div>
      </template>

      <div v-loading="traceLoading" class="d-body">
        <el-empty
          v-if="!traceLoading && traceRows.length === 0"
          :description="$t('该链路没有其他审计记录（读请求不记录）')"
        />
        <el-timeline v-else>
          <el-timeline-item
            v-for="row in traceRows"
            :key="row.id"
            :timestamp="fmtTime(row.createdAt)"
            :type="row.status >= 400 ? 'danger' : 'success'"
            placement="top"
          >
            <div class="trace-row">
              <div class="trace-title">
                <span class="method" :class="methodTone(row.method ?? '')">{{ row.method }}</span>
                <code class="mono">{{ row.path }}</code>
              </div>
              <div class="trace-meta">
                <span>{{ row.module }} · {{ row.action }}</span>
                <span class="num">{{ row.status }} · {{ row.costMs }} ms</span>
              </div>
              <el-link v-if="row.id !== detail?.id" type="primary" @click="openDetail(row)">
                {{ $t('查看详情') }}
              </el-link>
            </div>
          </el-timeline-item>
        </el-timeline>
      </div>
    </el-drawer>
  </div>
</template>

<style scoped lang="scss">
.act-cell {
  display: flex;
  flex-direction: column;
  gap: 1px;
}

.module {
  font-size: 13px;
  color: var(--ink-900);
}

.action {
  font-size: 11.5px;
  color: var(--ink-500);
}

.actor {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 3px;
  font-size: 11px;

  .num {
    color: var(--ink-300);
  }
}

.req-line {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}

.method {
  flex-shrink: 0;
  padding: 0 5px;
  border-radius: 4px;
  font-family: var(--font-mono);
  font-size: 10.5px;
  font-weight: 600;
  line-height: 17px;

  &.is-get {
    color: #0f766e;
    background: #e6f6f4;
  }

  &.is-post {
    color: var(--brand-700);
    background: var(--brand-50);
  }

  &.is-put {
    color: #b45309;
    background: #fef7e6;
  }

  &.is-del {
    color: var(--danger-deep);
    background: var(--danger-bg);
  }
}

.path {
  font-size: 11.5px;
  color: var(--ink-600);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sub {
  font-size: 11px;
  color: var(--ink-400);
}

.cost {
  font-size: 12.5px;
  color: var(--ink-700);

  &.slow {
    color: #b45309;
    font-weight: 600;
  }
}

.cell-time {
  font-size: 12.5px;
  color: var(--ink-700);
}

.cell-sub {
  font-size: 11px;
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

/* ------------------------------------------------------------ 详情抽屉 */
.d-head {
  h3 {
    font-size: 15px;
    font-weight: 600;
    color: var(--ink-900);
  }

  p {
    display: flex;
    align-items: center;
    gap: 7px;
    margin-top: 5px;
    font-size: 11.5px;
    color: var(--ink-500);
  }
}

.d-body {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.meta-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 1px;
  margin: 0;
  background: var(--line-soft);
  border: 1px solid var(--line-soft);
  border-radius: var(--r-md);
  overflow: hidden;

  > div {
    padding: 9px 12px;
    background: var(--bg-card);
  }

  .span-2 {
    grid-column: span 2;
  }

  dt {
    font-size: 11px;
    color: var(--ink-400);
    margin-bottom: 2px;
  }

  dd {
    margin: 0;
    font-size: 12.5px;
    color: var(--ink-800);
    word-break: break-all;
  }
}

.block-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 6px;
  font-size: 12px;
  font-weight: 500;
  color: var(--ink-700);
}

.bh-hint {
  font-size: 11px;
  font-weight: 400;
  color: var(--ink-400);
}

.code-block {
  margin: 0;
  padding: 12px;
  max-height: 320px;
  overflow: auto;
  border: 1px solid var(--line);
  border-radius: var(--r-md);
  background: var(--ink-50);
  font-family: var(--font-mono);
  font-size: 11.5px;
  line-height: 1.7;
  color: var(--ink-700);
  white-space: pre-wrap;
  word-break: break-all;

  &.is-error {
    color: var(--danger-deep);
    background: var(--danger-bg);
    border-color: var(--danger-border);
  }
}

.trace-row {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.trace-title {
  display: flex;
  align-items: center;
  gap: 8px;

  code {
    font-size: 12px;
    color: var(--ink-700);
  }
}

.trace-meta {
  display: flex;
  gap: 12px;
  font-size: 12px;
  color: var(--ink-500);
}
</style>
