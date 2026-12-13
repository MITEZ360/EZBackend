package logger

import (
	"context"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	gormlogger "gorm.io/gorm/logger"

	"github.com/MITEZ360/tenon/pkg/telemetry"
)

func TestGormTraceRecordsMetricsAndTraceID(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	gl := &gormLogger{zap: zap.New(core), level: gormlogger.Info, slow: time.Millisecond}
	ctx := telemetry.WithTraceID(context.Background(), "trace-sql")
	before := telemetry.Snapshot().DB

	gl.Trace(ctx, time.Now().Add(-10*time.Millisecond), func() (string, int64) {
		return "SELECT * FROM sys_user", 1
	}, nil)

	after := telemetry.Snapshot().DB
	if after.Total != before.Total+1 || after.Success != before.Success+1 {
		t.Fatalf("数据库指标未记录: before=%+v after=%+v", before, after)
	}
	if after.P95MS <= 0 {
		t.Fatalf("数据库 P95 应有值: %v", after.P95MS)
	}
	entries := logs.All()
	if len(entries) != 1 {
		t.Fatalf("应写一条 SQL 日志，实际 %d 条", len(entries))
	}
	if got := entries[0].ContextMap()["trace_id"]; got != "trace-sql" {
		t.Fatalf("SQL 日志没带 trace_id: %v", got)
	}
}

func TestGormTraceSilentStillRecordsMetrics(t *testing.T) {
	gl := &gormLogger{zap: zap.NewNop(), level: gormlogger.Silent, slow: time.Millisecond}
	before := telemetry.Snapshot().DB.Total
	gl.Trace(context.Background(), time.Now(), func() (string, int64) {
		return "UPDATE sys_user SET status = ?", 1
	}, nil)
	if got := telemetry.Snapshot().DB.Total - before; got != 1 {
		t.Fatalf("silent 模式也要记指标，实际 +%d", got)
	}
}

func TestSQLOperation(t *testing.T) {
	cases := map[string]string{
		"SELECT 1":              "select",
		"  insert into t values": "insert",
		"UPDATE t SET x = 1":    "update",
		"delete from t":         "delete",
		"PRAGMA table_info(t)":  "other",
	}
	for sql, want := range cases {
		if got := sqlOperation(sql); got != want {
			t.Fatalf("sqlOperation(%q) = %q，期望 %q", sql, got, want)
		}
	}
}
