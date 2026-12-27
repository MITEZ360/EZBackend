package membership

import (
	"context"

	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
)

// Grantor 是本模块对外的会员发放契约适配器。
//
// 嵌入完整 Service 以复用全部内部逻辑（等级校验、到期叠加、快照刷新），
// 只把对外签名收窄成 modulekit.GrantInput：模块间只该看到"发多少天哪一级"，
// 不该看到 HTTP 绑定标签与内部字段。订单类模块因此不必 import 本包。
type Grantor struct{ *Service }

// 编译期确认 *Service 满足 modulekit.MembershipReader 公共契约：
// 业务模块通过 TokenMembership 取到的实例可直接断言为该接口。
var _ modulekit.MembershipReader = (*Service)(nil)

// GrantTx 在外部事务上发放会员；tx 为 nil 时由本模块自建事务。
func (g Grantor) GrantTx(ctx context.Context, tx *gorm.DB, userID string, in modulekit.GrantInput) (*model.MembershipSnapshot, error) {
	return g.Service.GrantTx(ctx, tx, userID, &GrantInput{
		LevelID:   in.LevelID,
		Days:      in.Days,
		Permanent: in.Permanent,
		ExpireAt:  in.ExpireAt,
	})
}
