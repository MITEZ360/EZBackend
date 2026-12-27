# 二次开发指南

以新增一个「客户管理」模块为例，完整走一遍：模型 → 服务 → 处理器 → 模块声明 → 接入发行版 → 权限点 → 菜单 → 前端页面 → 测试。

---

## 0. 约定

| 项 | 约定 |
| --- | --- |
| 目录 | `internal/modules/<模块>/`，通常三个文件：`service.go`、`handler.go`、`module.go`（模块声明，见第 4 节） |
| 命名 | 服务 `Service` / `XxxService`，处理器 `Handler` / `XxxHandler` |
| 分层 | handler 只做参数与响应；业务、事务、数据权限写在 service |
| 错误 | 一律返回 `*errs.Error`（`errs.NotFound/Conflict/BadRequest/Forbidden`…），由 `response.Fail` 统一渲染为 RFC 7807 `application/problem+json`（同时保留自有 `code`/`message`） |
| 列表 | 用 `query.Parse` + `p.Filter` + `query.Search` + `p.Order`，字段走白名单 |
| 权限 | 每个写操作都要挂 `middleware.RequirePerm("模块:资源:动作")` |
| 审计 | 写操作成功后调用 `middleware.AuditInfo(c, "模块名", "动作名")` |

> **提交前校验**：`make verify`（= `vet` + `check-arch` + `check-docs` + `test-unit` +
> `test-integration` + `test-web`，不含 race）或 `make verify-full`（全量 `test` 含 race +
> 覆盖率棘轮 `check-coverage`）。`make verify` 已经包含 `test/` 集成——只跑单测时
> 集成用例的语义漂移不会被发现，本项目为此付过一次代价。
> `check-arch` 自动检查依赖边界、方言分支白名单与 `pkg` 导出签名快照（改公共 API 需
> `python3 scripts/check_architecture.py --update`）；方案见 [工程实践借鉴与改进路线](engineering-practices.md) P1-1 / P1-3。
> 新增重要取舍时建议同步补一条决策记录（P2-1）。

---

## 1. 模型

`internal/model/customer.go`

```go
package model

// Customer 客户。
type Customer struct {
	Base
	Name       string `gorm:"size:128;not null;index" json:"name"`
	Level      string `gorm:"size:16;default:'normal';index" json:"level"`
	Contact    string `gorm:"size:64" json:"contact"`
	Phone      string `gorm:"size:32;index" json:"phone"`
	Email      string `gorm:"size:128" json:"email"`
	OwnerID    string `gorm:"size:32;index" json:"ownerId"`   // 负责人，用于"仅本人"数据权限
	DeptID     string `gorm:"size:32;index" json:"deptId"`    // 归属部门，用于部门级数据权限
	Status     int8   `gorm:"default:1;index" json:"status"`
	Remark     string `gorm:"size:255" json:"remark,omitempty"`
}

// TableName 表名统一 sys_ / biz_ 前缀，避免与保留字冲突。
func (Customer) TableName() string { return "biz_customer" }
```

`Base` 已提供 20 位雪花 ID 与 `created_at/updated_at/deleted_at`，无需重复定义。

在模型的 `module.go` 里声明 `Models`，框架会按模块开关决定是否建表：

```go
Models: []any{&model.Customer{}},
```

版本化迁移的 baseline 也用它，因此新增的模块专属迁移必须先用 `HasTable` 判空，
否则关闭该模块后迁移会因目标表不存在而失败。

---

## 2. 服务

`internal/modules/customer/service.go`

```go
package customer

import (
	"context"

	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/query"
)

type Service struct{ db *gorm.DB }

func NewService(db *gorm.DB) *Service { return &Service{db: db} }

// Input 新增/修改入参，binding 标签即校验规则，label 用于中文提示。
type Input struct {
	Name    string `json:"name" binding:"required,max=128" label:"客户名称"`
	Level   string `json:"level" binding:"omitempty,oneof=normal vip svip" label:"等级"`
	Contact string `json:"contact" binding:"max=64" label:"联系人"`
	Phone   string `json:"phone" binding:"omitempty,mobile" label:"手机号"`
	Email   string `json:"email" binding:"omitempty,email" label:"邮箱"`
	Status  int8   `json:"status" binding:"oneof=0 1" label:"状态"`
	Remark  string `json:"remark" binding:"max=255" label:"备注"`
}

func (s *Service) List(ctx context.Context, p *query.Params, ownerID string) ([]*model.Customer, int64, error) {
	allowed := map[string]string{
		"name": "name", "level": "level", "status": "status", "owner_id": "owner_id",
	}
	db := p.Filter(s.db.WithContext(ctx).Model(&model.Customer{}), allowed)
	db = query.Search(db, p.Keyword, "name", "contact", "phone")
	if ownerID != "" { // 演示"仅本人"数据权限；真实场景用 user.ResolveScope
		db = db.Where("owner_id = ?", ownerID)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*model.Customer
	err := db.Order(p.Order(map[string]string{"created_at": "created_at", "name": "name"}, "created_at DESC")).
		Offset(p.Offset()).Limit(p.PageSize).Find(&list).Error
	return list, total, err
}

func (s *Service) Create(ctx context.Context, in *Input, ownerID, deptID string) (*model.Customer, error) {
	c := &model.Customer{
		Name: in.Name, Level: in.Level, Contact: in.Contact, Phone: in.Phone,
		Email: in.Email, Status: in.Status, Remark: in.Remark,
		OwnerID: ownerID, DeptID: deptID,
	}
	if err := s.db.WithContext(ctx).Create(c).Error; err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Service) Update(ctx context.Context, id string, in *Input) error {
	res := s.db.WithContext(ctx).Model(&model.Customer{}).Where("id = ?", id).Updates(map[string]any{
		"name": in.Name, "level": in.Level, "contact": in.Contact,
		"phone": in.Phone, "email": in.Email, "status": in.Status, "remark": in.Remark,
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errs.NotFound("客户不存在")
	}
	return nil
}

func (s *Service) Delete(ctx context.Context, id string) error {
	res := s.db.WithContext(ctx).Delete(&model.Customer{}, "id = ?", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errs.NotFound("客户不存在")
	}
	return nil
}

func (s *Service) Get(ctx context.Context, id string) (*model.Customer, error) {
	var c model.Customer
	if err := s.db.WithContext(ctx).First(&c, "id = ?", id).Error; err != nil {
		return nil, errs.NotFound("客户不存在")
	}
	return &c, nil
}
```

---

## 3. 处理器

`internal/modules/customer/handler.go`

```go
package customer

import (
	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/middleware"
	"github.com/MITEZ360/tenon/internal/platform/httpx"
	"github.com/MITEZ360/tenon/pkg/query"
	"github.com/MITEZ360/tenon/pkg/response"
)

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func (h *Handler) List(c *gin.Context) {
	p := query.Parse(c)
	list, total, err := h.svc.List(c.Request.Context(), p, c.Query("mine") == "1" && middleware.UserID(c) != "" )
	// 上面一行仅为示例：真实实现请把数据范围判断放进 service
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.PageOK(c, list, total, p.Page, p.PageSize)
}

func (h *Handler) Create(c *gin.Context) {
	var in Input
	if !httpx.BindJSON(c, &in) {
		return
	}
	id := middleware.Identity(c)
	cust, err := h.svc.Create(c.Request.Context(), &in, id.UserID, id.DeptID)
	if err != nil {
		response.Fail(c, err)
		return
	}
	middleware.AuditInfo(c, "客户管理", "新增客户")
	response.OK(c, cust)
}

func (h *Handler) Update(c *gin.Context) {
	var in Input
	if !httpx.BindJSON(c, &in) {
		return
	}
	if err := h.svc.Update(c.Request.Context(), c.Param("id"), &in); err != nil {
		response.Fail(c, err)
		return
	}
	middleware.AuditInfo(c, "客户管理", "编辑客户")
	response.OK(c, nil)
}

func (h *Handler) Delete(c *gin.Context) {
	if err := h.svc.Delete(c.Request.Context(), c.Param("id")); err != nil {
		response.Fail(c, err)
		return
	}
	middleware.AuditInfo(c, "客户管理", "删除客户")
	response.OK(c, nil)
}

func (h *Handler) Get(c *gin.Context) {
	cust, err := h.svc.Get(c.Request.Context(), c.Param("id"))
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, cust)
}
```

