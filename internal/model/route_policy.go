package model

// RoutePolicy 是后台对某条接口鉴权方式的覆盖。
//
// 只存"与代码声明不同"的部分：表里没有这一行，就完全按代码里的
// routekit.Perm/Self/Anon 执行。因此这张表丢失、清空或被裁掉模块时，
// 最坏结果是回到默认策略，而不是回到"全部放开"。
//
// 代码里用 Locked 声明的接口（登录入口、凭据维护、授权管理）不会出现在
// 这张表里：写保护在服务层，读取时还会再过滤一次，双保险。
type RoutePolicy struct {
	Base
	// Method 与 Path 一起定位一条路由，Path 是带前缀的完整路径。
	Method string `gorm:"size:10;uniqueIndex:uk_route_policy;not null" json:"method"`
	Path   string `gorm:"size:255;uniqueIndex:uk_route_policy;not null" json:"path"`
	// Kind 覆盖后的鉴权方式：public / self / perm / api_key。
	Kind string `gorm:"size:16;not null" json:"kind"`
	// Perm 覆盖后的权限点；为空表示沿用代码声明里的权限点。
	Perm string `gorm:"size:96" json:"perm"`
	// Reason 覆盖为公开访问时的理由，供审计与页面展示。
	Reason string `gorm:"size:255" json:"reason"`
	// Status 停用后该覆盖不生效（回到代码默认），用于临时回滚。
	Status int8 `gorm:"index;default:1" json:"status"`
	// Remark 记录这次调整的动机，排查时比时间戳有用。
	Remark   string `gorm:"size:255" json:"remark"`
	Operator string `gorm:"size:64" json:"operator"`
}

// TableName 指定表名。
func (RoutePolicy) TableName() string { return "sys_route_policy" }
