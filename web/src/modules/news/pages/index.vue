<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Delete, Link, Refresh, Search } from '@element-plus/icons-vue'
import { newsApi, newsCategoryApi, newsSourceApi } from '@/api/news'
import type { NewsArticle, NewsCategory, NewsSource, NewsStats } from '@/api/types'
import ContentEditor from '@/components/ContentEditor.vue'
import { formatLabel, renderContent, type ContentFormat } from '@/utils/content'
import { fmtNumber, fmtTime } from '@/utils/format'
import { usePagedList } from '@/composables/usePagedList'

const { t } = useI18n()

/** 列表里用紧凑时间，完整时间放在 tooltip 中 */
function fmtShort(v?: string) {
  if (!v) return '—'
  // 走 fmtTime 而不是切字符串：后端存 UTC，直接切会把时区丢掉
  const s = fmtTime(v, false)
  return s.length >= 16 ? s.slice(5) : s
}

const stats = ref<NewsStats | null>(null)
const categories = ref<NewsCategory[]>([])
const sources = ref<NewsSource[]>([])

const { rows, total, loading, pager, filters, load, reload, changePage, changePageSize, resetFilters } =
  usePagedList<NewsArticle, { keyword: string; category?: string; sourceId?: string; range: string[] }>({
    fetcher: (p) =>
      newsApi.list({
        page: p.page,
        page_size: p.page_size,
        keyword: p.keyword || undefined,
        category: p.category || undefined,
        sourceId: p.sourceId || undefined,
        from: p.range?.[0] || undefined,
        to: p.range?.[1] || undefined,
      }),
    filters: { keyword: '', category: '', sourceId: '', range: [] },
    pageSize: 20,
  })

async function loadStats() {
  stats.value = await newsApi.stats()
}

/** 来源与分类是配置项，筛选下拉与列表标识都取自同一份元数据。 */
async function loadOptions() {
  const [cats, srcs] = await Promise.all([
    newsCategoryApi.list(),
    newsSourceApi.list({ page: 1, page_size: 100 }),
  ])
  categories.value = cats ?? []
  sources.value = srcs.list ?? []
}

function refreshAll() {
  load()
  loadStats()
  loadOptions()
}

onMounted(() => {
  load()
  loadStats()
  loadOptions()
})

/* ------------------------------------------------------------ 详情 */
const drawer = ref(false)
const detail = ref<NewsArticle | null>(null)
const detailLoading = ref(false)

/**
 * 详情按格式渲染：markdown 交给 markdown-it，html 过 DOMPurify 再 v-html。
 * 纯文本不进 html 分支——原文里的 <b> 就是四个字符，不该被解释成标签。
 */
const detailRendered = computed(() =>
  renderContent(detail.value?.content ?? '', detail.value?.contentFormat),
)

async function openDetail(row: NewsArticle) {
  drawer.value = true
  detailLoading.value = true
  detail.value = null
  try {
    detail.value = await newsApi.detail(row.id)
  } finally {
    detailLoading.value = false
  }
}

/* ------------------------------------------------------------ 编辑 */
const editDrawer = ref(false)
const editId = ref('')
const saving = ref(false)
const editForm = reactive({
  title: '',
  summary: '',
  content: '',
  contentFormat: 'plain' as ContentFormat,
  category: '',
  premium: false,
  tags: '',
  coverUrl: '',
  url: '',
  author: '',
})

/**
 * 列表接口不返回正文，编辑前必须再取一次详情。
 * 直接拿列表行填表会把正文写成空串，保存一次就毁掉一条内容。
 */
async function openEdit(row: NewsArticle) {
  const full = await newsApi.detail(row.id)
  editId.value = full.id
  Object.assign(editForm, {
    title: full.title,
    summary: full.summary ?? '',
    content: full.content ?? '',
    contentFormat: full.contentFormat ?? 'plain',
    category: full.category,
    premium: full.premium ?? false,
    tags: (full.tags ?? []).join(', '),
    coverUrl: full.coverUrl ?? '',
    url: full.url ?? '',
    author: full.author ?? '',
  })
  editDrawer.value = true
}