> 上面 `List` 中那行"示例"是反例演示：**数据范围判断属于业务规则，必须放在 service**，
> 参照 `internal/modules/user/service.go` 的 `ResolveScope`。

---

## 4. 模块声明

`internal/modules/customer/module.go`——一个文件声明这个模块的全部装配信息：

```go
package customer

import (
	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/middleware"
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Name:   "customer",
		Label:  "客户管理",
		Desc:   "客户建档与跟进",
		Models: []any{&model.Customer{}},          // 建表跟着模块开关走
		Menus: []modulekit.Menu{                    // 扁平声明，Parent 指向目录
			modulekit.DirSystem,
			{ID: "m_customer", Parent: "m_system", Name: "客户管理", Type: model.MenuPage,
				Path: "/system/customer", Icon: "users", Perm: "biz:customer:list", Sort: 11},
			{ID: "m_customer_add", Parent: "m_customer", Name: "新增客户",
				Type: model.MenuButton, Perm: "biz:customer:create"},
		},
		Setup: setup,
	})
}

func setup(c *modulekit.Context) error {
	h := NewHandler(NewService(c.DB))
	c.Authed(func(g *gin.RouterGroup) {
		g.GET("/customers", middleware.RequirePerm("biz:customer:list"), h.List)
		g.POST("/customers", middleware.RequirePerm("biz:customer:create"), h.Create)
		g.GET("/customers/:id", middleware.RequirePerm("biz:customer:list"), h.Get)
		g.PUT("/customers/:id", middleware.RequirePerm("biz:customer:update"), h.Update)
		g.DELETE("/customers/:id", middleware.RequirePerm("biz:customer:delete"), h.Delete)
	})
	return nil
}
```

`Setup` 拿到的 `modulekit.Context` 只暴露平台能力：`DB`、`Cache`、`Limiter`、
`Config`、`Log`、`Storage`、`JWT`、`Authz`、`Events`、`Routes`（路由快照）、
`Restart`。路由分组已经带好中间件——`Authed` 是认证 + 限流 + 审计，
`Public` 是匿名 + IP 限流，`Open` 是 API 密钥认证，模块只管路径与权限点。

需要别的模块的能力时不要 import 对方，在自己包里定义一个小接口，用
`c.After` 在装配末尾注入（参考 `user.MembershipFiller`、`system.NoticeNotifier`）。

---

## 5. 接入发行版

发行版清单在 `internal/distribution/<产品>/<产品>.go`，一个产品一份：

| 文件 | 收录范围 | 适用 |
| --- | --- | --- |
| `internal/distribution/tenon/tenon.go` | 默认发行版（`bin/tenon`） | 全量能力：后台 + 资讯 + 会员 + 开放接口 |
| `internal/distribution/base/base.go` | Base 发行版（`bin/tenon-base`） | 只含后台管理基础能力 |
| `internal/distribution/msg/msg.go` | 消息管理发行版（`bin/tenon-msg`） | 后台 + 资讯 + 开放密钥 + 邮箱注册 + 会员/充值 |
| `internal/distribution/gov/gov.go` | 治理面发行版（`bin/tenon-gov`） | 服务治理三件套 + 后台 |
| `internal/distribution/catalog/catalog.go` | 全部可装配模块（仅工具读取） | 演示业务/行业模块：资讯中心这类默认不装的 |

通用能力加进对应产品包，一行空白导入：

```go
_ "github.com/MITEZ360/tenon/internal/modules/customer"
```

独立模块只加进 `catalog/catalog.go` 的空白导入与 `Optional` 名单，默认构建不含它：

```go
_ "github.com/MITEZ360/tenon/internal/modules/news"

var Optional = []string{"news"}
```

到此为止。`bootstrap`、`router`、`seed` 都不用改。运行期想关掉它，
`modules.enabled` 里不列即可；想从二进制里彻底摘掉，删掉这行导入。

如果这个发行版只要一部分模块，复制一个产品包改它的导入清单：

```bash
make modules      # 看模块与依赖，+ 为默认产品不含
make check-dist   # 校验全部产品的依赖闭包
```

产品包就是清单：`internal/distribution/<产品>/*.go` 里只有空白导入加
`const Name` / `const Product`，配套 `cmd/<产品>/main.go` 调用
`bootstrap.Main(产品.Name, 产品.Product)`。清单入库、可 review、`go build ./...`
一次覆盖全部产品，没有生成文件、没有构建标签。它依赖 `Spec.Pkg` 定位模块代码，
所以 `module.go` 里必须填 `Pkg`。

`Product` 是构建期传给前端的同一个标识（如 `tenon-base`）。`make dist-<产品>`
把它注入 `web/dist/modules.json`，二进制启动时拿这份清单与 `modulekit.Names()`
比对，不一致直接拒绝启动——防止"页面是 A 产品、后端是 B 产品"的组合出厂。


### 5.1 接入一个新的外部依赖

框架里所有中间件都遵循"未配置不创建、配置了自动激活"，新增依赖时保持同一模式：

1. 配置项放在 `internal/platform/config`，关键字段留空即代表未配置；
   需要三态时用 `*bool`（nil = 自动判断）。
2. 在 `internal/platform/<name>` 提供接口与构造函数，构造函数返回 `(nil, nil)`
   表示未启用；连接失败默认返回错误，不要静默降级。
3. 在 `bootstrap.New` 里装配，并在 `logRuntime()` 中补充一行实现名，
   让"实际连的是什么"出现在启动日志里。
4. 如果是多实例下不能共享的本地实现，在 `checkStateless()` 里登记一条检查项。
5. 健康检查：实现 `Health(ctx)`，并在 `router.healthRoutes` 的 `/healthz` 与
   `/readyz` 中调用。

```go
// 示例：新增消息队列
mq, err := mqclient.New(cfg.MQ, lg) // 未配置时返回 nil
if err != nil {
	return nil, err
}
```

---

## 6. 菜单与权限点

在模块的 `module.go` 里追加（注意 `Perm` 与路由上的权限点一致，`Parent` 指向目录 ID，
父目录也要在本模块或共享目录常量里声明）：

```go
Menus: []modulekit.Menu{
	modulekit.DirSystem, // 共享目录，多个模块重复声明只保留一份
	{ID: "m_customer", Parent: "m_system", Name: "客户管理", Type: model.MenuPage,
		Path: "/biz/customer", Icon: "users", Perm: "biz:customer:list", Sort: 9},
	{ID: "m_customer_add", Parent: "m_customer", Name: "新增客户", Type: model.MenuButton, Perm: "biz:customer:create"},
	{ID: "m_customer_edit", Parent: "m_customer", Name: "编辑客户", Type: model.MenuButton, Perm: "biz:customer:update"},
	{ID: "m_customer_del", Parent: "m_customer", Name: "删除客户", Type: model.MenuButton, Perm: "biz:customer:delete"},
},
```

> **内置菜单必须用 `m_` 前缀**。启动时靠这个前缀区分内置菜单与管理员自建菜单，
> 前者跟随模块启停，后者永不被模块开关影响。用别的命名会被当成自建菜单漏掉，
> 裁剪模块后留下点进去 404 的死入口。

> 业务种子数据只在**首次启动**（库里没有用户时）写入。但**内置菜单**是例外：
> 每次启动都会比对模块声明，补齐缺失的节点并授权给内置超管角色，因此新增框架功能后
> 升级即可看到入口，不必清库。已存在的内置菜单会同步**父节点、路由、权限点、类型**，
> 模块调整菜单归属后老库自动跟随；**名称、图标、排序、可见性**属于运营字段，
> 保留管理员的调整，不会被启动流程打回。新页面若是业务自建菜单，仍需在「菜单管理」里手工添加。

---

## 7. 前端页面

控制台在 `web/`，技术栈 **Vue 3 + TypeScript + Element Plus + Vite**。

Node 只用于**构建期**：`vite build` 产出 `web/dist`，再由 `//go:embed all:dist` 打进二进制。
部署机上没有 Node、没有 nginx、没有 `node_modules`，仍然是一个文件跑起来。

### 目录

