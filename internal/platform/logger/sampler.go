package logger

import (
	"time"

	"go.uber.org/zap/zapcore"
)

// newLevelSampler 把采样拆成两条路径：阈值及以上不采样，阈值以下按 zap 的
// initial/thereafter 规则限流。
//
// 为什么不能直接用 zapcore.NewSamplerWithOptions：它按「级别 + body」计数，
// 对 Error 同样生效。生产上一条报错在突变流量里被按 1/100 丢掉，事后既查不到
// 现场，也没有任何提示——采样器的收益是省磁盘，代价却是丢掉最该留的记录。
// 这里让 Error 及以上直通，采样只覆盖 Warn 及以下。
//
// initial <= 0 或 thereafter <= 1 时返回 nil，表示不启用采样。
func newLevelSampler(core zapcore.Core, initial, thereafter int, threshold zapcore.Level) zapcore.Core {
	if initial <= 0 || thereafter <= 1 {
		return nil
	}
	return levelSampler{
		high:      core,
		low:       zapcore.NewSamplerWithOptions(core, time.Second, initial, thereafter),
		threshold: threshold,
	}
}

// levelSampler 按级别把写入分流到「不采样」或「采样」两条链路。
//
// 两条链路共享同一个底层 Core，但 Check 只会选中其中一条，因此一条日志
// 仍然只写一次，不会出现重复输出。
type levelSampler struct {
	high      zapcore.Core
	low       zapcore.Core
	threshold zapcore.Level
}

func (l levelSampler) Enabled(lv zapcore.Level) bool { return l.high.Enabled(lv) }

func (l levelSampler) With(fields []zapcore.Field) zapcore.Core {
	return levelSampler{
		high:      l.high.With(fields),
		low:       l.low.With(fields),
		threshold: l.threshold,
	}
}

func (l levelSampler) Check(e zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if e.Level >= l.threshold {
		return l.high.Check(e, ce)
	}
	return l.low.Check(e, ce)
}

// Write 不会被 Check 选中后调用（选中时写入的是 high 或 low），仅用于满足接口。
func (l levelSampler) Write(e zapcore.Entry, fields []zapcore.Field) error {
	return l.high.Write(e, fields)
}

// Sync 只需刷 high：两条链路共享同一个底层 Core，刷新一次即覆盖两者。
func (l levelSampler) Sync() error { return l.high.Sync() }
