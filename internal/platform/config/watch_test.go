package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 监听的三条行为：文件变更后重新解析并回调、管理端覆盖在文件变更后仍优先、
// stop 之后不再有任何回调（监听 goroutine 必须退出）。
//
// 之前 Watch 从未被调用，文档 §13 承诺的文件热更新实际不生效；接线时还发现
// viper.WatchConfig 不返回句柄，进程里装配多次会留下永久运行的监听 goroutine。
func TestWatchReloadsOnFileChange(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	writeLevelConfig(t, path, "info")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	if cfg.Log.Level != "info" {
		t.Fatalf("初始级别应为 info，实际 %q", cfg.Log.Level)
	}

	got := make(chan string, 8)
	OnChange(func(c *Config) { got <- c.Log.Level })

	stop := Watch()
	defer stop()

	// 1) 直接覆盖写入触发重载
	writeLevelConfig(t, path, "debug")
	waitLevel(t, got, "debug")

	// 2) 管理端覆盖仍然优先于文件：文件改了也不能回落
	if _, err := Apply(map[string]any{"log.level": "info"}); err != nil {
		t.Fatalf("应用覆盖失败: %v", err)
	}
	// Apply 自身会触发一次 info 回调，先把它读掉
	waitLevel(t, got, "info")

	writeLevelConfig(t, path, "warn")
	select {
	case lv := <-got:
		if lv != "info" {
			t.Fatalf("文件变更后覆盖项应仍生效：期望 info，实际 %q", lv)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("文件变更后未收到回调")
	}

	// 3) stop 后监听停止，不再有回调
	stop()
	writeLevelConfig(t, path, "error")
	select {
	case lv := <-got:
		t.Fatalf("stop 后仍收到回调: %q", lv)
	case <-time.After(300 * time.Millisecond):
	}
}

// rename 覆盖是 K8s ConfigMap 更新的形态（写新文件再换名），监听目录必须
// 接住这一种，否则生产里改了 ConfigMap 半天不生效。
func TestWatchReloadsOnAtomicReplace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	writeLevelConfig(t, path, "info")

	if _, err := Load(path); err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	got := make(chan string, 8)
	OnChange(func(c *Config) { got <- c.Log.Level })
	stop := Watch()
	defer stop()

	tmp := filepath.Join(dir, "config.new")
	writeLevelConfig(t, tmp, "debug")
	if err := os.Rename(tmp, path); err != nil {
		t.Fatalf("rename 替换配置失败: %v", err)
	}
	waitLevel(t, got, "debug")
}

func writeLevelConfig(t *testing.T, path, level string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("log:\n  level: "+level+"\n"), 0o600); err != nil {
		t.Fatalf("写配置失败: %v", err)
	}
}

func waitLevel(t *testing.T, ch <-chan string, want string) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case lv := <-ch:
			if lv == want {
				return
			}
		case <-deadline:
			t.Fatalf("等待配置热更新为 %q 超时", want)
		}
	}
}