```
web/src/
├── api/         # client.ts（axios + 401 单飞刷新）、跨模块共享的接口封装
├── components/  # TrendChart、MessageBell（铃铛未读预览）等通用组件
├── layouts/     # BasicLayout：侧边栏 + 顶栏 + 内容区
├── modules/     # 业务模块，与 internal/modules/<name> 一一对应
│   ├── types.ts     # WebModule 契约（name / routes / publicRoutes / i18n）
│   ├── registry.ts  # 自动发现 + 按 VITE_MODULES 过滤
│   └── flow/        # 单个模块：index.ts + pages/ + api.ts（只被本模块使用的接口封装）
├── pages/       # 应用壳：登录、第三方回调、个人中心、403/404
├── router/      # 路由聚合 + 登录守卫 + 菜单校验（全局策略）
├── stores/      # Pinia：auth 管 token/user/perms，message 管未读数与最近消息
├── styles/      # tokens.scss 设计令牌 → element.scss 覆盖 → base.scss
└── utils/       # 格式化、菜单图标映射
```

业务页面在 `modules/` 下自包含，路由不再写在一张总表里。约定与增删步骤见
[frontend-modules.md](frontend-modules.md)，要点：模块名必须等于后端
`modulekit.Spec.Name`，否则 `make dist` 会裁错页面。

### 开发

```bash
# 终端 1：后端
make run

# 终端 2：前端（Vite :5173，/api 代理到 :9000，带 HMR）
make web-dev
```

改完前端只需 `make web` 重新产出 dist；`make build` 会先构建前端再编译 Go。

### 构建一致性与运行期清单

前端产物和二进制必须是同一套模块，判定分两层：

1. **构建期**：`make dist-<产品>` 先按该产品的 `-print-modules` 裁前端，再编译。
   Vite 插件把 `{product, modules}` 写进 `dist/modules.json`，随页面一起嵌入。
   启动自检比对产品名与模块集合，不一致拒绝启动（`internal/bootstrap/webcheck.go`）。
2. **运行期**：`modules.enabled` / `micro.modules` 可以在已编入的模块里再裁。
   前端挂载前请求 `/api/v1/public/modules`，`hasModule()` 以返回集合为准；
   路由守卫按"路由名 → 模块名"直接落 404，软调用按同一集合跳过。

所有产品共用 `web/dist`，构建流程由 `scripts/build_product.py` 用文件锁串行化：
`make -j dist` 时也不会出现 A 产品嵌入 B 产品页面的情况。

### 已实现页面

| 路由 | 页面 | 可作为哪种参考 |
| --- | --- | --- |
| `/dashboard` | 仪表盘 | 统计卡片、手写 SVG 折线图、公告列表 |
| `/system/user` | 用户管理 | 部门树筛选、增删改弹窗、Excel 导入导出、批量删除 |
| `/system/role` | 角色管理 | 数据范围单选卡、菜单权限树（半选提交）、抽屉 |
| `/system/menu` | 菜单管理 | 树形表格、按类型联动表单、图标选择 |
| `/system/dept` | 部门管理 | 树形表格、上级选择防环 |
| `/system/dict` | 字典管理 | 左右双栏联动、字典项维护 |
| `/system/config` | 参数配置 | 内置参数保护、按类型渲染开关/选择器、值校验、加密值掩码 |
| `/system/notice` | 通知公告 | 非表格列表、详情抽屉、草稿态 |
| `/ops/job` | 定时任务 | cron 预设、启停开关、手动执行、日志抽屉 |
| `/ops/file` | 文件管理 | 拖拽上传、扩展名色块、下载 |
| `/ops/login-log` | 登录日志 | 日期范围筛选、清理历史 |
| `/ops/operation-log` | 操作日志 | 多条件筛选、请求响应详情、状态码映射 |
| `/ops/online` | 在线用户 | 会话标记、强制下线 |
| `/ops/monitor` | 服务监控 | 自动刷新、指标卡、路由清单 |

写新页面时优先复制同类页面，权限按钮统一用 `v-perm`，接口统一走 `src/api/*.ts`。

### 新增一个页面

页面属于某个业务模块，放到 `web/src/modules/<name>/pages/`，路由写在该模块的
`index.ts`。**不要**改 `router/index.ts`——那是应用壳与全局守卫。

**1. 建组件** `web/src/modules/biz/pages/customer.vue`：

```vue
<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/client'

interface Customer {
  id: string
  name: string
  contact?: string
  phone?: string
  status: number
}

const rows = ref<Customer[]>([])
const total = ref(0)
const loading = ref(false)
const query = reactive({ page: 1, page_size: 10, keyword: '' })

async function load() {
  loading.value = true
  try {
    const res = await api.get<{ list: Customer[]; total: number }>('/customers', {
      page: query.page,
      page_size: query.page_size,
      keyword: query.keyword || undefined,
    })
    rows.value = res.list
    total.value = res.total
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="page">
    <div class="page-head">
      <div>
        <h1 class="page-title">客户管理</h1>
        <p class="page-desc">维护客户档案与联系人</p>
      </div>
      <div class="page-actions">
        <el-button v-perm="'biz:customer:create'" type="primary">新增客户</el-button>
      </div>
    </div>

    <div class="card">
      <div class="toolbar">
        <el-input v-model="query.keyword" placeholder="搜索客户名称" style="width: 240px" @keyup.enter="load" />
      </div>
      <el-table v-loading="loading" :data="rows" row-key="id">
        <el-table-column prop="name" label="客户名称" min-width="180" />
        <el-table-column prop="contact" label="联系人" width="120" />
        <el-table-column prop="phone" label="手机号" width="140" />
        <el-table-column label="状态" width="100">
          <template #default="{ row }">
            <span class="status-dot" :class="row.status === 1 ? 'is-on' : 'is-off'">
              {{ row.status === 1 ? '启用' : '禁用' }}
            </span>
          </template>
        </el-table-column>
      </el-table>
    </div>
  </div>
</template>
```

**2. 模块入口** `web/src/modules/biz/index.ts`：

```ts
import { defineWebModule } from '../types'

export default defineWebModule({
  name: 'biz', // 必须等于后端 modulekit.Spec.Name
  routes: [
    {
      path: 'biz/customer',
      name: 'biz-customer',
      component: () => import('./pages/customer.vue'),
      meta: { title: '客户管理' },
    },
  ],
})
```

`registry.ts` 用 `import.meta.glob` 自动发现，无需注册。`make web PRODUCT=<产品>`
时后端会报出该产品编译进来的模块名传给前端，未选模块的页面 chunk 不进产物。

**3. 后端菜单**：`path` 填 `/biz/customer`，与模块内 `routes[].path` 加前导斜杠后一致；
`icon` 用 `utils/icons.ts` 里已有的键，没有就加一条映射（后端只存语义名，不依赖具体图标库）。

### 权限

| 场景 | 用法 |
| --- | --- |
| 隐藏无权限的按钮 | `v-perm="'system:user:create'"` |
| 置灰而非隐藏 | `v-perm.disable="'system:user:create'"` |
| 代码里判断 | `auth.can('system:user:create')`，数组表示任一满足 |
| 超管 | `auth.isSuper`，权限点含 `*` 时恒为 true |

**前端隐藏只是体验，后端 `RequirePerm` 才是真正的拦截**，两边都要写。

### 设计规范

改界面前先读 `web/src/styles/tokens.scss`，颜色、圆角、阴影只从这里取：

```scss
color: var(--ink-900);          // 主文字
background: var(--bg-page);     // 页面底色 #f7f8fa
border: 1px solid var(--line);  // 卡片描边
border-radius: var(--r-lg);     // 12px，卡片
box-shadow: var(--sh-xs);       // 卡片
```

几条约定：

- **不要写 `#409EFF` 这类 Element 默认色**，用 `var(--brand-600)`
- **卡片靠边框分层，不堆阴影**：只有浮层（弹窗/下拉）用 `--sh-lg` 以上
- **表格不画竖线**，表头底色 + 行分隔线足够
- **数字加 `.num` 类**，用 `tabular-nums` 保证列对齐
- 页面标题区统一用 `.page-head` + `.page-title` + `.page-desc`

## 8. 测试

### 8.1 单元测试要求（二八原则）

新功能必须带单元测试，但**不追求 100% 覆盖**：用约 20% 的用例覆盖 80% 的风险面。
达标与否看下面四条，不看覆盖率数字。

| 要求 | 具体做什么 | 反例（不算数） |
| --- | --- | --- |
| 主路径 | 成功一次，断言业务结果 | `if err != nil { t.Fatal }` 就算测过 |
| 失败路径 | 至少一条错误分支：参数非法 / 依赖返错 / 权限不足 | 只测 happy path |
| 边界 | 空值、零值、上限、格式非法各挑最可能的一条 | 枚举所有组合 |
| 装配 | 构造函数 / 注册逻辑有一次端到端构造测试，且重复构造不 panic | 只测被装配的零件 |

