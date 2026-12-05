package httpx

import (
	"strings"
	"testing"

	"github.com/go-playground/validator/v10"
)

type tmpLoginInput struct {
	Username string `json:"username" binding:"required,min=2,max=32" label:"用户名"`
	Password string `json:"password" binding:"required,min=6,max=64" label:"密码"`
}

// 带参数的规则（min）必须给出中文提示，且不能把 validator 的内部错误串暴露出去。
func TestValidationMessageHidesRawError(t *testing.T) {
	err := validate.Struct(&tmpLoginInput{Username: "nobody", Password: "x"})
	if err == nil {
		t.Fatal("期望校验失败")
	}
	msg := ValidationError(err).Error()
	t.Log("msg:", msg)
	if strings.Contains(msg, "Key:") || strings.Contains(msg, "Field validation") {
		t.Fatalf("泄露了内部错误串：%s", msg)
	}
	if !strings.Contains(msg, "密码") {
		t.Fatalf("提示未包含字段名：%s", msg)
	}
}

// 带参数规则的详情也要有可读提示，不能退化成 field.格式不正确 之外的原始串。
func TestValidationDetailsTranslated(t *testing.T) {
	err := validate.Struct(&tmpLoginInput{Username: "nobody", Password: "x"})
	var ve validator.ValidationErrors
	if !asValidationErrors(err, &ve) {
		t.Fatal("不是 ValidationErrors")
	}
	for _, fe := range ve {
		got := validationMessage(translated["zh-CN"], fe, fieldName(fe, "zh-CN"), "zh-CN")
		if got == "" || strings.Contains(got, "Key:") {
			t.Fatalf("字段 %s 的提示不合格：%q", fe.Field(), got)
		}
		if fe.Tag() == "min" && !strings.Contains(got, "至少") && !strings.Contains(got, "不能小于") {
			t.Fatalf("min 规则未命中默认词条：%q", got)
		}
	}
}
