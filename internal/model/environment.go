package model

// SysEnvironment 是环境清单里的一项：本控制台可以跳转到的另一套部署。
//
// 它不是一个"开关"，而是一份**部署拓扑的展示数据**：名称、地址、主题色。
// 真正决定"我是谁"的是配置文件里的 app.env——启动时按它把对应那条记录
// 标成 current，页头据此显示环境名与主题色。"有哪些环境、地址是什么"来自
// 配置里的 app.environments（见 Source=config），"叫什么、什么颜色、排第几"
// 是随时可改的运营数据，留在数据库里。
type SysEnvironment struct {
	Base
	// Name 展示名，如「生产环境」「灰度集群」。为空时回退到 env 的默认名。
	Name string `gorm:"size:64;not null" json:"name"`
	// Env 环境标识，与 app.env 对齐（dev / test / prod，或自定义 staging）。
	// 唯一：同一套环境在清单里只应出现一次，靠它认出"这条就是我"。
	Env string `gorm:"size:32;uniqueIndex;not null" json:"env"`
	// Scheme http / https，留空按 http。
	Scheme string `gorm:"size:8;default:http" json:"scheme"`
	// Host 目标环境的 IP 或域名，不含协议与端口。
	Host string `gorm:"size:128" json:"host"`
	// Port 目标环境端口，0 表示用协议默认端口。
	Port int `json:"port"`
	// Color 主题色 #RRGGBB。为空时不覆盖默认品牌色。
	Color string `gorm:"size:16" json:"color"`
	// Current 是否本环境。由服务端按 app.env 维护，前端只读。
	Current bool `gorm:"default:false;index" json:"current"`
	// Source 记录这条是谁声明的：config（app.environments 里写了）或 ui
	// （管理员在设置页新增的）。配置声明的条目地址以配置为准、不能删除，
	// 名称与配色仍归管理员改——把它显示出来，运维才不会困惑"为什么删不掉"。
	Source string `gorm:"size:16;default:ui;index" json:"source"`
	Sort   int    `gorm:"default:0" json:"sort"`
	Status int8   `gorm:"index" json:"status"`
	Remark string `gorm:"size:255" json:"remark,omitempty"`
}

// TableName 指定表名。
func (SysEnvironment) TableName() string { return "sys_environment" }

// 环境条目的来源。config 表示地址由配置文件声明（重启会对齐、页面不可删），
// ui 表示管理员在设置页建的（完全可改可删）。
const (
	EnvSourceConfig = "config"
	EnvSourceUI     = "ui"
)