第四条的教训来自本项目：`logger.New` 曾长期 0% 覆盖——字段测试都是手工拼 `zap` core，
`New` 里漏装 `resourceFields` 或 `severityNumberCore` 时测试全绿，只有线上日志缺字段。
**装配代码的测试必须经过装配入口本身。**

```go
// 好：经过 New，读真实输出，装配错了就红
l, _ := New(Options{Config: config.Log{Dir: dir}, Service: "tenon"})
l.Error("boom")
data, _ := os.ReadFile(filepath.Join(dir, "t.log"))
if !strings.Contains(string(data), `"severity_number":17`) { t.Fatal(...) }

// 差：手工拼 core，绕过了 New 的装配
core := zapcore.NewCore(encoderConfig(false), sink, zap.DebugLevel)
```

不强求覆盖的四类：框架已提前过滤的防御分支、依赖平台调用失败的路径
（`os.Executable`、`rand.Read`）、纯模板/样式代码、以及 `pages/`、`layouts/`
（前端覆盖率配置已排除）。

覆盖率棘轮 `make check-coverage` 只保证"不下降"：新增代码把数字拉低说明用例不够，
但数字本身不是达标线——一个 90% 覆盖的模块同样可能没测到关键失败分支。


`test/customer_test.go`（复用 `newEnv`）：

```go
func TestCustomerCRUD(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")

	code, body := e.call(http.MethodPost, "/api/v1/customers", map[string]any{
		"name": "某某科技有限公司", "contact": "王经理", "phone": "13900001111", "status": 1,
	}, e.token)
	if code != http.StatusOK {
		t.Fatalf("创建失败: %d %v", code, body)
	}
	id := dataOf(body)["id"].(string)

	code, body = e.call(http.MethodGet, "/api/v1/customers?page=1&page_size=10&keyword=某某", nil, e.token)
	if code != http.StatusOK || len(dataOf(body)["list"].([]any)) != 1 {
		t.Fatalf("查询失败: %d %v", code, body)
	}

	if code, _ := e.call(http.MethodDelete, "/api/v1/customers/"+id, nil, e.token); code != http.StatusOK {
		t.Fatal("删除失败")
	}
}
```

跑：

```bash
go test ./test/ -run TestCustomerCRUD -v
make test-unit          # 仅单元测试，日常开发最快
make test-integration   # 仅 test/ 集成测试
make test               # 全量（含 -race）
make verify             # vet + check-arch + check-docs + 单测 + 集成 + 前端（提交前）
make verify-full        # 全量测试（含 race）+ 覆盖率棘轮（发版前）
check-docs              # README 事实数字与代码一致（模块/接口/页面）
check-coverage          # 覆盖率不得低于 coverage.baseline.json
vuln                    # govulncheck 依赖漏洞扫描
make test-dialect       # 临时起 MySQL+PG 容器跑跨方言契约测试（需 Docker）
```

**测试分层**（P1-3）：

| 层 | 位置 | 时机 | 命令 |
| --- | --- | --- | --- |
| 后端单元 | `internal/**/*_test.go`、`pkg/**/*_test.go` | 每次改动 | `make test-unit` |
| 前端单元 | `web/tests/**/*.spec.ts` | 每次改动 | `make test-web` |
| 集成 / 启动自检 | `test/*_test.go` | 提交前、发版前 | `make test-integration` |
| 端到端 / 压测 | `test/e2e_test.go`、`test/bench_test.go` | 里程碑 | `make verify-full` |

### 8.1 单元测试的写法约定

单测的用途是「每次改动都知道有没有碰坏已有行为」，不是刷覆盖率数字。
所以先定约束，再谈覆盖：

1. **不依赖外部世界**：不起服务、不连 Redis、不连对象存储、不发 HTTP。
   - 缓存、HTTP、第三方提供方一律用 `internal/testkit` 的替身：
     `testkit.Cache`（可注入故障的缓存）、`testkit.HTTP`（按「方法 + URL 片段」
     编排响应，也能直接返回网络错误）。第三方登录的测试就是这么做的：
     令牌接口回 500、微信 `errcode=40013`、QQ 的 JSONP 响应，都是编排出来的，
     一次真实请求都不发。
   - 数据库用 `glebarez/sqlite` 开 `t.TempDir()` 下的临时库。这是有意保留的例外：
     `*gorm.DB` 是具体类型，各服务方法都直接调它，抽成接口要改遍所有模块的方法签名，
     维护成本远高于收益；而 sqlite 编译期内嵌、进程内执行、每例几十毫秒，
     既没有外部服务也没有网络。**要验的是「数据库操作失败后的行为」**，
     用 `testkit.FailTable(db, "update", "sys_session", err)` 让指定表的某类操作返回错误，
     而不是去连一个会坏的数据库。
   - 前端在 `web/tests/setup.ts` 里把 axios 适配器换成「默认拒绝联网」，
     需要请求的用例显式挂假适配器（见 `web/tests/api/client.spec.ts`）。
   - 判断标准：**新增一条测试时，先问它会不会因为「对方没启动」而红**。
     会红就说明依赖没打桩。
2. **断言写在行为上**：断言「点了确认必须调一次接口」，而不是「`pwdSubmitting`
   变过 true」。前者改实现仍然有效，后者一重构就红。
3. **一个用例只验一件事**，用例名写清「输入 -> 期望」，失败时不必读代码。
4. **新功能必须带测试**。提交前 `make verify` 会跑前后端单元测试，红的就是
   要么改代码要么改断言，不允许绕过。
5. **接口层也要测**：handler 只做绑定与序列化，但状态码、`c.Param`、必填校验
   错了前端就只能看到 200 + 空数据。`internal/apitest` 提供不监听端口的 gin
   测试装置（`apitest.Call`），直接调处理器。

**成因记录**：早先「重置密码弹窗点确认没反应」是靠人肉开浏览器发现的。
根因之一是「能不能提交」只依赖 Element Plus 的表单规则，规则没生效就静默返回。
现在组件自己判一次口令合法性，并有 `web/tests/components/ResetPasswordDialog.spec.ts`
钉住「两次不一致不发请求 / 提交失败不关窗 / 提交中不重复发」。

**覆盖率口径**：`make cover-unit` 是后端单元口径（排除 `test/`），
`make test-web-cover` 出前端报告（`web/coverage/index.html`）。
不设硬阈值——阈值容易被「为了让门禁变绿而写的空断言」兑掉；
看的是「新增模块有没有对应测试」。

**版本锁定**：`vitest` / `@vitest/coverage-v8` 钉在 `2.1.9`（不带 `^`）。
项目用的是 Vite 8，而 Vitest 2 的 `vite` 依赖是 `^5.0.0`，`node_modules` 里会多一套
嵌套打包器——多出来的只是开发依赖，不进产物、不影响 `make build`。
升到 Vitest 5 可以消掉这套重复依赖，但它的覆盖率写文件走 file URL，
在本机沙箱的文件系统垫片下会 `instanceof` 失败（`make test-web-cover` 报
`Right-hand side of 'instanceof' is not callable`）。覆盖率可用优先于依赖体积，
所以先不升；将来升级要先确认这一点。

**启动自检**：`bootstrap.New` 装配完成后会探测数据库连通性、缓存读写、存储可用性
（关键项，失败即拒绝启动），并检查迁移版本与种子状态（非关键，只告警）。
报告挂 `app.SelfCheck`，启动日志打印 `selfcheck=true/false`；`test/selfcheck_test.go`
断言健康装配全绿、关键依赖不可达时 fail-fast。

**跨方言契约验证**（P1-4）：`test/dialect_test.go` 用同一套断言覆盖 MySQL / PostgreSQL，
重点验证 epoch 毫秒时间列（PG 的 `INTEGER` 装不下，必须 `BIGINT`）、JSON、布尔、唯一索引、
中文 `LIKE` 模糊查询。未设 DSN 时自动跳过，本地 `go test ./...` 不受影响。两种方式运行：

```bash
make test-dialect                    # 自动起/停临时容器（需 Docker，推荐）
# 或手动指定已运行的数据库：
TENON_TEST_MYSQL_DSN='root:pwd@tcp(127.0.0.1:3306)/tenon' \
TENON_TEST_PG_DSN='postgres://u:p@127.0.0.1:5432/tenon?sslmode=disable' \
  go test ./test/ -run TestDialect -v
```

