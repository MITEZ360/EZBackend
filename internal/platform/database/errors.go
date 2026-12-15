package database

import (
	"errors"

	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/pkg/errs"
)

// WrapErr 把仓储层错误归一化成对外错误。
//
// 三处（动态路由、服务注册、治理面配置中心）原先各写一份完全相同的实现：
// 已是 *errs.Error 的原样返回，ErrRecordNotFound 转 404，其余用调用方给的
// 文案包成 500 并保留原因。仓储错误到 HTTP 语义的映射属于数据库层的知识，
// 放在这里，业务层只调用。
func WrapErr(err error, msg string) error {
	var e *errs.Error
	if errors.As(err, &e) {
		return e
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errs.NotFound("记录不存在")
	}
	return errs.Internal(msg).WithCause(err)
}