async function saveEdit() {
  if (!editForm.title.trim()) {
    ElMessage.warning(t('标题不能为空'))
    return
  }
  saving.value = true
  try {
    await newsApi.update(editId.value, {
      title: editForm.title.trim(),
      summary: editForm.summary,
      content: editForm.content,
      contentFormat: editForm.contentFormat,
      category: editForm.category,
      premium: editForm.premium,
      tags: editForm.tags
        .split(/[,，\s]+/)
        .map((s) => s.trim())
        .filter(Boolean),
      coverUrl: editForm.coverUrl,
      url: editForm.url,
      author: editForm.author,
    })
    ElMessage.success(t('已保存'))
    editDrawer.value = false
    await Promise.all([load(), loadStats()])
  } finally {
    saving.value = false
  }
}

/** 下架影响线上展示，需要确认；上架无副作用，直接生效。 */
async function toggleStatus(row: NewsArticle) {
  const next = row.status === 1 ? 0 : 1
  if (next === 0) {
    try {
      await ElMessageBox.confirm(
        t('下架后客户端立刻查不到「{title}」，重新上架不受影响。', { title: row.title }),
        t('下架资讯'),
        { type: 'warning', confirmButtonText: t('下架'), cancelButtonText: t('取消') },
      )
    } catch {
      return
    }
  }
  await newsApi.setStatus(row.id, next)
  ElMessage.success(next === 1 ? t('已上架') : t('已下架'))
  await Promise.all([load(), loadStats()])
}

/* ------------------------------------------------------------ 操作 */
async function remove(row: NewsArticle) {
  try {
    await ElMessageBox.confirm(
      t('删除后不可恢复。确认删除「{title}」？', { title: row.title }),
      t('删除资讯'),
      {
        type: 'warning',
        confirmButtonText: t('删除'),
        cancelButtonText: t('取消'),
      },
    )
  } catch {
    return
  }
  await newsApi.remove(row.id)
  ElMessage.success(t('已删除'))
  await Promise.all([load(), loadStats()])
}

async function cleanup() {
  try {
    await ElMessageBox.confirm(
      t('将立即删除超过 {days} 天保留期的资讯，该操作不可恢复。', { days: stats.value?.retentionDays ?? 7 }),
      t('清理过期资讯'),
      { type: 'warning', confirmButtonText: t('开始清理'), cancelButtonText: t('取消') },
    )
  } catch {
    return
  }
  const res = await newsApi.cleanup()
  ElMessage.success(
    res.deleted > 0 ? t('已清理 {count} 条', { count: res.deleted }) : t('没有需要清理的数据'),
  )
  await Promise.all([load(), loadStats()])
}

const retentionTip = computed(() =>
  t('保留 {days} 天，过期自动清理', { days: stats.value?.retentionDays ?? 7 }),
)

const categoryMap = computed(() => new Map(categories.value.map((c) => [c.code, c])))
const sourceMap = computed(() => new Map(sources.value.map((s) => [s.code, s])))

function categoryOf(code: string) {
  return categoryMap.value.get(code)
}

function categoryName(code: string) {
  return categoryOf(code)?.name ?? code
}

function sourceOf(code: string) {
  return sourceMap.value.get(code)
}
</script>