> 教训来源：某项目曾因 5 张表用 `INTEGER` 存 epoch 毫秒在 PG 上完全不可用，
> 而 SQLite（动态类型、`INTEGER` 为 64 位）侧的测试永远发现不了。故发布前务必跑一次真库。

---

### 8.3 公用能力：先找现成的，不要另写一份

这个项目已经沉淀了一批公用能力，但历史上出现过"同一件事写三份"的情况（脱敏三份、
下载三份、出站 HTTP 客户端四份）。**新增功能前先查下表**，找不到再考虑加。

| 需求 | 用这个 | 之前重复过什么 |
| --- | --- | --- |
| 出站 HTTP（第三方：短信/支付/OAuth） | `pkg/httpc.New(label, timeout)` | 四处各自 `&http.Client{}`，链路与指标全丢 |
| 出站 HTTP（内部服务） | `pkg/client` | — |
| 链路注入 | `telemetry.InjectTrace(ctx, header)` | 客户端内联一份 |
| JSON 绑定 + 字段校验 | `httpx.BindJSON` / `BindQuery` / `Bind` | 12 处手写 `ShouldBindJSON`，跳过 validate |
| 查询参数整数 | `httpx.QueryInt(c, key, def)` | 手写 `strconv.Atoi` |
| 分页参数 | `query.Parse` | — |
| 分页响应 | `response.PageOK` / `PageOKWith` | 手写 `gin.H{"list","total"}` |
| 错误响应 | `response.Fail` + `errs.*` | — |
| 手机号 / 邮箱 / 密钥掩码 | `utils.MaskPhone` / `MaskEmail` / `MaskSecret` | user、system、recharge 各写一份 |
| 敏感字段占位符 | `utils.MaskedPlaceholder` / `MaskIfSet` | 三处各写 `"******"` 字面量 |
| 字符截断 | `utils.TruncateRunes`（静默）/ `Truncate`（带省略号） | monitor 自己写按字节回退 |
| 本地存储 | `utils/storage`（`getItem`/`setItem`/`getJSON`） | 四处直调 `localStorage`，无异常处理 |
| 时间格式化 | `fmtTime` / `fmtShortTime` / `fmtDate` / `fromNow` | 页面自己 `toLocaleString` |
| 数字千分位 | `fmtNumber` | 7 处 `Number.toLocaleString()` |
| 字节 / 时长 | `fmtBytes` / `fmtDuration`（前端）、`utils.FormatBytes`（后端） | — |
| 文件下载 | `saveBlob` | 三处手写 `createObjectURL`，其中一处漏 `appendChild` 在 Safari 失效 |
| 复制到剪贴板 | `copyText` | 四处直调 `navigator.clipboard`，内网 HTTP 下静默失败 |
| 分页列表状态机 | `usePagedList({fetcher, filters})` | 20 个列表页各自 `reactive({page, page_size}) + load()` |
| 定时轮询 | `usePolling(fn, ms, {enabled})` | 三处各自 `setInterval`，都没处理页面可见性 |
| 公开写入口声明 | `routekit.PublicWrite` | 中间件里一张硬编码路径表 |
| 模块注册 | `modulekit.Register` + 发行版清单 | — |

判断标准：**如果两个地方出现超过 3 行的相同逻辑，它就是公用能力**，该进 `pkg/`
或 `web/src/utils`。例外是各模块特有的语义（比如"新闻状态参数是可选的 int8"），
那种情况写在自己模块里没问题。

### 8.4 可观测性与交互契约的接入成本

日志、指标、埋点、限流、错误响应、分页都是**框架级**的：新模块只声明业务，
这些能力在入口处统一挂载。下面两张表说明「什么都不用做」和「要写一行」的边界，
免得下一个人去翻代码猜。

**自动继承，不需要任何代码**

| 能力 | 挂载点 |
| --- | --- |
| 访问日志 + `trace_id` / `span_id` / `trace_flags` | `router.go` 的 `e.Use` |
| HTTP 指标（耗时、状态码、在途数） | `middleware.Metrics()` |
| 业务操作指标 `tenon_business_operations_total{module,result}` | 审计中间件发 `audit.operation` 事件，`app.go` 订阅后转成指标 |
| 数据库日志 + `db_client_*` 指标 | `database.Open` 里的 `logger.Gorm` |
| 出站调用指标 | `pkg/client` 内建 |
| 鉴权 / 限流 / 审计 | 路由组 `modulekit.Authed` / `Public` / `Open` |
| 前端页面访问、错误、Web Vitals | `router.afterEach`、`main.ts` 的 `errorHandler`、`installTelemetry()` |
| 错误响应 RFC 7807 | `response.Fail` |
| 分页参数解析（`page_size` / `pageSize` / `sort` / `keyword`） | `query.Parse` |

**需要写一行声明**

| 场景 | 写法 | 漏了会怎样 |
| --- | --- | --- |
| 匿名但会写数据的入口（埋点、回调、匿名表单） | `routekit.PublicWrite("理由")` | 静默降级成全站 200rps 限流，无任何报错 |
| 分页列表接口 | `response.PageOK` / `response.PageOKWith` | 手拼 `gin.H{"list","total"}` 会缺 `page/pageSize/pages`，前端分页控件空转 |
| 前端业务事件（导出成功、批量删除） | `track('export.done')` | 各自拼 `sendBeacon` 会丢掉批量、脱敏与通道回退 |
| 新增模块 | `modulekit.Register` + 发行版清单一行 blank import + `web/src/modules/<name>/index.ts` | 不装配 |

**两类列表形状，不能混**

1. **分页列表** → `{ list, total, page, pageSize, pages }`，可额外带汇总字段
   （如接口清单的 `groups` / `fixed` / `override`）。用 `response.PageOKWith`。
2. **全量小列表**（下拉枚举、统计项、内存快照）→ `{ list }`。**不要**塞
   `total: len(list)` 冒充分页：形状像分页但缺 `page/pageSize/pages`，调用方按
   分页解析会拿到 `undefined`。

前端也遵守同一套：分页列表读 `res.total`，全量列表读 `res.list`，不要两种混用。

新列表页用 `usePagedList`，不要自建分页状态：它已经处理了请求竞态（快速翻页时旧响应
不覆盖新结果）与页码越界（删掉最后一页最后一条后自动回退）。页面只声明"取哪一页"：

```ts
const { rows, total, loading, pager, filters, reload, changePage } =
  usePagedList<RoleRow, { keyword: string }>({
    fetcher: (p) => roleApi.list({ page: p.page, page_size: p.page_size, keyword: p.keyword || undefined }),
    filters: { keyword: '' },
  })
```

模板里 `v-model:current-page="pager.page"` + `@current-change="changePage"`。

## 9. 自检清单

- [ ] 模型注册到 `bootstrap.models()`，`make build` 通过
- [ ] 每个写接口都挂了 `RequirePerm`，权限点与菜单种子一致
- [ ] 写操作成功后调用了 `middleware.AuditInfo`
- [ ] 匿名写入口用 `routekit.PublicWrite`，不是 `Public`
- [ ] 分页列表用 `response.PageOK`/`PageOKWith`，不手拼 `gin.H{"list","total"}`
- [ ] 前端埋业务事件用 `track()`，不自拼 `sendBeacon`
- [ ] 列表接口的过滤/排序字段都在白名单里
- [ ] 涉及敏感字段（手机号/身份证/金额）做了脱敏或权限控制
- [ ] 删除操作用软删除，并对"有下级/有引用"做拦截
- [ ] 前端按钮用 `can()` 控制，后端仍然校验
- [ ] 至少一个有权限用例 + 一个无权限用例
- [ ] 新功能带单元测试（后端 `*_test.go` / 前端 `web/tests/*.spec.ts`），`make verify` 全绿
- [ ] `gofmt`、`go vet` 干净

---

## 10. 分支模型与提交规范

### 10.1 分支约定

`main` 是唯一长期分支，也是**默认的提交目标**。基础框架与核心通用能力直接
提交到 `main`，不为它们单独开分支——这些能力属于框架本身，每一次演进都应
立即成为后续业务分支的起点，额外的分支与合并只会让基线出现分叉。

直接进 `main` 的范围（框架自身）：

