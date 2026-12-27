package auth

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"
	"time"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/crypto"
	"github.com/MITEZ360/tenon/internal/platform/idgen"
	"github.com/MITEZ360/tenon/pkg/errs"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// SetupTOTP 生成动态口令密钥（尚未启用）。
func (s *Service) SetupTOTP(ctx context.Context, userID string) (*TOTPSetupOutput, error) {
	var user model.User
	if err := s.db.WithContext(ctx).First(&user, "id = ?", userID).Error; err != nil {
		return nil, errs.NotFound("用户不存在")
	}
	// 已开启时不允许重新生成：否则任何已登录会话都能悄悄换绑认证器，
	// 二次验证就失去了"必须持有原设备"的意义。
	if user.TOTPEnabled {
		return nil, errs.Conflict("两步验证已开启，请先关闭后再重新绑定")
	}
	secret, url, err := authn.GenerateTOTP(s.currentConfig().App.Name, user.Username)
	if err != nil {
		return nil, errs.Internal("动态口令生成失败")
	}
	qr, err := authn.QRCodeDataURI(url)
	if err != nil {
		return nil, errs.Internal("二维码生成失败")
	}
	enc, err := crypto.Encrypt(secret, s.currentConfig().Security.DataEncryptKey)
	if err != nil {
		return nil, err
	}
	// 只写密钥、不置 enabled：必须再提交一次动态码，确认认证器已正确添加。
	if err := s.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", userID).
		Updates(map[string]any{"totp_secret": enc, "totp_enabled": false}).Error; err != nil {
		return nil, err
	}
	return &TOTPSetupOutput{Secret: secret, URL: url, QRCode: qr}, nil
}

// EnableTOTP 校验并启用两步验证，同时下发一次性恢复码。
func (s *Service) EnableTOTP(ctx context.Context, userID, code string) (*TOTPEnableOutput, error) {
	var user model.User
	if err := s.db.WithContext(ctx).First(&user, "id = ?", userID).Error; err != nil {
		return nil, errs.NotFound("用户不存在")
	}
	if user.TOTPEnabled {
		return nil, errs.Conflict("两步验证已开启")
	}
	if user.TOTPSecret == "" {
		return nil, errs.BadRequest("请先获取密钥")
	}
	secret, err := crypto.Decrypt(user.TOTPSecret, s.currentConfig().Security.DataEncryptKey)
	if err != nil {
		return nil, errs.Internal("密钥解析失败")
	}
	if !authn.ValidateTOTP(secret, code) {
		return nil, errs.BadRequest("动态验证码错误，请确认认证器中的验证码与手机时间")
	}

	codes, err := authn.GenerateRecoveryCodes(authn.RecoveryCodeCount)
	if err != nil {
		return nil, errs.Internal("恢复码生成失败")
	}
	now := time.Now()
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.User{}).Where("id = ?", userID).
			Update("totp_enabled", true).Error; err != nil {
			return err
		}
		// 重新绑定会覆盖旧密钥，旧恢复码必须一并作废
		if err := tx.Where("user_id = ?", userID).Delete(&model.UserRecoveryCode{}).Error; err != nil {
			return err
		}
		rows := make([]model.UserRecoveryCode, 0, len(codes))
		for _, c := range codes {
			rows = append(rows, model.UserRecoveryCode{
				ID: idgen.Next(), UserID: userID,
				CodeHash: authn.HashRecoveryCode(c, s.recoveryKey()), CreatedAt: now,
			})
		}
		return tx.Create(&rows).Error
	})
	if err != nil {
		return nil, err
	}
	return &TOTPEnableOutput{RecoveryCodes: codes}, nil
}

// DisableTOTP 关闭两步验证。code 既可以是 6 位动态码，也可以是恢复码。
func (s *Service) DisableTOTP(ctx context.Context, userID, code string) error {
	var user model.User
	if err := s.db.WithContext(ctx).First(&user, "id = ?", userID).Error; err != nil {
		return errs.NotFound("用户不存在")
	}
	if !user.TOTPEnabled {
		return nil
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return errs.BadRequest("请输入动态验证码或恢复码")
	}
	if isRecoveryCode(code) {
		if err := s.consumeRecoveryCode(ctx, &user, code); err != nil {
			return err
		}
	} else {
		secret, err := crypto.Decrypt(user.TOTPSecret, s.currentConfig().Security.DataEncryptKey)
		if err != nil || !authn.ValidateTOTP(secret, code) {
			return errs.BadRequest("动态验证码错误")
		}
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.User{}).Where("id = ?", userID).
			Updates(map[string]any{"totp_enabled": false, "totp_secret": ""}).Error; err != nil {
			return err
		}
		return tx.Where("user_id = ?", userID).Delete(&model.UserRecoveryCode{}).Error
	})
}

