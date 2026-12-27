package migrate

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/MITEZ360/tenon/internal/model"
)

type definition struct {
	Version int64
	Name    string
	Up      func(ctx context.Context, db *gorm.DB) error
	Down    func(ctx context.Context, db *gorm.DB) error
}

// definitions 是全部迁移版本，按版本号升序，只允许在末尾追加。
//
// 追加新版本的示例（改列 / 回填 / 建表都写在 Go 里，方言交给 GORM）：
//
//	{Version: 4, Name: "add_user_timezone", Up: func(ctx, db) error {
//	    return db.WithContext(ctx).Migrator().AddColumn(&model.User{}, "Timezone")
//	}, Down: func(ctx, db) error {
//	    return db.WithContext(ctx).Migrator().DropColumn(&model.User{}, "Timezone")
//	}},
//
// 已发布的版本不要修改内容：版本表记录了已应用状态，改动不会重新执行，
// 反而会让新库与老库结构不一致。需要修正时一律追加新版本。
func (r *Runner) definitions() []definition {
	models := r.models
	return []definition{
		{
			Version: 1,
			Name:    "baseline",
			// baseline 等价于历史上的 AutoMigrate：把全量模型同步到最新结构。
			// 已有库重复执行是幂等的，因此从旧版升级时会直接记录版本而不改结构。
			Up: func(ctx context.Context, db *gorm.DB) error {
				return db.WithContext(ctx).AutoMigrate(models...)
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				// 倒序删除以避开外键顺序；生产环境请勿回滚 baseline。
				for i := len(models) - 1; i >= 0; i-- {
					if err := db.WithContext(ctx).Migrator().DropTable(models[i]); err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			Version: 2,
			Name:    "oauth_bindings",
			Up: func(ctx context.Context, db *gorm.DB) error {
				return db.WithContext(ctx).AutoMigrate(&model.UserOAuthBinding{})
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				return db.WithContext(ctx).Migrator().DropTable(&model.UserOAuthBinding{})
			},
		},
		{
			Version: 3,
			Name:    "backfill_user_nickname",
			// 数据回填示例：把历史用户里空昵称补成账号名，避免前端显示空白。
			// 这类「改数据不改结构」的变更是 AutoMigrate 无法表达的。
			Up: func(ctx context.Context, db *gorm.DB) error {
				return db.WithContext(ctx).Model(&model.User{}).
					Where("nickname IS NULL OR nickname = ''").
					Update("nickname", gorm.Expr("username")).Error
			},
			// 回填不可逆（无法区分哪些昵称是回填产生的），回滚只撤销版本记录。
			Down: func(context.Context, *gorm.DB) error { return nil },
		},
		{
			Version: 4,
			Name:    "fix_oauth_binding_unique_indexes",
			// v2 建表时把 user_id 也放进了 uk_oauth_subject，导致同一个
			// (provider, subject) 可以绑定到多个本地用户，与 resolveUser 按该组合
			// 查绑定的逻辑不一致。这里清理历史脏数据并重建为两个唯一约束。
			Up: func(ctx context.Context, db *gorm.DB) error {
				tx := db.WithContext(ctx)
				m := tx.Migrator()
				if !m.HasTable(&model.UserOAuthBinding{}) {
					return nil
				}
				// 物理清理解绑残留的软删除行，它们仍会占用唯一键
				if err := tx.Unscoped().Where("deleted_at IS NOT NULL").
					Delete(&model.UserOAuthBinding{}).Error; err != nil {
					return err
				}
				// 同一外部账号只保留最早一条绑定；派生表写法兼容 MySQL 的
				// "can't specify target table for update in FROM clause" 限制
				if err := tx.Exec(`DELETE FROM sys_user_oauth_binding WHERE id NOT IN (
					SELECT keep_id FROM (
						SELECT MIN(id) AS keep_id FROM sys_user_oauth_binding
						GROUP BY provider, subject
					) t
				)`).Error; err != nil {
					return err
				}
				// 删掉三列旧索引，AutoMigrate 才不会按同名跳过重建
				if m.HasIndex(&model.UserOAuthBinding{}, "uk_oauth_subject") {
					if err := m.DropIndex(&model.UserOAuthBinding{}, "uk_oauth_subject"); err != nil {
						return err
					}
				}
				return tx.AutoMigrate(&model.UserOAuthBinding{})
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				tx := db.WithContext(ctx)
				m := tx.Migrator()
				if !m.HasTable(&model.UserOAuthBinding{}) {
					return nil
				}
				for _, name := range []string{"uk_oauth_subject", "uk_oauth_user_provider"} {
					if m.HasIndex(&model.UserOAuthBinding{}, name) {
						if err := m.DropIndex(&model.UserOAuthBinding{}, name); err != nil {
							return err
						}
					}
				}
				return tx.Exec("CREATE UNIQUE INDEX uk_oauth_subject ON " +
					"sys_user_oauth_binding (user_id, provider, subject)").Error
			},
		},
		{
			Version: 5,
			Name:    "add_user_locale_timezone",
			// 用户级展示偏好：老用户回填为系统默认，新用户由 DDL 默认值补齐。
			// 两列都允许空字符串表示"跟随系统"，因此回填用默认值而非强制覆盖。
			Up: func(ctx context.Context, db *gorm.DB) error {
				tx := db.WithContext(ctx)
				m := tx.Migrator()
				if !m.HasTable(&model.User{}) {
					return nil
				}
				if err := tx.AutoMigrate(&model.User{}); err != nil {
					return err
				}
				if err := tx.Model(&model.User{}).
					Where("locale IS NULL OR locale = ''").
					Update("locale", "zh-CN").Error; err != nil {
					return err
				}
				return tx.Model(&model.User{}).
					Where("timezone IS NULL OR timezone = ''").
					Update("timezone", "Asia/Shanghai").Error
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				tx := db.WithContext(ctx)
				m := tx.Migrator()
				for _, col := range []string{"Locale", "Timezone"} {
					if m.HasColumn(&model.User{}, col) {
						if err := m.DropColumn(&model.User{}, col); err != nil {
							return err
						}
					}
				}
				return nil
			},
		},
		{
			// v6/v7 曾预留给国内能力但未在 main 发布，故 v8 直接接在 v5 之后；
			// 那部分能力现在以 v9 追加，已升级的库不会漏跑。
			Version: 8,
			Name:    "runtime_config_and_cluster",
			// 配置中心与集群协同：运行时配置覆盖、节点心跳、运维指令及其明细。
			// 四张表都只由本程序写入，AutoMigrate 足以覆盖建表与后续加列。
			Up: func(ctx context.Context, db *gorm.DB) error {
				return db.WithContext(ctx).AutoMigrate(
					&model.RuntimeConfig{}, &model.ClusterNode{},
					&model.ClusterCommand{}, &model.ClusterCommandTarget{})
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				return db.WithContext(ctx).Migrator().DropTable(
					&model.ClusterCommandTarget{}, &model.ClusterCommand{},
					&model.ClusterNode{}, &model.RuntimeConfig{})
			},
		},
		{
			Version: 9,
			Name:    "membership_price_col",
			// 会员等级增加充值售价列（单位：分）。
			// 只给"已存在的"会员表补列，不建表：会员表由 membership 模块的
			// Spec.Models 在装配时创建，不含该模块的发行版（如 Base）不该因为
			// 一条历史迁移就多出一张永远为空的 sys_membership_level。
			// 全新库走不到补列分支：模块建表时 Price 列已经在模型里。
			Up: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if !m.HasTable(&model.MembershipLevel{}) {
					return nil
				}
				return db.WithContext(ctx).AutoMigrate(&model.MembershipLevel{})
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if m.HasColumn(&model.MembershipLevel{}, "Price") {
					return m.DropColumn(&model.MembershipLevel{}, "Price")
				}
				return nil
			},
		},
		{
			Version: 10,
			Name:    "workflow_tables",
			// 流程引擎五张表：模板、实例、任务、轨迹、委托。
			// 与 v9 同理，只为已存在的 flow 模块补建；全新库由 Spec.Models 建。
			Up: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if !m.HasTable(&model.Flow{}) {
					return nil
				}
				return db.WithContext(ctx).AutoMigrate(
					&model.Flow{}, &model.FlowInstance{}, &model.FlowTask{},
					&model.FlowRecord{}, &model.FlowDelegate{})
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				return db.WithContext(ctx).Migrator().DropTable(
					&model.FlowDelegate{}, &model.FlowRecord{}, &model.FlowTask{},
					&model.FlowInstance{}, &model.Flow{})
			},
		},
		{
			Version: 11,
			Name:    "flow_timeout_cron",
			// v10 时期 flow.timeout 的默认 cron 写成了 6 段（0 */5 * * * *），
			// 调度器走 cron.ParseStandard 只认 5 段，注册直接失败、任务静默不跑。
			// 只改仍是旧默认值的记录：管理员自己调过的 cron 不覆盖。
			Up: func(ctx context.Context, db *gorm.DB) error {
				if !db.WithContext(ctx).Migrator().HasTable(&model.Job{}) {
					return nil
				}
				return db.WithContext(ctx).Model(&model.Job{}).
					Where("handler = ? AND cron = ?", "flow.timeout", "0 */5 * * * *").
					Update("cron", "*/5 * * * *").Error
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				if !db.WithContext(ctx).Migrator().HasTable(&model.Job{}) {
					return nil
				}
				return db.WithContext(ctx).Model(&model.Job{}).
					Where("handler = ? AND cron = ?", "flow.timeout", "*/5 * * * *").
					Update("cron", "0 */5 * * * *").Error
			},
		},
		{
			Version: 12,
			Name:    "governance_tables",
			// 只在治理模块装进发行版时建表：baseline 已经 AutoMigrate 过一遍
			// 启用模块的 Models，若 gov_service 仍不存在，说明这套发行版没有
			// registry/route/configcenter，凭空建表只会留下空壳。
			Up: func(ctx context.Context, db *gorm.DB) error {
				// 只有当前发行版确实装了治理模块时才建表。
				// 不能拿 gov_service 是否存在做判断：老库升级时 baseline 不会重跑，
				// 那一刻任何 gov_* 表都还不存在，判断会永远为 false。
				installed := false
				for _, m := range models {
					switch m.(type) {
					case *model.GovRevision, *model.GovService, *model.GovRoute, *model.GovConfigNamespace:
						installed = true
					}
				}
				if !installed {
					return nil
				}
				return db.WithContext(ctx).AutoMigrate(
					&model.GovRevision{}, &model.GovService{}, &model.GovInstance{},
					&model.GovRoute{}, &model.GovRelease{},
					&model.GovConfigNamespace{}, &model.GovConfigItem{},
					&model.GovCommand{}, &model.GovCommandTarget{},
				)
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				return db.WithContext(ctx).Migrator().DropTable(
					&model.GovCommandTarget{}, &model.GovCommand{}, &model.GovConfigItem{},
					&model.GovConfigNamespace{}, &model.GovRelease{}, &model.GovRoute{},
					&model.GovInstance{}, &model.GovService{}, &model.GovRevision{},
				)
			},
		},
		{
			Version: 13,
			Name:    "governance_seed",
			// ① 保证全局版本分配器有且只有一行；
			// ② 把老集群节点搬进统一实例表（service_id=tenon-core），
			//    搬迁只做一次，后来的心跳由 registry/cluster 各自维护。
			Up: func(ctx context.Context, db *gorm.DB) error {
				if !db.WithContext(ctx).Migrator().HasTable(&model.GovRevision{}) {
					return nil
				}
				db = db.WithContext(ctx)
				var count int64
				if err := db.Model(&model.GovRevision{}).Where("id = 1").Count(&count).Error; err != nil {
					return err
				}
				if count == 0 {
					if err := db.Create(&model.GovRevision{ID: 1, GlobalRev: 0}).Error; err != nil {
						return err
					}
				}
				if !db.Migrator().HasTable(&model.ClusterNode{}) {
					return nil
				}
				var nodes []model.ClusterNode
				if err := db.Find(&nodes).Error; err != nil {
					return err
				}
				now := time.Now()
				for _, n := range nodes {
					if n.Host == "" || n.Port == 0 {
						continue
					}
					inst := model.GovInstance{
						ServiceID:     "tenon-core",
						InstanceID:    n.ID,
						Name:          n.Name,
						Host:          n.Host,
						Port:          n.Port,
						Version:       n.Version,
						Weight:        100,
						Status:        n.Status,
						ConfigVersion: n.ConfigVersion,
						LastSeen:      n.LastSeen,
						StartedAt:     n.StartedAt,
					}
					if inst.LastSeen.IsZero() {
						inst.LastSeen = now
					}
					// 唯一索引 (service_id, instance_id)：重复搬迁直接跳过。
					if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&inst).Error; err != nil {
						return err
					}
				}
				return nil
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				// 未装配治理模块时 v12 不会建表，撤销也要先确认表存在，
				// 否则"回滚到某个版本再升回来"的测试/运维动作会直接失败。
				if !db.WithContext(ctx).Migrator().HasTable(&model.GovRevision{}) {
					return nil
				}
				return db.WithContext(ctx).Where("id = 1").Delete(&model.GovRevision{}).Error
			},
		},
		{
			Version: 14,
			Name:    "governance_revision",
			// v12 早期的判断依赖 gov_service 是否已存在，老库升级那一刻它必然不存在，
			// 版本分配器就被漏掉了。这里幂等补建治理面的公共表（含指令记录），
			// 不碰任何业务数据。
			Up: func(ctx context.Context, db *gorm.DB) error {
				if !db.WithContext(ctx).Migrator().HasTable(&model.GovService{}) {
					return nil
				}
				if err := db.WithContext(ctx).AutoMigrate(
					&model.GovRevision{}, &model.GovCommand{}, &model.GovCommandTarget{},
				); err != nil {
					return err
				}
				var count int64
				if err := db.WithContext(ctx).Model(&model.GovRevision{}).Where("id = 1").Count(&count).Error; err != nil {
					return err
				}
				if count == 0 {
					return db.WithContext(ctx).Create(&model.GovRevision{ID: 1, GlobalRev: 0}).Error
				}
				return nil
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				if !db.WithContext(ctx).Migrator().HasTable(&model.GovCommand{}) {
					return nil
				}
				return db.WithContext(ctx).Migrator().DropTable(&model.GovCommandTarget{}, &model.GovCommand{})
			},
		},
		{
			Version: 15,
			Name:    "news_content_format",
			// 资讯正文原来只有一种形态：纯文本。现在要同时承接 markdown
			// 与富文本 HTML，加一列标记。存量数据全部是纯文本，
			// 列默认值就是 plain，不需要回填。
			// 只在当前发行版装了资讯模块、且表已存在时执行：
			// 没有 news 的发行版凭空建一张空表只会留下垃圾。
			Up: func(ctx context.Context, db *gorm.DB) error {
				if !db.WithContext(ctx).Migrator().HasTable(&model.NewsArticle{}) {
					return nil
				}
				return db.WithContext(ctx).AutoMigrate(&model.NewsArticle{})
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if !m.HasTable(&model.NewsArticle{}) ||
					!m.HasColumn(&model.NewsArticle{}, "ContentFormat") {
					return nil
				}
				return m.DropColumn(&model.NewsArticle{}, "ContentFormat")
			},
		},
		{
			Version: 16,
			Name:    "gov_route_splits",
			// 路由增加按版本分流的权重表，用于灰度放量与蓝绿切换。
			// 存量规则只可能有单值 version，Splits 为空即走旧语义，
			// 不需要回填；只在装了治理模块、表已存在时执行。
			Up: func(ctx context.Context, db *gorm.DB) error {
				if !db.WithContext(ctx).Migrator().HasTable(&model.GovRoute{}) {
					return nil
				}
				return db.WithContext(ctx).AutoMigrate(&model.GovRoute{})
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if !m.HasTable(&model.GovRoute{}) || !m.HasColumn(&model.GovRoute{}, "Splits") {
					return nil
				}
				return m.DropColumn(&model.GovRoute{}, "Splits")
			},
		},
		{
			Version: 17,
			Name:    "sys_environment",
			// 环境清单：页头据此列出可跳转的其他环境，并按 app.env 认出本环境。
			// 这里只建表、不写数据——初始记录由模块装配时按 app.env 补，
			// 迁移脚本不该依赖某个具体部署的环境标识。
			Up: func(ctx context.Context, db *gorm.DB) error {
				return db.WithContext(ctx).AutoMigrate(&model.SysEnvironment{})
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				return db.WithContext(ctx).Migrator().DropTable(&model.SysEnvironment{})
			},
		},
		{
			Version: 18,
			Name:    "sys_environment_source",
			// 环境条目标注地址来源：auto（启动时探测本机 IP）与 ui（页面填的）。
			// 老库补列并回填 ui——存量记录都是管理员手工录的，语义不变。
			Up: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if !m.HasTable(&model.SysEnvironment{}) {
					return nil
				}
				if !m.HasColumn(&model.SysEnvironment{}, "Source") {
					if err := m.AddColumn(&model.SysEnvironment{}, "Source"); err != nil {
						return err
					}
				}
				return db.WithContext(ctx).Model(&model.SysEnvironment{}).
					Where("source IS NULL OR source = ''").
					Update("source", model.EnvSourceUI).Error
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if !m.HasTable(&model.SysEnvironment{}) ||
					!m.HasColumn(&model.SysEnvironment{}, "Source") {
					return nil
				}
				return m.DropColumn(&model.SysEnvironment{}, "Source")
			},
		},
		{
			Version: 19,
			Name:    "sys_route_policy",
			// 接口鉴权方式的后台覆盖表。空表即"全部按代码默认"，因此
			// 建表失败应该阻断启动，而不是静默跳过——否则管理员改的档位会
			// 在下次重启后无声失效。
			Up: func(ctx context.Context, db *gorm.DB) error {
				return db.WithContext(ctx).AutoMigrate(&model.RoutePolicy{})
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				return db.WithContext(ctx).Migrator().DropTable(&model.RoutePolicy{})
			},
		},
		{
			Version: 20,
			Name:    "user_theme",
			// 外观偏好（主题色、侧栏/顶栏风格、圆角、深色模式）以 JSON 文本
			// 存在用户表上，跨设备登录时保持一致。存量用户留空，前端回落到
			// 本机缓存与出厂配色，不需要回填。
			Up: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if !m.HasTable(&model.User{}) || m.HasColumn(&model.User{}, "Theme") {
					return nil
				}
				return m.AddColumn(&model.User{}, "Theme")
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if !m.HasTable(&model.User{}) || !m.HasColumn(&model.User{}, "Theme") {
					return nil
				}
				return m.DropColumn(&model.User{}, "Theme")
			},
		},
		{
			Version: 21,
			Name:    "user_password_reset",
			// 「必须先改密」标记。存量用户默认 false：他们能登录说明口令是自己
			// 一直用的，没有理由强制改。新置位只发生在管理员重置、管理员建号、
			// prod 一次性初始口令三条路径上。
			Up: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if !m.HasTable(&model.User{}) || m.HasColumn(&model.User{}, "PasswordReset") {
					return nil
				}
				return m.AddColumn(&model.User{}, "PasswordReset")
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if !m.HasTable(&model.User{}) || !m.HasColumn(&model.User{}, "PasswordReset") {
					return nil
				}
				return m.DropColumn(&model.User{}, "PasswordReset")
			},
		},
		{
			Version: 22,
			Name:    "config_env_overrides",
			// 配置中心支持按环境覆盖：配置项加 env 列（空 = 所有环境共享的基础层），
			// 唯一索引从 (namespace,key) 改为 (namespace,env,key)，同键才能在不同环境
			// 各存一份。命名空间上的 env 原来只是展示标签，环境维度改由配置项承载，
			// 删除该列与索引避免两处表达同一概念。
			//
			// 删列走原生 ALTER TABLE DROP COLUMN 而不是 GORM 的 DropColumn：SQLite 驱动
			// 的 DropColumn 靠重建表实现且不恢复索引，会把表上其它索引一起弄丢。
			Up: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if !m.HasTable(&model.GovConfigItem{}) {
					return nil
				}
				if !m.HasColumn(&model.GovConfigItem{}, "env") {
					if err := m.AddColumn(&model.GovConfigItem{}, "Env"); err != nil {
						return err
					}
				}
				if m.HasIndex(&model.GovConfigItem{}, "uk_gov_config") {
					if err := m.DropIndex(&model.GovConfigItem{}, "uk_gov_config"); err != nil {
						return err
					}
				}
				if !m.HasIndex(&model.GovConfigItem{}, "uk_gov_config_env") {
					if err := m.CreateIndex(&model.GovConfigItem{}, "uk_gov_config_env"); err != nil {
						return err
					}
				}
				if !m.HasTable(&model.GovConfigNamespace{}) {
					return nil
				}
				if m.HasIndex(&model.GovConfigNamespace{}, "idx_gov_config_namespace_env") {
					if err := m.DropIndex(&model.GovConfigNamespace{}, "idx_gov_config_namespace_env"); err != nil {
						return err
					}
				}
				if m.HasColumn(&model.GovConfigNamespace{}, "env") {
					if err := db.WithContext(ctx).Exec("ALTER TABLE gov_config_namespace DROP COLUMN env").Error; err != nil {
						return err
					}
				}
				return nil
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if !m.HasTable(&model.GovConfigItem{}) {
					return nil
				}
				if m.HasIndex(&model.GovConfigItem{}, "uk_gov_config_env") {
					if err := m.DropIndex(&model.GovConfigItem{}, "uk_gov_config_env"); err != nil {
						return err
					}
				}
				if !m.HasIndex(&model.GovConfigItem{}, "uk_gov_config") {
					if err := db.WithContext(ctx).Exec("CREATE UNIQUE INDEX uk_gov_config ON gov_config_item(namespace, key)").Error; err != nil {
						return err
					}
				}
				if m.HasColumn(&model.GovConfigItem{}, "env") {
					if err := db.WithContext(ctx).Exec("ALTER TABLE gov_config_item DROP COLUMN env").Error; err != nil {
						return err
					}
				}
				if !m.HasTable(&model.GovConfigNamespace{}) || m.HasColumn(&model.GovConfigNamespace{}, "env") {
					return nil
				}
				if err := db.WithContext(ctx).Exec("ALTER TABLE gov_config_namespace ADD COLUMN env VARCHAR(32)").Error; err != nil {
					return err
				}
				if !m.HasIndex(&model.GovConfigNamespace{}, "idx_gov_config_namespace_env") {
					return db.WithContext(ctx).Exec("CREATE INDEX idx_gov_config_namespace_env ON gov_config_namespace(env)").Error
				}
				return nil
			},
		},

		{
			Version: 23,
			Name:    "news_premium",
			// 资讯高级内容标记：news.premium 开启后，带 premium 的资讯详情
			// 只对拥有 news.premium 会员权益的用户开放。存量数据默认 false，
			// 升级后行为不变。
			Up: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if !m.HasTable(&model.NewsArticle{}) || m.HasColumn(&model.NewsArticle{}, "Premium") {
					return nil
				}
				return m.AddColumn(&model.NewsArticle{}, "Premium")
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if !m.HasTable(&model.NewsArticle{}) || !m.HasColumn(&model.NewsArticle{}, "Premium") {
					return nil
				}
				// 与 v22 同一原因：SQLite 驱动的 DropColumn 靠重建表实现且不恢复索引，
				// 直接用原生 DROP COLUMN（SQLite / MySQL / PostgreSQL 均支持）。
				return db.WithContext(ctx).Exec("ALTER TABLE news_article DROP COLUMN premium").Error
			},
		},
		{
			Version: 24,
			Name:    "sys_config_typed_values",
			// 系统参数增加值类型与候选项，前端按类型渲染开关/选择器并校验合法性。
			Up: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if !m.HasTable(&model.SysConfig{}) {
					return nil
				}
				for _, col := range []string{"Type", "OptionsRaw"} {
					if !m.HasColumn(&model.SysConfig{}, col) {
						if err := m.AddColumn(&model.SysConfig{}, col); err != nil {
							return err
						}
					}
				}
				return db.WithContext(ctx).Model(&model.SysConfig{}).
					Where("value_type IS NULL OR value_type = ''").
					Update("value_type", "string").Error
			},
			Down: func(ctx context.Context, db *gorm.DB) error {
				m := db.WithContext(ctx).Migrator()
				if !m.HasTable(&model.SysConfig{}) {
					return nil
				}
				for _, col := range []string{"value_options", "value_type"} {
					if m.HasColumn(&model.SysConfig{}, col) {
						if err := db.WithContext(ctx).Exec("ALTER TABLE sys_config DROP COLUMN " + col).Error; err != nil {
							return err
						}
					}
				}
				return nil
			},
		},
	}
}