| 类别 | 示例 |
| --- | --- |
| 认证与安全 | 登录、JWT、验证码、两步验证、密码策略 |
| 权限模型 | RBAC、数据权限、菜单与权限点 |
| 组织与基础数据 | 用户、部门、角色、字典、参数配置 |
| 平台能力 | 审计日志、任务调度、文件存储、站内消息、监控指标 |
| 前端基座 | 布局、设计系统、路由守卫、通用组件 |
| 工程与构建 | 依赖升级、Makefile、Dockerfile、文档 |

需要开分支的是**面向具体业务的衍生功能**：它们不属于框架基线，是否合入、
何时合入取决于项目排期。

| 分支 | 用途 | 命名示例 |
| --- | --- | --- |
| `feature/*` | 具体业务模块、行业特性、定制页面 | `feature/customer-module` |
| `fix/*` | 非紧急缺陷修复 | `fix/user-export-filter` |
| `hotfix/*` | 生产问题紧急修复，从 `main` 切出 | `hotfix/login-lockout` |
| `chore/*` | 影响面大、需要评审的依赖或构建调整 | `chore/upgrade-gorm` |

判断标准一句话：**改完之后所有下游项目都会受益，就进 `main`；只有当前项目
需要，才开分支。**

### 10.2 日常工作流

核心通用能力直接提交：

```bash
git switch main

# ... 开发、自测 ...
make test && make build
./scripts/smoke.sh

git add -A
git commit -m "feat(auth): 两步验证支持扫码绑定与恢复码"
git push origin main
```

提交前必须满足：可编译、可启动、`make test` 与 `scripts/smoke.sh` 全部通过、
工作区没有残留调试文件。`main` 在任何提交点都应该能直接发版。

衍生业务功能走分支：

```bash
git switch main
git pull --ff-only

git switch -c feature/customer-module
# ... 开发、自测 ...
make test && make build

git switch main
git merge --no-ff feature/customer-module
git branch -d feature/customer-module
```

合并前先同步 `main`，避免历史分叉过深：

```bash
git switch feature/customer-module
git rebase main                    # 或 git merge main
```

如果核心能力误开了分支并已合并，在**尚未推送远端**时可以压平成一次直接提交：

```bash
git reset --soft <合并前的提交>
git commit -C <分支上的提交>
```

一旦推送，就不要再改写公共历史，改用新的正向提交修正。

### 10.3 提交信息

采用 Conventional Commits，`type` 固定下列取值，`scope` 用模块或目录名：

```
feat(user): 新增批量导入与失败明细
fix(auth): 修正刷新令牌并发续期产生的重复会话
refactor(query): 抽取过滤参数白名单
perf(cache): 字典加载改为一次性管道
docs(api): 补充消息中心接口
chore(deps): 升级 gorm 至 1.25.6
```

- 标题不超过 50 字，祈使句，不加句号
- 正文说明**为什么改**与影响面，不重复代码里已能看出的内容
- 一个提交只做一件事；格式化与逻辑改动分开提交

### 10.4 版本标签

发布在 `main` 上打 annotated tag，版本号遵循 `vMAJOR.MINOR.PATCH`：

```bash
git tag -a v1.1.0 -m "新增客户模块与消息批量操作"
git push origin main --tags
```

`Makefile` 会把 `git rev-parse --short HEAD` 写入二进制的 `version.Commit`，
构建产物与提交一一对应。

### 10.5 保护建议

推送到远端后对 `main` 开启分支保护，重点是**检查通过**而不是禁止直推：

- 要求 `make test`、`make build` 通过，且不允许强制推送
- 核心能力的提交允许维护者直接推送；若团队统一要求走 PR，也应由框架维护者
  当天合并，避免基线长期滞后、下游业务分支越拉越远
- 本地仓库不需要这些限制，但每次提交后应跑一遍 `scripts/smoke.sh`

---

## 11. 踩坑记录

> 按「现象 → 根因 → 处理」记录真实踩过的坑，靠检索而非口头传递。重要取舍另见
> [decisions.md](decisions.md)。

| 现象 | 根因 | 处理 |
| --- | --- | --- |
| Swagger 挂载 panic：catch-all `*any` 与静态段 `doc.json` 冲突 | Gin 同一层不能同时注册通配与静态段 | 只注册一条 `GET /docs/*any`，在 handler 内按 `c.Param("any")` 分流 `doc.json` / 首页 / UI 资源 |
| 资讯游标翻页重复、乱序 | 本地时间与 UTC 混用，SQLite 字符串比较时间 | 全链路统一 `UTC()`，游标用 `(published_at, id)` 复合键 |
| 会员筛选 `member + none != total` | `none` 未排除"等级已停用但未过期"的用户 | 重写三态筛选条件，把停用等级算入非会员 |
| 会员等级更新时 `benefits` 清不空 | GORM `Updates(map)` 忽略空切片 | 显式传序列化后的 JSON 字符串 `[]` |
| 用 `Update("benefits", lv.Benefits)` 更新 `serializer:json` 切片字段报 `unsupported type model.Benefit, a struct` | GORM 只在 struct `Updates` / `Select` 路径触发 `Serializer`；`Update` 单列绕过了序列化器 | 统一 `db.Model(&lv).Select("Benefits").Updates(&lv)`（包含空切片场景），或显式传序列化后的 JSON 字符串 |
| 图标上传后客户端 404 | 本地存储目录没有公开静态路由 | router 在本地模式挂载 `e.Static(baseURL, localDir)` |
| `go mod tidy` 把 go.mod 升到 1.23、编译失败 | 新依赖（goose/swag/gin-swagger/x 系列）要求更高 Go 版本 | 锁定兼容版本 + `GOTOOLCHAIN=local`，`replace modernc.org/sqlite v1.23.1` 绕过间接升级 |
| OAuth 回调路由与静态段冲突 | `/auth/oauth/:name/callback` 与 `/oauth/providers`  Param 层级冲突风险 | 改为 `/api/v1/oauth/callback/:name`，静态段与参数路由分层 |
| 绑定表允许同一外部账号绑多个用户 | 唯一索引误含 `user_id`，与按 `(provider,subject)` 查询不一致 | v4 迁移重建为两个两列唯一约束，冲突返回 409 |
| GFS 演练把 40 份备份全保留 | 只做同槽位去重，没限制每档槽位总数 | 每档只取最近 N 个槽位，达上限即停止该档选取 |
| GORM 故意制造唯一键冲突后，后续查询报错 | 复用同一 `*gorm.DB` 句柄，Statement 被失败的 INSERT 污染 | 每次操作新建句柄 `q()`，不复用带状态的 Session |
| 前端构建清掉被追踪的 `web/dist/.gitkeep` | Vite 构建清空 dist 目录 | 构建后 `git checkout -- web/dist/.gitkeep` 再提交 |
| 以为没有 Go 运行时指标，实际一直有 | `client_golang` 的 `DefaultRegisterer` 在 init 时自动挂载 Go/Process collector，源码里 grep 不到；手动再注册反而 panic | 判断运行时行为用 `Gather()` + 指标名断言，不用源码搜索 |
| 本系统的 trace_id 与上游永远对不上 | `traceparent` 的 trace-id 是**第 2 段**（32 位），原实现取第 3 段（parent-id，16 位）；取错不报错，只是两边各成一条链 | `ParseTraceparent` 严格校验四段定长与字符集，取第 2 段 |
| 自己生成的链路永远发不出 `traceparent` | 生成器产出 36 位带横线的 UUID，客户端只对 32 位十六进制发标准头；两个组件各自"正确" | 统一 `telemetry.NewTraceID()`，格式校验只有一份 |
| 指标名与社区看板、告警模板全对不上 | 自建 `tenon_http_requests_total` 等，采集端要写一份映射表 | 改用 OTel semconv 名（`http_server_request_duration_seconds`）；semconv 没有的独立 counter 删掉，数量从直方图 `_count` 派生 |
| 第二个应用实例启动就 panic | `RegisterDBPool` 每次启动都 `MustRegister`，Prometheus 注册表是进程级全局状态 | `sync.Once` + 原子指针：注册一次、db 可替换 |
| 空数组请求一直 400，提示是 `validator: (nil *[]route.RouteInput)` | `validate.Struct` 只接受结构体，传切片返回 `InvalidValidationError`，被当成校验失败 | 识别该错误类型并跳过字段级校验（批量接口入参本来就是切片） |
| 审计表里出现支付私钥 | `sanitizeBody` 枚举精确字段名，列表里没有 `apiKey` / `privateKey` / `accessKeySecret` | 改为按敏感词子串匹配键名，只处理字符串值 |
| 前端按约定传 `group` 筛选，结果没变化 | 后端收下参数却没有对应字段可比，只能忽略 | 补 `Group` 字段并实现筛选；约定要有消费方，否则只是单边的 |
| Safari 上导出恢复码无反应 | `<a>` 没有挂进文档树，`click()` 不触发下载 | 统一 `saveBlob`（含 appendChild / revokeObjectURL） |
| 内网 HTTP 下"复制"按钮点了没反应 | `navigator.clipboard` 只在安全上下文存在，非 HTTPS 时是 `undefined` | `copyText` 回退 `execCommand('copy')` |
| 登录成功，但下一次请求没有令牌 | `localStorage.setItem` 在无痕模式/配额满时抛 `QuotaExceededError` | `utils/storage` 写失败降级到内存 |
| 同一份数字在两台机器上分隔符不同 | `Number.toLocaleString()` 不传参按浏览器语言格式化 | `fmtNumber` 固定 locale |
| 接口快照对比失去作用 | 接口改为分页后，快照请求只拿到第一页 20 条 | 快照请求显式带 `page_size=500` |
| 攻击者故意输错别人的用户名就能锁死该账号 | 锁定按账号判定，任何来源都能触发，且每补一次失败就重置 TTL | 锁定键改为 `(账号, 来源)`；账号全域计数只用于提升挑战难度 |
| Base 版页面去调 `/membership/me`，后端返回 404 | 二进制嵌的是全量前端：`VITE_MODULES` 为空，`hasModule()` 把空清单解释成"全量"，守卫全部放行 | `make web` 全量构建显式注入默认产品（`cmd/tenon`）的模块清单；`dist/modules.json` 随产物嵌入，启动时与编译期模块集合比对，不一致拒绝启动 |
| `make -j dist` 产出的二进制页面与发行版不符 | 所有产品共用 `web/dist`，"裁前端 → 编译 → 恢复"没有互斥，A 产品可能嵌入 B 产品的页面 | 用 `scripts/build_product.py` 的 fcntl 文件锁把整段串行化；锁随进程退出自动释放，不留脏锁 |
| 接入采集端时每套部署都要写时间格式 | zap 的 ISO8601TimeEncoder 把偏移写成 `+0800`，不是 RFC3339；Loki/Filebeat/Collector 的默认时间解析都不认 | `EncodeTime` 改 `RFC3339NanoTimeEncoder`；用 `time.Parse(RFC3339Nano)` 断言，ISO8601 的紧凑偏移会被它拒绝 |
| 改了 `format: console`，容器里的日志解析全挂 | 彩色编码器只看配置不看输出目标，stdout 是管道时照样写 ANSI 转义 | 彩色条件改为「`format=console` 且 stdout 是终端」；文件出口永远 JSON |
| 配了采样，Error 日志却少了很多 | `zapcore.NewSamplerWithOptions` 按「级别 + body」计数，对 Error 一样生效，异常风暴时按 1/100 丢 | 采样拆成两条路径：阈值及以上直通，Warn 及以下才进 sampler |
| 脱敏 core 包上了，字段还是明文 | 只嵌入 `zapcore.Core` 的包装没有自己的 `Check`，`CheckedEntry` 记的是内层 core，`Write` 直接绕过这一层 | 包装必须实现 `Check` 并 `AddCore(e, c)` 把自己登记为写入目标；同时不能包在采样器外层，否则 `Check` 短路掉采样计数 |
| K8s 里 `kubectl logs` 是空的 | ConfigMap 写了 `TENON_LOG_CONSOLE=false`，日志只进 emptyDir 的 `/app/logs`，节点采集器读不到 Pod 内卷 | 容器形态统一 `console: true` + `dir: ""`；空环境变量在配置层是显式覆盖，不会退回默认目录 |

