package authn

import (
	"errors"
	"fmt"
	"unicode"

	"golang.org/x/crypto/bcrypt"
)

// 密码错误。
var (
	ErrPasswordMismatch = errors.New("密码不正确")
	ErrPasswordTooWeak  = errors.New("密码强度不足")
)

// HashPassword 使用 bcrypt 生成散列（cost=10，兼顾安全与登录耗时）。
func HashPassword(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), 10)
	if err != nil {
		return "", fmt.Errorf("密码加密失败: %w", err)
	}
	return string(b), nil
}

// CheckPassword 校验密码，使用 bcrypt 恒定时间比较。
func CheckPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// PasswordPolicy 描述密码策略。
type PasswordPolicy struct {
	// MinLen 低于 8 时按 8 执行：这是全局下限，配置写小了也不能放宽。
	MinLen int
	Level  int // 1: 仅长度 2: 字母+数字 3: 大小写+数字+符号
}

// Violation 是策略校验的结果。调用方据此决定文案（是否走 i18n、提示哪一条），
// 规则本身只在 Check 里实现一次。
type Violation int

const (
	// ViolationNone 满足策略。
	ViolationNone Violation = iota
	// ViolationTooShort 长度不足，MinLen 是实际要求的长度。
	ViolationTooShort
	// ViolationNeedLetterDigit 需要同时包含字母与数字。
	ViolationNeedLetterDigit
	// ViolationNeedAllKinds 需要同时包含大写、小写、数字与符号。
	ViolationNeedAllKinds
)

// minPasswordLen 是密码长度的全局下限：配置写得更小也不生效。
const minPasswordLen = 8

// Check 按策略校验密码强度，返回具体违反项与要求的最小长度。
func (p PasswordPolicy) Check(pw string) (Violation, int) {
	if p.MinLen < minPasswordLen {
		p.MinLen = minPasswordLen
	}
	length := len([]rune(pw))
	var hasUpper, hasLower, hasDigit, hasSpecial bool
	for _, r := range pw {
		switch {
		case unicode.IsUpper(r):
			hasUpper = true
		case unicode.IsLower(r):
			hasLower = true
		case unicode.IsDigit(r):
			hasDigit = true
		default:
			hasSpecial = true
		}
	}
	if length < p.MinLen {
		return ViolationTooShort, p.MinLen
	}
	if p.Level <= 1 {
		return ViolationNone, p.MinLen
	}
	if !hasDigit || !(hasLower || hasUpper) {
		return ViolationNeedLetterDigit, p.MinLen
	}
	if p.Level >= 3 && !(hasUpper && hasLower && hasDigit && hasSpecial) {
		return ViolationNeedAllKinds, p.MinLen
	}
	return ViolationNone, p.MinLen
}

// ValidatePassword 按策略校验密码强度，错误信息固定中文，供不接 i18n 的调用方
// （种子数据、开放注册以外的内部流程）使用。
func ValidatePassword(pw string, p PasswordPolicy) error {
	switch v, minLen := p.Check(pw); v {
	case ViolationTooShort:
		return fmt.Errorf("%w: 长度至少 %d 位", ErrPasswordTooWeak, minLen)
	case ViolationNeedLetterDigit:
		return fmt.Errorf("%w: 需同时包含字母与数字", ErrPasswordTooWeak)
	case ViolationNeedAllKinds:
		return fmt.Errorf("%w: 需包含大写字母、小写字母、数字与特殊符号", ErrPasswordTooWeak)
	}
	return nil
}
