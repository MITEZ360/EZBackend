package authn

// 本文件放「登录签发」的跨模块传输结构。
//
// 为什么在 platform 而不是 auth 模块：第三方登录（cnauth）需要复用 auth 的
// SignIn 并把令牌交给 HTTP 层写 Cookie，两边都要引用这些类型。类型留在
// auth 包内，cnauth 就必须 import auth，模块边界随之消失。下沉到 platform
// 后两边各取所需，auth 仍以类型别名导出，对外 API 不变。

// ClientMeta 客户端环境信息，登录日志与在线会话使用。
type ClientMeta struct {
	IP      string
	UA      string
	Browser string
	OS      string
}

// UserInfo 登录用户视图。字段与 JSON 结构即前端登录态，改动需前后端同步。
type UserInfo struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	RealName string `json:"realName,omitempty"`
	Avatar   string `json:"avatar,omitempty"`
	Email    string `json:"email,omitempty"`
	Phone    string `json:"phone,omitempty"`
	DeptID   string `json:"deptId,omitempty"`
	DeptName string `json:"deptName,omitempty"`
	IsSuper  bool   `json:"isSuper"`
	Locale   string `json:"locale,omitempty"`
	Timezone string `json:"timezone,omitempty"`
	// Theme 外观偏好 JSON 文本，前端登录后据此对齐主题（跨设备一致）。
	// 不下发 omitempty：空串本身有意义——表示「没自定义过、跟随系统默认」，
	// 前端据此清掉本机缓存；字段缺席则无法与「老版本没这个字段」区分。
	Theme       string `json:"theme"`
	TOTPEnabled bool   `json:"totpEnabled"`
	// PasswordReset 为真时前端必须跳强制改密页；后端的闸门在
	// middleware.RequirePasswordChanged，前端只负责体验，不负责安全。
	PasswordReset bool `json:"passwordReset"`
	// RecoveryCodesLeft 剩余可用恢复码数量，仅在个人中心返回。
	RecoveryCodesLeft int      `json:"recoveryCodesLeft,omitempty"`
	Roles             []string `json:"roles"`
	Perms             []string `json:"perms"`
	LastLoginAt       string   `json:"lastLoginAt,omitempty"`
	// SessionID 当前请求所属会话，前端据此标记"当前会话"。
	SessionID string `json:"sessionId,omitempty"`
}

// TokenPair 令牌对。
type TokenPair struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	TokenType    string `json:"tokenType"`
	ExpiresIn    int64  `json:"expiresIn"`
}
