package database

import (
	"errors"
	"fmt"
	"testing"

	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/pkg/errs"
)

// WrapErr 是路由/注册/治理配置三处 handler 共用的错误归一化入口，
// 直接决定对外状态码：业务错误原样透传、查无记录映射为 404、其余兜底 500
// 并保留内部原因。三处实现合并时最容易改坏的就是分支顺序。
func TestWrapErr(t *testing.T) {
	t.Run("已有业务错误原样透传", func(t *testing.T) {
		biz := errs.Conflict("名称已存在")
		got := WrapErr(biz, "不应使用的兜底文案")
		if got != biz {
			t.Fatalf("业务错误应原样返回，实际得到 %v", got)
		}
	})

	t.Run("查无记录映射为 404", func(t *testing.T) {
		got := WrapErr(fmt.Errorf("查用户: %w", gorm.ErrRecordNotFound), "不应使用的兜底文案")
		var e *errs.Error
		if !errors.As(got, &e) {
			t.Fatalf("应返回业务错误，实际 %T", got)
		}
		if e.Status != 404 || e.Code != errs.CodeNotFound {
			t.Fatalf("状态码错误: status=%d code=%d", e.Status, e.Code)
		}
		if e.Message != "记录不存在" {
			t.Fatalf("文案错误: %q", e.Message)
		}
	})

	t.Run("未知错误兜底 500 且保留原因", func(t *testing.T) {
		cause := errors.New("连接被重置")
		got := WrapErr(cause, "更新路由失败")
		var e *errs.Error
		if !errors.As(got, &e) {
			t.Fatalf("应返回业务错误，实际 %T", got)
		}
		if e.Status != 500 || e.Code != errs.CodeInternal {
			t.Fatalf("状态码错误: status=%d code=%d", e.Status, e.Code)
		}
		if e.Message != "更新路由失败" {
			t.Fatalf("文案应取调用方传入值: %q", e.Message)
		}
		if !errors.Is(got, cause) {
			t.Fatal("内部原因应可被 errors.Is 追溯，供日志定位")
		}
	})
}
