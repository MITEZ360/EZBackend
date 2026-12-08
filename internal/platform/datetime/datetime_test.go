package datetime

import (
	"strings"
	"testing"
	"time"
)

func TestConfigureSwitchesProcessZone(t *testing.T) {
	original := time.Local
	t.Cleanup(func() { time.Local = original })

	if err := Configure("Asia/Shanghai"); err != nil {
		t.Fatalf("合法时区不应报错: %v", err)
	}
	if got := Name(); got != "Asia/Shanghai" {
		t.Fatalf("Name() = %q, 期望 Asia/Shanghai", got)
	}
}

func TestConfigureEmptyKeepsDefault(t *testing.T) {
	original := time.Local
	t.Cleanup(func() { time.Local = original })

	before := time.Local
	if err := Configure(""); err != nil {
		t.Fatalf("空值应视作「不配置」: %v", err)
	}
	if time.Local != before {
		t.Fatal("空值不应改动进程时区")
	}
}

func TestConfigureRejectsInvalidZone(t *testing.T) {
	original := time.Local
	t.Cleanup(func() { time.Local = original })

	before := time.Local
	err := Configure("Mars/Olympus")
	if err == nil {
		t.Fatal("非法时区必须报错，否则启动期配置错误会被静默吞掉")
	}
	if !strings.Contains(err.Error(), "Mars/Olympus") {
		t.Fatalf("错误信息应带上配置值，便于定位: %v", err)
	}
	if time.Local != before {
		t.Fatal("配置失败不应留下半改的状态")
	}
}

func TestConfigureSameZoneIsNoop(t *testing.T) {
	original := time.Local
	t.Cleanup(func() { time.Local = original })

	current := Name()
	if err := Configure(current); err != nil {
		t.Fatalf("配成当前时区不应报错: %v", err)
	}
	// 值相同就不该重新赋值：改写 time.Local 与并发 time.Now 本身就是竞争
	if time.Local.String() != current {
		t.Fatalf("时区被意外改写: %s", Name())
	}

	// 重复配置同样安全（同一进程里多次装配 App 会走到这里）
	if err := Configure("Asia/Shanghai"); err != nil {
		t.Fatalf("第二次配置应为空操作: %v", err)
	}
	if err := Configure("Asia/Shanghai"); err != nil {
		t.Fatalf("第三次配置应为空操作: %v", err)
	}
}
