package modulekit

import (
	"context"
	"strings"
	"testing"
)

// 本测试固定三道装配期约束：
//  1. 硬依赖（Need）没人提供 → 报错。
//  2. 可选依赖（Optional）没人提供 → 不报错，返回零值 + false。
//  3. 可选依赖的提供方存在，但消费方 DependsOn 里没有它 → AuditDeps 拦截。
//
// 第 3 条是这套机制的关键：可选只放宽"没人提供"，不放宽依赖声明。否则某个
// 发行版把提供方装进来以后，消费方会在没有任何声明的情况下用上别人的服务。
func init() {
	modulekitRegisterForTest("ztest_notifier", Spec{Name: "ztest_notifier"})
	modulekitRegisterForTest("ztest_consumer_missing", Spec{Name: "ztest_consumer_missing"})
	modulekitRegisterForTest("ztest_consumer_declared", Spec{
		Name:      "ztest_consumer_declared",
		DependsOn: []string{"ztest_notifier"},
	})
}

// modulekitRegisterForTest 避免与真实模块重名造成 panic：名字统一加前缀。
func modulekitRegisterForTest(name string, s Spec) {
	if _, ok := Find(name); ok {
		return
	}
	Register(s)
}

func TestNeedReportsMissingService(t *testing.T) {
	c := NewContext(Context{})
	c.SetModule("ztest_consumer_missing")
	if _, err := Need[Notifier](c, TokenNotify); err == nil {
		t.Fatal("没有提供方时硬依赖必须报错")
	}
}

func TestOptionalToleratesMissingService(t *testing.T) {
	c := NewContext(Context{})
	c.SetModule("ztest_consumer_missing")
	if _, ok := Optional[Notifier](c, TokenNotify); ok {
		t.Fatal("没有提供方时可选依赖不应命中")
	}
	if problems := c.AuditDeps(); len(problems) != 0 {
		t.Fatalf("可选依赖没人提供不算错误，实际: %v", problems)
	}
}

func TestOptionalStillRequiresDependencyDeclaration(t *testing.T) {
	c := NewContext(Context{})
	// 提供方先装配。
	c.SetModule("ztest_notifier")
	c.Provide(TokenNotify, stubNotifier{})
	// 消费方没声明依赖就取用。
	c.SetModule("ztest_consumer_missing")
	Optional[Notifier](c, TokenNotify)

	problems := c.AuditDeps()
	if len(problems) != 1 {
		t.Fatalf("应报 1 条依赖未声明，实际 %d 条: %v", len(problems), problems)
	}
	if !strings.Contains(problems[0], "ztest_notifier") {
		t.Fatalf("问题描述应指出提供方模块，实际: %v", problems)
	}
}

func TestOptionalWithDeclaredDependencyPasses(t *testing.T) {
	c := NewContext(Context{})
	c.SetModule("ztest_notifier")
	c.Provide(TokenNotify, stubNotifier{})
	c.SetModule("ztest_consumer_declared")
	if _, ok := Optional[Notifier](c, TokenNotify); !ok {
		t.Fatal("提供方存在时应命中")
	}
	if problems := c.AuditDeps(); len(problems) != 0 {
		t.Fatalf("已声明依赖不应报错，实际: %v", problems)
	}
}

type stubNotifier struct{}

func (stubNotifier) Notify(context.Context, Notice) error { return nil }