---

### 11.1 反复出现的六类错误

单条坑会重复出现，因为背后是同一类错误的思维习惯。下面是它们的共同形状。

**① 用源码搜索代替运行时验证**

`grep NewGoCollector` 为空 → 断定"没有运行时指标"，结论完全错误（collector 由
`DefaultRegisterer` 在 init 自动挂载）。同理，判断"限流是否生效"不能看配置项存在，
要看 `tenon_rate_limit_denied_total` 是否增长。

> 防御：凡是"运行时是否发生"的问题，用一次 `Gather()` / 一次真实请求 / 一条断言来回答，
> 不用 grep。

**② 两个各自正确的组件，组合起来失效**

生成器产出合法 UUID、客户端只接受 32 位十六进制——两边单测都绿，链路始终是断的。
同类：后端返回 `{list,total}`、前端按 `{list,total,page,pageSize,pages}` 解析。

> 防御：契约两侧要么共用同一个常量/类型，要么有一条**跨边界**的断言（e2e 或快照）。
> 单侧测试证明不了接口对得上。

**③ 枚举式白名单永远不全**

脱敏字段名（漏 `privateKey`）、公开写路径表（漏一行静默降级）、权限放行列表
（漏一条新接口）。枚举的问题不是"这次写漏了"，而是**新增项不会被强制登记**。

> 防御：改成按规则匹配（敏感词子串）或声明式（路由上标 `PublicWrite`），
> 让"新增"这件事在声明处就完成，而不是在另一个文件里补一行。

**④ 注册与初始化不幂等**

`MustRegister` 每次启动都调用、全局注册表只允许一次。生产只启动一次看似没问题，
但**测试里每个用例都起一个应用实例**，第二次就 panic。

> 防御：装配代码按"可能被调用多次"写：`sync.Once` + 可替换的原子引用。
> 判断标准是"测试并发/重复构造会不会炸"，不是"生产会不会"。

**⑤ 平台假定与现实不符**

`<a>.click()` 需要元素在文档树里（Safari）、clipboard 需要安全上下文、localStorage
可能抛异常、locale 决定数字格式。这些都不在语言规范里，只在真实设备上暴露。

> 防御：凡是"浏览器/操作系统提供的能力"，都当作**可能不可用**来写，并且给出降级路径。
> 内网 HTTP 部署尤其要注意：安全上下文相关的 API 全部失效。

---

