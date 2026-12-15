package modulekit

// ConfigGroup 声明一个运行参数分组。
//
// 模块自带配置项时用它决定分组标题与页面顺序；没有声明分组的配置项
// 在启动校验时会被拒绝，避免悄悄堆在页面顶部。
type ConfigGroup struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Desc  string `json:"description"`
	// Order 是分组在"运行参数"页面里的排列顺序，小的在前；内置分组用
	// 10 的倍数，模块按需插入。
	Order int `json:"-"`
}

// ConfigItem 声明一个可在管理端在线调整的运行参数项。
//
// 字段与 configcenter 的页面清单一致。键名必须是 config.Config 的点分路径
// （modules.enabled 这类由装配层直接读原始配置的除外），启动时会用反射对账。
// 数据库地址、端口、密钥等自举参数不要声明：管理端改坏了进程起不来。
type ConfigItem struct {
	Key     string   `json:"key"`
	Group   string   `json:"group"`
	Name    string   `json:"name"`
	Desc    string   `json:"description"`
	Type    string   `json:"type"` // string / text / bool / int / float / duration / list / secret
	Unit    string   `json:"unit,omitempty"`
	Options []string `json:"options,omitempty"`
	// Choices 用于 list 类型：候选值及说明，前端渲染成多选面板而不是逗号输入框。
	Choices []Choice `json:"choices,omitempty"`
	Default string   `json:"default"`
	// Module 是归属模块，由 Register 自动填为模块名，声明时留空。
	// 模块没编进当前发行版时整项不展示：没有读取方的配置项，改了不起作用。
	Module string `json:"-"`
	// Hot 为 true 表示保存后立即生效；否则需要重启进程（Restart=true）。
	Hot     bool `json:"hot"`
	Restart bool `json:"restart"`
	Secret  bool `json:"secret"`
	// Min / Max 仅对数值类型生效，指针用于区分"未限制"与"限制为 0"。
	Min *float64 `json:"min,omitempty"`
	Max *float64 `json:"max,omitempty"`
}

// Num 返回数值指针，供 ConfigItem 的 Min/Max 声明使用：字段用指针是为了
// 区分"未限制"与"限制为 0"。
func Num(v float64) *float64 { return &v }

// Choice 是 list 类型配置项的一个候选项。
type Choice struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Desc  string `json:"description,omitempty"`
	// DependsOn 为依赖项，前端勾选时一并选中，与后端解析规则保持一致。
	DependsOn []string `json:"dependsOn,omitempty"`
	// Locked 为常驻项，前端置灰且不可取消。
	Locked bool `json:"locked,omitempty"`
}
