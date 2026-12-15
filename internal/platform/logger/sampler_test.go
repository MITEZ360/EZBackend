package logger

import (
	"strings"
	"testing"
)

// TestNewKeepsAllErrorRecords 采样不能连 Error 一起丢。
//
// 这是采样器最容易犯的错：直接套 zapcore.NewSamplerWithOptions，它按
// 「级别 + body」计数，对 Error 同样生效。异常风暴时被丢掉的恰恰是现场，
// 事后既查不到也没有任何提示。
func TestNewKeepsAllErrorRecords(t *testing.T) {
	dir := t.TempDir()
	l, err := New(Options{Config: configForTest(dir), Service: "tenon"})
	if err != nil {
		t.Fatalf("创建日志器失败: %v", err)
	}
	const n = 200
	for i := 0; i < n; i++ {
		l.Error("same failure")
	}
	_ = l.Sync()

	if got := strings.Count(readLogFile(t, dir), "\n"); got != n {
		t.Fatalf("Error 应全量保留 %d 条，实际 %d 条", n, got)
	}
}

// TestNewSamplesBelowError Warn 及以下仍受采样约束，否则突发流量会打爆磁盘。
func TestNewSamplesBelowError(t *testing.T) {
	dir := t.TempDir()
	l, err := New(Options{Config: configForTest(dir), Service: "tenon"})
	if err != nil {
		t.Fatalf("创建日志器失败: %v", err)
	}
	const n = 500
	for i := 0; i < n; i++ {
		l.Warn("same warning")
	}
	_ = l.Sync()

	got := strings.Count(readLogFile(t, dir), "\n")
	if got == 0 {
		t.Fatal("采样不应把所有 Warn 都丢掉")
	}
	if got >= n {
		t.Fatalf("Warn 应被采样（期望远小于 %d），实际 %d 条", n, got)
	}
}

// TestNewSamplerDisabledOutputsAll 配置 sampling_initial=0 表示关闭采样：
// 排障时要求全量，不应强迫改代码重编。
func TestNewSamplerDisabledOutputsAll(t *testing.T) {
	dir := t.TempDir()
	cfg := configForTest(dir)
	cfg.SamplingInitial = 0
	l, err := New(Options{Config: cfg, Service: "tenon"})
	if err != nil {
		t.Fatalf("创建日志器失败: %v", err)
	}
	const n = 300
	for i := 0; i < n; i++ {
		l.Warn("same warning")
	}
	_ = l.Sync()

	if got := strings.Count(readLogFile(t, dir), "\n"); got != n {
		t.Fatalf("关闭采样后应全量输出 %d 条，实际 %d 条", n, got)
	}
}

// TestNewLevelSamplerReturnsNilWhenDisabled 关闭采样的判定只在 newLevelSampler，
// 返回 nil 表示 New 不做任何包装，这条分支单独钉住。
func TestNewLevelSamplerReturnsNilWhenDisabled(t *testing.T) {
	if c := newLevelSampler(nil, 0, 100, 0); c != nil {
		t.Fatal("initial=0 应关闭采样")
	}
	if c := newLevelSampler(nil, 100, 1, 0); c != nil {
		t.Fatal("thereafter<=1 应关闭采样")
	}
}