> 这一节是**实现层**的错误形状。结构层与边界上的教训（公用能力为何没被复用、同一事实
> 为何会有两个来源、复用的正确粒度、分层与拆文件的区别）见
> [architecture.md §13](architecture.md#13-设计与架构的教训)。

**⑥ 装配代码没有经过装配入口的测试**

`logger.New` 长期 0% 覆盖——字段测试都是手工拼 `zap` core，`New` 里漏装
`resourceFields` 测试照样绿，线上日志缺字段。这条已写进 [测试要求](#81-单元测试要求二八原则)，
这里只作为提醒：**只测零件不测装配，等于没测装配**。

---


### 11.1 GORM `serializer:json` 切片字段更新规范

带 `gorm:"serializer:json;type:text"` 的切片/结构体字段（如 `model.MembershipLevel.Benefits`、
`model.NewsArticle.Tags`、`model.FlowDefinition.Nodes`）必须走 **struct + Select/Updates** 路径更新：

```go
// 正确：GORM 对 struct 字段走 Serializer，零值/空切片也能正确写回
if err := db.Model(&lv).Select("Benefits").Updates(&lv).Error; err != nil {
    return err
}

// 错误：Update 单列绕过 Serializer，把 []Benefit 直接交给驱动，
// 运行时报 sql: converting argument $1 type: unsupported type model.Benefit, a struct
// db.Model(&lv).Update("benefits", lv.Benefits)
```

需要只更新若干列时，用 `Select("列名", ...)` 列出字段；不要用 `map[string]any` 传切片。
`Updates(map)` 还会忽略零值/空切片，需要清空时显式传 JSON 字符串 `[]`。


## 12. 轻量物理机微服务模式：能力缺口与优化路线

目标场景（不引入 K8s / 容器编排）：

- 物理机或虚拟机上直接跑二进制，systemd 托管；规模小时一台机器即可。
- 入口是一台独立网关进程（`-mode gateway`），把请求转发到后台的 `mono` / `service` 进程。
- 扩容只在新增机器上起同版本进程，注册进服务目录后由网关分流。
- 灰度 / 升级是"摘一台实例的流 → 换二进制重启 → 拉起接回流量 → 再摘另一台"；
  有需要时按版本权重先放一部分流量。

已具备的底座（不需要重做）：`internal/micro` 反向代理与重试/熔断、
`registry` 实例注册/心跳/主动探测/摘流、`route` 动态路由与版本权重、
`govconfig`、`configcenter`、`gov` 快照订阅与本地快照降级、
`-mode gateway` 不连 DB、`api` 级优雅停机（`draining` + `drain_delay`）、
`cluster` 节点心跳与重启/重载指令。

**原则：简单易用优先。** 目标是"装好就能用、默认就合理"，不新增需要用户理解的
概念和配置项；能靠默认值/自动推导解决的，不暴露开关。一个优化若需要用户额外配置
才能生效，或把系统做得更复杂，宁可先不做。下面的缺口表仅作盘点，不代表都要实现。

### 12.1 缺口清单

| # | 优先级 | 缺口 | 现状 / 证据 | 影响 | 方向 |
| --- | --- | --- | --- | --- | --- |
| G1 | P0 | 网关形态不做配置文件热更新 | `boot.startConfigWatch` 在 `buildEngine` 之后，网关在 `openDatabase` 返回 `errGatewayOnly` 提前结束，`config.Watch` 不启动 | 改 `micro.routes` / `micro.registry.endpoints` / 超时重试必须重启网关；文档未说明 | 网关也接入 `config.Watch`，或明确"网关只走治理快照，静态配置改完重启"并写清降级路径 |
| G2 | P0 | 治理面发行版不含 `cluster` 模块 | `tenon-gov` 模块集为 Base + `registry` / `route` / `configcenter`，去掉了 `routemanage`，也没有 `cluster` | 用独立控制台时看不到节点列表，不能批量重启/重载配置；物理机多节点运维回到手工 | 把 `cluster` 加进 gov 产品清单（依赖 `configcenter`，已满足），补页面与测试 |
| G3 | P0 | 实例权重/版本不可在控制台调整 | 实例 `weight` 由进程上报固定 100（`pkg/gov/client.go`）；`registry` 只有改 status 的接口；版本来自 `app.version` 配置 | 想按比例灰度只能改 route 的 `splits` 且先手工给实例配不同 `app.version`；无法在控制台把某台权重压低 | 实例更新接口支持 `weight`（可选 `version`），控制台可编辑；或补文档化的"改配置重启 + splits 灰度" SOP |
| G4 | P0 | 多机依赖共享数据库，扩机没有检查与清单 | 实例表、节点心跳、配置覆盖都在同一个 DB；SQLite 不支持多实例写入；`docs/deploy.md` 只有一句提示 | 新增机器若只打通 HTTP 没打通数据库，注册/配置同步/集群节点都会异常；SQLite 下多机启动无显式拒绝 | 扩机 checklist（DB 切 MySQL/PG、端口、目录、时区、JWT/内部令牌一致）；多实例 + SQLite 时启动期显式告警或拒绝 |
| G5 | P1 | 入口高可用没有内置方案 | 网关可多副本并自注册到服务目录，但客户端到网关这一段没有 VIP / DNS 轮询 / keepalived 方案与配置样例 | 网关进程所在机器重启时入口有窗口；物理机上无现成 LB 时容易只起一个网关变成单点 | 文档给出双网关方案（keepalived + VIP 或 DNS 轮询）与验证步骤；网关自身 readiness 已有，可直接对接 |
| G6 | P1 | 入口 HTTP 能力受限 | `route` 匹配只有前缀 / 方法 / Header / Query，没有 Host；网关只有 `server.port` 单监听；单端口 TLS 已有（`server.tls_cert` / `tls_key`），但没有多证书 / SNI / 多端口 / 四层 | 多个域名共用一个网关端口时无法按域名分流；非 HTTP 服务不能走网关 | 初期用路径前缀区分业务；需要域名/证书时给 `route` 补 Host 匹配与证书管理，或明确"域名/TLS 由前置 Nginx/硬件 LB 终结" |
| G7 | P1 | 静态模式后端没有主动健康检查 | 静态 `discovery.Static` 只有网关侧失败冷却；主动探测只在控制面 `registry` 按服务配置 `check_type/path` 执行 | 后端实例挂掉后要等请求失败冷却/心跳超时才摘除，期间仍有少量 502 | 服务自动建服务默认给 HTTP `/healthz` 策略，或把配置主动探针步骤写进扩机/上线清单；网关静态目标也考虑定期探活 |
| G8 | P1 | 跨版本滚动升级的迁移兼容约束未成文 | 新版本启动会自动执行版本化迁移，旧实例在灰度期间仍在跑；没有 expand-contract 约束与检查 | 一次改列名/删列的迁移可能让未升级的旧实例立刻报错 | 在开发规范/发布流程明确：滚动升级只做向后兼容迁移（先加列/双写，下一版本再删）；迁移评审列为发布检查项 |
| G9 | P1 | 升级流程纯手工、无编排与记录 | 控制台能摘单个实例的流，但没有"逐台滚动重启/升级"动作；route 的发布记录只记路由快照，不含应用版本与升级批次 | 机器多了容易漏步、顺序错；出问题看不出"哪台升过、哪台还是旧版"（实例 version 可看但不能批量跟进） | 短期写清手动 SOP（摘流→确认→换包→重启→确认）；中期提供按服务滚动重启的批次动作，并把实例版本/权重纳入控制台 |
| G10 | P2 | 可观测性只有输出，没有自带存储与告警 | Prometheus 指标、结构化日志都有输出；缺指标抓取配置、告警规则、日志聚合，`monitor` 页只是运行时概览 | 简单部署若不接外部系统，就看不到请求成功率/延迟趋势与异常告警 | 先给一份最小 Prometheus + 日志采集的 compose/说明；暂不内置 TSDB |
| G11 | P2 | 没有四层转发与独立监听器模型 | `internal/micro` 只做 HTTP 反向代理，单进程单端口 | 数据库、Redis、非 HTTP 服务不能纳入网关；SLB 形态的多端口/后端组无法表达 | 需要时在数据面加 listener manager 与 L4 转发，控制面补监听器/后端组模型 |
| G12 | P2 | 纯网关产物无法裁剪 | 所有发行版都编译了 bootstrap、全部模块与前端产物；`-mode gateway` 只是启动分支 | 每台网关机要放完整几十 MB 二进制，升级包偏大；不影响运行内存（网关不加载 DB/模块） | 单独建一个 `cmd` 网关入口只装配 bootstrap 的网关分支，产品清单维持现状 |
| G13 | P2 | 控制面单点与备份约定 | `tenon-gov` 默认单实例 + SQLite；有 `backup` CLI 与任务，但缺多机部署的备份/恢复演练文档 | 控制面磁盘故障会丢失服务/路由/发布配置（数据面已有本地快照可继续转发） | 写备份与恢复演练步骤；需要控制面高可用时再评估多实例 + 外部 DB |

### 12.2 后续只做这些（不增加配置）

以下六项已于 2026-12-15 落地：只保留"零额外配置、装完即生效"的几项：

1. **G2（已做）**：`cluster` 并入 `tenon-gov` 发行版，控制台自然带出节点列表与重启/重载，无需配置。
2. **G4（已做）**：扩机清单写进 `docs/deploy.md`；检测到多实例 + SQLite 时启动直接提示/拒绝，避免静默异常。
3. **G7（已做）**：控制面为自动建档的服务内置默认 HTTP `/healthz` 探活，无需逐个配 `check_type`；特殊需求再改。
4. **G1（已做）**：网关配置文件变更自动生效（复用 `config.Watch`），静态规则改完不用重启。
5. **G9（已做）**：写一页手动升级 SOP（控制台摘流 → 换包重启 → 确认恢复 → 摘下一台），不做编排界面。
6. **G8（已做）**：在发布流程里补一句约束——滚动升级期间迁移必须向后兼容（先加后删）。

其余不做的理由：G3（实例权重/版本编辑，灰度升级只需摘流换包，不需要调权重）、
G5（入口 HA 交给外部 keepalived/DNS，不在应用里造）、G6（域名/TLS 由前置 Nginx 或硬件 LB 终结）、
G10/G11/G12/G13（非当前场景痛点，遇到再说）。目标是"一台机器能跑，加一台机器能扩，
摘一台能升级"，不是缩水版 K8s。

