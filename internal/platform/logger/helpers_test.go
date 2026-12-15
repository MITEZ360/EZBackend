package logger

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

// configForTest 返回一份「与生产默认一致」的日志配置，
// 字段级测试和装配级测试共用，避免两边各写一套默认值。
func configForTest(dir string) config.Log {
	return config.Log{
		Dir:                dir,
		Filename:           "t.log",
		Format:             "json",
		Level:              "debug",
		Console:            false,
		Redact:             true,
		SamplingInitial:    100,
		SamplingThereafter: 100,
	}
}

// readLogFile 读取测试期间写出的日志文件内容。
func readLogFile(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "t.log"))
	if err != nil {
		t.Fatalf("读取日志文件失败: %v", err)
	}
	return string(data)
}
