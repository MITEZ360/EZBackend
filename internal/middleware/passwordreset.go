package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/pkg/response"
)

// passwordResetAllowed 是「必须先改密」状态下仍然放行的接口。
//
// 用完整路由模板（method + fullPath）精确匹配，不做前缀判断：前缀会让
// 之后新增的 /api/v1/auth/password-policy 之类接口被顺手放行，而这个闸门
// 一旦漏一次，初始口令就能拿去做别的事。
//
// 四条各有理由：
//   - PUT  /auth/password    改密本身，不放行就永远出不去
//   - POST /auth/logout      改完密码要能退出
//   - GET  /auth/profile     前端要读自己的身份与菜单才能渲染改密页
//   - POST /auth/refresh     访问令牌过期后拿到新令牌，否则页面卡在 401
var passwordResetAllowed = map[string]struct{}{
	"PUT /api/v1/auth/password": {},
	"POST /api/v1/auth/logout":  {},
	"GET /api/v1/auth/profile":  {},
	"POST /api/v1/auth/refresh": {},
}

// RequirePasswordChanged 拦截「口令由别人设定」的会话。
//
// 闸门放在 auth 之后、audit 之前：被拦下的请求不是业务操作，不该进操作日志。
// 判定只看令牌里的标记，不查库——标记在签发时已按用户当前状态写入，而改密
// 会吊销全部会话，所以不存在「标记过期但令牌仍有效」的窗口。
func RequirePasswordChanged() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := Identity(c)
		if id == nil || id.IsService() || !id.PasswordReset {
			c.Next()
			return
		}
		key := c.Request.Method + " " + c.FullPath()
		if _, ok := passwordResetAllowed[key]; ok {
			c.Next()
			return
		}
		c.Header("X-Password-Reset-Required", "true")
		response.FailMsg(c, http.StatusForbidden, 40310, "首次登录需先修改初始密码")
		c.Abort()
	}
}