<template>
  <div class="page">
    <div class="page-head">
      <div>
        <h1 class="page-title">{{ $t('资讯列表') }}</h1>
        <p class="page-desc">
          {{ $t('第三方爬虫通过开放接口批量写入，这里负责检索、审阅与清理。来源与分类为白名单配置，{tip}。', { tip: retentionTip }) }}
        </p>
      </div>
      <div class="page-actions">
        <el-button v-perm="'content:news:cleanup'" :icon="Delete" @click="cleanup">
          {{ $t('清理过期') }}
        </el-button>
        <el-button :icon="Refresh" @click="refreshAll">{{ $t('刷新') }}</el-button>
      </div>
    </div>

    <div class="stat-row">
      <div class="stat-item">
        <span>{{ $t('窗口内总量') }}</span>
        <strong>{{ fmtNumber(stats?.total ?? 0) }}</strong>
      </div>
      <div class="stat-item">
        <span>{{ $t('今日入库') }}</span>
        <strong>{{ fmtNumber(stats?.today ?? 0) }}</strong>
      </div>
      <div class="stat-item">
        <span>{{ $t('近 24 小时') }}</span>
        <strong>{{ fmtNumber(stats?.last24h ?? 0) }}</strong>
      </div>
      <div class="stat-item">
        <span>{{ $t('分类数') }}</span>
        <strong>{{ categories.length }}</strong>
      </div>
      <div class="stat-hint">
        <el-icon><Link /></el-icon>
        {{ $t('数据由爬虫经') }} <code>/api/open/v1/news/batch</code>{{ $t('推送') }}
      </div>
    </div>

    <section class="card">
      <div class="toolbar">
        <el-input
          v-model="filters.keyword"
          :placeholder="$t('搜索标题、摘要或作者')"
          clearable
          style="width: 260px"
          :prefix-icon="Search"
          @keyup.enter="reload"
          @clear="reload"
        />
        <el-select v-model="filters.sourceId" :placeholder="$t('全部来源')" clearable style="width: 160px" @change="reload">
          <el-option v-for="s in sources" :key="s.id" :label="s.name" :value="s.id">
            <span class="opt">
              <span class="opt-icon" :style="{ background: s.color || 'var(--bg-subtle)' }">
                <img v-if="s.icon" :src="s.icon" alt="" />
                <span v-else>{{ s.name.slice(0, 1) }}</span>
              </span>
              {{ s.name }}
            </span>
          </el-option>
        </el-select>
        <el-select v-model="filters.category" :placeholder="$t('全部分类')" clearable style="width: 150px" @change="reload">
          <el-option v-for="c in categories" :key="c.code" :label="c.name" :value="c.code">
            <span class="opt">
              <span class="opt-icon" :style="{ background: c.color || 'var(--bg-subtle)' }">
                <img v-if="c.icon" :src="c.icon" alt="" />
                <span v-else>{{ c.name.slice(0, 1) }}</span>
              </span>
              {{ c.name }}
            </span>
          </el-option>
        </el-select>
        <el-date-picker
          v-model="filters.range"
          type="daterange"
          value-format="YYYY-MM-DD"
          :start-placeholder="$t('开始日期')"
          :end-placeholder="$t('结束日期')"
          style="width: 240px"
          @change="reload"
        />
        <el-button type="primary" @click="reload">{{ $t('查询') }}</el-button>
        <el-button text @click="resetFilters">{{ $t('重置') }}</el-button>
      </div>

      <el-table :data="rows" v-loading="loading" row-key="id" class="news-table">
        <el-table-column :label="$t('标题')" min-width="380">
          <template #default="{ row }">
            <div class="title-cell" @click="openDetail(row)">
              <div class="news-title">{{ row.title }}</div>
              <div v-if="row.summary" class="news-summary">{{ row.summary }}</div>
              <div class="tag-line">
                <span class="cat-chip">
                  <i
                    v-if="categoryOf(row.category)?.color"
                    class="cat-dot"
                    :style="{ background: categoryOf(row.category)?.color }"
                  />
                  {{ categoryName(row.category) }}
                </span>
                <span v-for="t in (row.tags ?? []).slice(0, 3)" :key="t" class="tag-chip">#{{ t }}</span>
                <span v-if="row.contentFormat && row.contentFormat !== 'plain'" class="fmt-chip">
                  {{ formatLabel(row.contentFormat) }}
                </span>
                <span v-if="row.premium" class="fmt-chip premium-chip">{{ $t('高级内容') }}</span>
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column :label="$t('来源')" width="150">
          <template #default="{ row }">
            <div class="source-line">
              <span
                class="opt-icon sm"
                :style="{ background: sourceOf(row.sourceCode)?.color || 'var(--bg-subtle)' }"
              >
                <img v-if="sourceOf(row.sourceCode)?.icon" :src="sourceOf(row.sourceCode)?.icon" alt="" />
                <span v-else>{{ (row.sourceName || row.sourceCode).slice(0, 1) }}</span>
              </span>
              <span class="source-name">{{ row.sourceName || row.sourceCode }}</span>
            </div>
            <div v-if="row.author" class="dim author">{{ row.author }}</div>
          </template>
        </el-table-column>

        <el-table-column :label="$t('发布时间')" width="118">
          <template #default="{ row }">
            <el-tooltip :content="fmtTime(row.publishedAt)" placement="top">
              <span class="mono dim nowrap">{{ fmtShort(row.publishedAt) }}</span>
            </el-tooltip>
          </template>
        </el-table-column>

        <el-table-column :label="$t('字数')" width="86" align="right">
          <template #default="{ row }">
            <span class="mono dim">{{ row.wordCount }}</span>
          </template>
        </el-table-column>

        <el-table-column :label="$t('状态')" width="92">
          <template #default="{ row }">
            <el-tag v-if="row.status === 1" type="success" size="small" effect="plain">{{ $t('已上架') }}</el-tag>
            <el-tag v-else type="info" size="small" effect="plain">{{ $t('已下架') }}</el-tag>
          </template>
        </el-table-column>

        <el-table-column :label="$t('操作')" width="220" fixed="right" align="left">
          <template #default="{ row }">
            <el-button link type="primary" @click="openDetail(row)">{{ $t('查看') }}</el-button>
            <el-button v-perm="'content:news:edit'" link type="primary" @click="openEdit(row)">
              {{ $t('编辑') }}
            </el-button>
            <el-button
              v-perm="'content:news:edit'"
              link
              :type="row.status === 1 ? 'warning' : 'success'"
              @click="toggleStatus(row)"
            >
              {{ row.status === 1 ? $t('下架') : $t('上架') }}
            </el-button>
            <el-button v-perm="'content:news:delete'" link type="danger" @click="remove(row)">
              {{ $t('删除') }}
            </el-button>
          </template>
        </el-table-column>

        <template #empty>
          <div class="empty">
            <p>{{ $t('窗口内还没有资讯') }}</p>
            <p class="dim">{{ $t('爬虫推送后会自动出现在这里，超过保留期会被自动清理') }}</p>
          </div>
        </template>
      </el-table>

      <div class="pager">
        <el-pagination
          v-model:current-page="pager.page"
          v-model:page-size="pager.pageSize"
          :total="total"
          :page-sizes="[20, 50, 100]"
          layout="total, sizes, prev, pager, next"
          @current-change="changePage"
          @size-change="changePageSize"
        />
      </div>
    </section>

    <el-drawer v-model="drawer" size="720px" :title="detail?.title || $t('资讯详情')" destroy-on-close>
      <div v-loading="detailLoading" class="detail">
        <template v-if="detail">
          <div class="detail-meta">
            <span class="meta-item">{{ detail.sourceName || detail.sourceCode }}</span>
            <span v-if="detail.author" class="meta-item">{{ detail.author }}</span>
            <span class="meta-item mono">{{ fmtTime(detail.publishedAt) }}</span>
            <span class="cat-chip">
              <i
                v-if="categoryOf(detail.category)?.color"
                class="cat-dot"
                :style="{ background: categoryOf(detail.category)?.color }"
              />
              {{ categoryName(detail.category) }}
            </span>
            <span v-for="t in detail.tags ?? []" :key="t" class="tag-chip">#{{ t }}</span>
            <span class="fmt-chip">{{ formatLabel(detail.contentFormat) }}</span>
            <span v-if="detail.premium" class="fmt-chip premium-chip">{{ $t('高级内容') }}</span>
          </div>

          <blockquote v-if="detail.summary" class="detail-summary">{{ detail.summary }}</blockquote>

          <article
            v-if="detailRendered.html"
            class="detail-content is-html"
            v-html="detailRendered.html"
          />
          <article v-else class="detail-content">
            {{ detailRendered.text || $t('（该条资讯没有正文，仅有标题与摘要）') }}
          </article>

          <div class="detail-foot">
            <span class="dim mono">{{ $t('{words} 字 · {views} 次阅读', { words: detail.wordCount, views: detail.viewCount }) }}</span>
            <el-link
              v-if="detail.url"
              type="primary"
              :href="detail.url"
              target="_blank"
              rel="noopener noreferrer"
            >
              {{ $t('查看原文') }}
            </el-link>
          </div>
        </template>
      </div>
    </el-drawer>

    <el-drawer v-model="editDrawer" size="760px" :title="$t('编辑资讯')" destroy-on-close>
      <el-form label-position="top" class="edit-form">
        <el-form-item :label="$t('标题')">
          <el-input v-model="editForm.title" maxlength="300" show-word-limit />
        </el-form-item>
        <el-form-item :label="$t('摘要')">
          <el-input
            v-model="editForm.summary"
            type="textarea"
            :rows="2"
            maxlength="600"
            show-word-limit
            :placeholder="$t('留空则自动截取正文前 120 字')"
          />
        </el-form-item>
        <el-form-item :label="$t('正文')">
          <ContentEditor v-model="editForm.content" v-model:format="editForm.contentFormat" />
        </el-form-item>

        <div class="form-grid">
          <el-form-item :label="$t('分类')">
            <el-select v-model="editForm.category" style="width: 100%">
              <el-option
                v-for="c in categories.filter((x) => x.status === 1)"
                :key="c.code"
                :label="c.name"
                :value="c.code"
              />
            </el-select>
          </el-form-item>
          <el-form-item :label="$t('作者')">
            <el-input v-model="editForm.author" maxlength="64" />
          </el-form-item>
        </div>

        <el-form-item :label="$t('高级内容')">
          <el-switch v-model="editForm.premium" />
          <span class="dim premium-tip">{{ $t('开启后详情仅对拥有会员权益 news.premium 的用户开放（需在运行参数开启高级内容会员控制）') }}</span>
        </el-form-item>
        <el-form-item :label="$t('标签')">
          <el-input v-model="editForm.tags" :placeholder="$t('逗号或空格分隔，最多 12 个')" />
        </el-form-item>
        <div class="form-grid">
          <el-form-item :label="$t('封面地址')">
            <el-input v-model="editForm.coverUrl" maxlength="512" />
          </el-form-item>
          <el-form-item :label="$t('原文链接')">
            <el-input v-model="editForm.url" maxlength="512" />
          </el-form-item>
        </div>
      </el-form>
      <template #footer>
        <el-button @click="editDrawer = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="saving" @click="saveEdit">{{ $t('保存') }}</el-button>
      </template>
    </el-drawer>
  </div>