// RegenerateRecoveryCodes 重新生成恢复码，旧码立即失效。
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, userID, code string) (*TOTPEnableOutput, error) {
	var user model.User
	if err := s.db.WithContext(ctx).First(&user, "id = ?", userID).Error; err != nil {
		return nil, errs.NotFound("用户不存在")
	}
	if !user.TOTPEnabled {
		return nil, errs.BadRequest("请先开启两步验证")
	}
	secret, err := crypto.Decrypt(user.TOTPSecret, s.currentConfig().Security.DataEncryptKey)
	if err != nil {
		return nil, errs.Internal("密钥解析失败")
	}
	if !authn.ValidateTOTP(secret, code) {
		return nil, errs.BadRequest("动态验证码错误")
	}
	codes, err := authn.GenerateRecoveryCodes(authn.RecoveryCodeCount)
	if err != nil {
		return nil, errs.Internal("恢复码生成失败")
	}
	now := time.Now()
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userID).Delete(&model.UserRecoveryCode{}).Error; err != nil {
			return err
		}
		rows := make([]model.UserRecoveryCode, 0, len(codes))
		for _, c := range codes {
			rows = append(rows, model.UserRecoveryCode{
				ID: idgen.Next(), UserID: userID,
				CodeHash: authn.HashRecoveryCode(c, s.recoveryKey()), CreatedAt: now,
			})
		}
		return tx.Create(&rows).Error
	})
	if err != nil {
		return nil, err
	}
	return &TOTPEnableOutput{RecoveryCodes: codes}, nil
}

// verifySecondFactor 校验登录的第二因子：优先恢复码，其次动态码。
func (s *Service) verifySecondFactor(ctx context.Context, user *model.User, in *LoginInput) error {
	code := strings.TrimSpace(in.TOTPCode)
	recovery := strings.TrimSpace(in.RecoveryCode)
	switch {
	case code == "" && recovery == "":
		return errs.New(http.StatusUnauthorized, CodeTOTPRequired, "该账号已开启两步验证，请输入动态验证码")
	case recovery != "":
		return s.consumeRecoveryCode(ctx, user, recovery)
	default:
		secret, err := crypto.Decrypt(user.TOTPSecret, s.currentConfig().Security.DataEncryptKey)
		if err != nil || !authn.ValidateTOTP(secret, code) {
			return errs.New(http.StatusUnauthorized, CodeTOTPInvalid, "动态验证码错误")
		}
		return nil
	}
}

// consumeRecoveryCode 校验并消费一个恢复码。条件更新保证并发下同一码只能用一次。
func (s *Service) consumeRecoveryCode(ctx context.Context, user *model.User, code string) error {
	if len(authn.NormalizeRecoveryCode(code)) != authn.RecoveryCodeLength {
		return errs.New(http.StatusUnauthorized, CodeRecoveryInvalid, "恢复码格式不正确")
	}
	hash := authn.HashRecoveryCode(code, s.recoveryKey())
	var rows []model.UserRecoveryCode
	if err := s.db.WithContext(ctx).
		Where("user_id = ? AND used_at IS NULL", user.ID).Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		if subtle.ConstantTimeCompare([]byte(row.CodeHash), []byte(hash)) != 1 {
			continue
		}
		res := s.db.WithContext(ctx).Model(&model.UserRecoveryCode{}).
			Where("id = ? AND used_at IS NULL", row.ID).Update("used_at", time.Now())
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			break // 并发下已被其它请求消费
		}
		s.log.Warn("使用恢复码完成二次验证", zap.String("userId", user.ID))
		return nil
	}
	return errs.New(http.StatusUnauthorized, CodeRecoveryInvalid, "恢复码无效或已被使用")
}

// countRecoveryCodes 统计剩余可用恢复码，用于个人中心提示。
func (s *Service) countRecoveryCodes(ctx context.Context, userID string) int {
	var n int64
	if err := s.db.WithContext(ctx).Model(&model.UserRecoveryCode{}).
		Where("user_id = ? AND used_at IS NULL", userID).Count(&n).Error; err != nil {
		return 0
	}
	return int(n)
}

// recoveryKey 恢复码哈希使用的密钥；未单独配置时与加密密钥一致。
func (s *Service) recoveryKey() string { return s.currentConfig().Security.DataEncryptKey }

// isRecoveryCode 区分恢复码与 6 位动态码。
func isRecoveryCode(code string) bool {
	return len(authn.NormalizeRecoveryCode(code)) == authn.RecoveryCodeLength
}
