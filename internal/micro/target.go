package micro

import (
	"net/http"

	"github.com/MITEZ360/tenon/pkg/gov"
)

// 切流相关的目标集合计算与重试判定。
//
// 单独成文件是因为它有两处容易写错、又都不在 happy path 上：
// 灰度版本没有实例时该退给谁，以及重试能不能重放请求体。

// candidates 计算本次请求可选的实例集合。
//
// 分流表优先：先按权重选版本，再只在该版本的实例里轮询。选中的版本此轮
// 没有在线实例时，把权重重新归一后在"有实例的版本"里再选一次——灰度批次
// 还没起来时，10% 的请求不该直接 503，而应该退回稳定版本。
//
// 没有分流表时保持旧语义：Version 非空只转发该版本，否则整个服务。
func (g *Gateway) candidates(rt *gov.Route, all []gov.Instance) []gov.Instance {
	if len(rt.Splits) > 0 {
		groups := groupByVersion(all)
		effective := make([]gov.Split, 0, len(rt.Splits))
		for _, s := range rt.Splits {
			if len(groups[s.Version]) > 0 {
				effective = append(effective, s)
			}
		}
		if len(effective) == 0 {
			return nil
		}
		// 状态键带上路由 ID：同一条服务被多条规则以不同比例分流时，
		// 共用一份轮询状态会让两边互相拉偏。
		picked, ok := g.govBal.PickSplit(rt.ID+"@"+rt.Service, effective)
		if !ok {
			return nil
		}
		return groups[picked.Version]
	}
	if rt.Version != "" {
		out := make([]gov.Instance, 0, len(all))
		for _, ins := range all {
			if ins.Version == rt.Version {
				out = append(out, ins)
			}
		}
		return out
	}
	return all
}

// groupByVersion 按实例自报的版本分组。
func groupByVersion(list []gov.Instance) map[string][]gov.Instance {
	out := make(map[string][]gov.Instance, 4)
	for _, ins := range list {
		out[ins.Version] = append(out[ins.Version], ins)
	}
	return out
}

// 默认重试次数：路由没配时由网关兜底。
//
// 切流过程中一定会有一段时间新旧实例并存，老实例被杀掉后网关的连接池里
// 还攥着已经失效的目标，没有重试的话这段窗口对调用方就是 502。给幂等
// 请求默认 2 次，能把这段窗口压到一次拨号失败的量级。
const defaultRetries = 2

// retriesFor 把配置值折算成实际可执行的重试次数。
//
// 只有不带请求体的方法才允许重试。httputil.ReverseProxy 第一次转发时会把
// req.Body 读干并关闭，重试拿到的只能是空载荷——对 POST 来说，那等于把
// "下单"重发成"下空单"。幂等与否不是重点，能不能重放才是。
func retriesFor(req *http.Request, cfg int) int {
	if !replayable(req) {
		return 0
	}
	if cfg < 0 {
		return 0
	}
	if cfg == 0 {
		return defaultRetries
	}
	if cfg > 3 {
		return 3
	}
	return cfg
}

// replayable 判断请求能否安全重发。
func replayable(req *http.Request) bool {
	switch req.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	return false
}