</template>

<style scoped lang="scss">
.stat-row {
  display: flex;
  align-items: center;
  gap: 32px;
  flex-wrap: wrap;
  padding: 16px 20px;
  margin-bottom: 16px;
  background: var(--bg-card);
  border: 1px solid var(--line);
  border-radius: var(--r-lg);
  box-shadow: var(--sh-xs);
}

.stat-item {
  display: flex;
  align-items: baseline;
  gap: 8px;

  span {
    font-size: 12px;
    color: var(--ink-500);
  }

  strong {
    font-size: 20px;
    font-weight: 650;
    color: var(--ink-900);
    letter-spacing: -0.02em;
    font-variant-numeric: tabular-nums;
  }
}

.stat-hint {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-left: auto;
  font-size: 12px;
  color: var(--ink-400);

  code {
    padding: 1px 5px;
    border-radius: 4px;
    background: var(--bg-subtle);
    font-family: var(--font-mono);
    color: var(--ink-600);
  }
}

.toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  padding: 14px 16px;
  border-bottom: 1px solid var(--line-soft);
}

.title-cell {
  cursor: pointer;

  &:hover .news-title {
    color: var(--brand-600);
  }
}

.news-title {
  font-weight: 550;
  color: var(--ink-900);
  line-height: 1.5;
  transition: color 0.15s ease;
}

