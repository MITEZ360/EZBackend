import { reactive, ref } from 'vue'

/**
 * 分页列表的公用状态机。
 *
 * 20 个列表页各自写了 `reactive({page, page_size}) + total + loading + load()`，
 * 加上 `reload()`（回第一页）与翻页回调。重复的不只是代码量，是三个容易写错的细节：
 *
 *  1. **竞态**：快速翻页时，第一页的响应可能比第二页晚到，把列表覆盖成旧数据。
 *     这里给每次请求编号，只有最新一次的结果会被采用。
 *  2. **越界**：删掉最后一页的最后一条后，当前页可能已经超出总页数，页面显示空白
 *     但分页器还停在不存在的页码。这里在结果为空且不在第一页时自动回退一页重取。
 *  3. **参数合并**：筛选项与分页参数是两套东西，页面常常把筛选项直接写进 query，
 *     于是「清空筛选」和「回第一页」被混在一起。这里分开：`filters` 归页面，
 *     分页归 composable，`reload()` 只做「回到第一页」。
 *
 * 不接管错误提示：请求失败由 api 客户端统一弹错，这里只保证 loading 复位。
 */

export interface PageResult<T> {
  list?: T[] | null
  total?: number | null
}

export interface UsePagedListOptions<T, F extends Record<string, unknown>> {
  /** 取一页数据；参数已含 page / page_size */
  fetcher: (params: { page: number; page_size: number } & F) => Promise<PageResult<T>>
  /** 初始筛选条件；组件内仍是响应式的，改动后调 reload() */
  filters?: F
  pageSize?: number
}

export function usePagedList<T, F extends Record<string, unknown>>(
  opts: UsePagedListOptions<T, F>,
) {
  const rows = ref<T[]>([]) as { value: T[] }
  const total = ref(0)
  const loading = ref(false)
  const pager = reactive({ page: 1, pageSize: opts.pageSize ?? 10 })
  const filters = reactive((opts.filters ?? {}) as F) as F

  // 请求序号：只有最后一次发出的请求结果会被采用
  let seq = 0
  // 越界自动回退最多一次，避免后端始终返回空时无限递归
  let correcting = false

  async function load(): Promise<void> {
    const mine = ++seq
    loading.value = true
    try {
      const res = await opts.fetcher({
        page: pager.page,
        page_size: pager.pageSize,
        ...filters,
      })
      if (mine !== seq) return // 已有更新的请求，丢弃这次结果
      const list = res.list ?? []
      rows.value = list
      total.value = res.total ?? 0

      // 当前页越界（删完最后一条、或筛选后总数变少）：回退到最后一页重取一次
      if (list.length === 0 && pager.page > 1 && !correcting) {
        const lastPage = Math.max(1, Math.ceil((total.value || 0) / pager.pageSize))
        if (lastPage < pager.page) {
          correcting = true
          pager.page = lastPage
          await load()
          correcting = false
        }
      }
    } finally {
      if (mine === seq) loading.value = false
    }
  }

  /** 回到第一页并重取（筛选项变化、增删改之后用） */
  async function reload(): Promise<void> {
    pager.page = 1
    await load()
  }

  /** 翻页；分页器已经改了 pager.page，这里只负责取数 */
  async function changePage(page: number): Promise<void> {
    pager.page = page
    await load()
  }

  /** 改页大小：页大小变化后当前页通常已无意义，回到第一页 */
  async function changePageSize(size: number): Promise<void> {
    pager.pageSize = size
    pager.page = 1
    await load()
  }

  /** 清空全部筛选并回到第一页 */
  async function resetFilters(): Promise<void> {
    for (const k of Object.keys(filters) as (keyof F)[]) {
      // 统一置空：字符串置 ''，其余置 undefined，调用方不用关心类型
      filters[k] = (typeof filters[k] === 'string' ? '' : undefined) as F[keyof F]
    }
    await reload()
  }

  return {
    rows,
    total,
    loading,
    pager,
    filters,
    load,
    reload,
    changePage,
    changePageSize,
    resetFilters,
  }
}