.news-summary {
  margin-top: 3px;
  font-size: 12.5px;
  color: var(--ink-500);
  line-height: 1.5;
  display: -webkit-box;
  -webkit-line-clamp: 1;
  line-clamp: 1;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.tag-line {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 6px;
}

.cat-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 1px 7px;
  border-radius: 4px;
  background: color-mix(in srgb, var(--brand-500) 8%, transparent);
  color: var(--brand-700);
  font-size: 11.5px;
  line-height: 1.7;
}

.cat-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  display: inline-block;
}

/* 下拉选项与列表共用的来源/分类图标 */
.opt {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.opt-icon {
  width: 20px;
  height: 20px;
  border-radius: 6px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  flex: none;
  color: #fff;
  font-size: 11px;
  font-weight: 600;
}

.opt-icon.sm {
  width: 24px;
  height: 24px;
  border-radius: 7px;
  font-size: 12px;
}

.opt-icon img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.source-line {
  display: flex;
  align-items: center;
  gap: 8px;
}

.tag-chip {
  font-size: 11.5px;
  color: var(--ink-400);
}

/* 只有非纯文本才显示格式徽标：纯文本是默认值，标出来只会增加噪音 */
.fmt-chip {
  padding: 0 6px;
  font-size: 11px;
  line-height: 16px;
  color: var(--ink-500);
  background: var(--bg-subtle);
  border: 1px solid var(--line);
  border-radius: 4px;
}
.premium-chip {
  color: #b26a00;
  background: #fff7e6;
  border-color: #ffd591;
}
.premium-tip {
  margin-left: 8px;
  font-size: 12px;
}

.source-name {
  color: var(--ink-700);
  font-size: 13px;
}

.author {
  margin-top: 2px;
  font-size: 12px;
}

.dim {
  color: var(--ink-400);
}

.nowrap {
  white-space: nowrap;
}

.pager {
  display: flex;
  justify-content: flex-end;
  padding: 12px 20px;
}

.empty {
  padding: 36px 0;
  text-align: center;
  color: var(--ink-600);

  p {
    margin: 2px 0;
  }
}

/* ------------------------------------------------------------ 详情 */
.detail {
  min-height: 200px;
}

.detail-meta {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  margin-bottom: 16px;
}

.meta-item {
  font-size: 12.5px;
  color: var(--ink-500);

  & + .meta-item::before {
    content: '·';
    margin-right: 10px;
    color: var(--ink-300);
  }
}

.detail-summary {
  margin: 0 0 18px;
  padding: 12px 16px;
  border-left: 3px solid var(--brand-600);
  border-radius: 0 var(--r-md) var(--r-md) 0;
  background: var(--bg-subtle);
  font-size: 13.5px;
  line-height: 1.75;
  color: var(--ink-600);
}

.detail-content {
  font-size: 14.5px;
  line-height: 1.9;
  color: var(--ink-800);
  white-space: pre-wrap;
  word-break: break-word;
}

/*
 * html / markdown 渲染出来的正文不能 pre-wrap：标签之间的换行与缩进
 * 会变成真实空白，整篇文章被撑出一堆空行。排版交给元素自身。
 */
.detail-content.is-html {
  white-space: normal;

  :deep(p) {
    margin: 0 0 12px;
  }

  :deep(h1),
  :deep(h2),
  :deep(h3),
  :deep(h4) {
    margin: 20px 0 10px;
    line-height: 1.5;
  }

  :deep(h1) { font-size: 20px; }
  :deep(h2) { font-size: 18px; }
  :deep(h3) { font-size: 16px; }

  :deep(ul),
  :deep(ol) {
    padding-left: 22px;
    margin: 0 0 12px;
  }

  :deep(blockquote) {
    margin: 0 0 12px;
    padding: 4px 0 4px 12px;
    color: var(--ink-600);
    border-left: 3px solid var(--line);
  }

  :deep(pre) {
    padding: 10px 12px;
    overflow-x: auto;
    background: var(--bg-subtle);
    border-radius: var(--r-md);
    white-space: pre;
  }

  :deep(code) {
    font-family: var(--font-mono, monospace);
    font-size: 13px;
  }

  :deep(img) {
    max-width: 100%;
    height: auto;
    border-radius: var(--r-md);
  }

  :deep(a) {
    color: var(--brand-600);
    text-decoration: underline;
  }

  :deep(table) {
    width: 100%;
    margin: 0 0 12px;
    border-collapse: collapse;
    font-size: 13px;

    th,
    td {
      padding: 6px 10px;
      border: 1px solid var(--line);
    }
  }
}

.detail-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-top: 24px;
  padding-top: 14px;
  border-top: 1px solid var(--line-soft);
  font-size: 12px;
}

/* 编辑表单：两列并排，窄屏下退回单列。 */
.edit-form .form-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 0 16px;
}

@media (max-width: 720px) {
  .edit-form .form-grid {
    grid-template-columns: 1fr;
  }
}
</style>
