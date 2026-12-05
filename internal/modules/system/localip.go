package system

import (
	"net"
	"sort"
)

// localIP / localIPs 用变量而不是纯函数：测试里可以换成本机无关的固定值，
// 否则断言会随开发机的网卡配置漂移。
var (
	localIP  = detectLocalIP
	localIPs = detectLocalIPs
)

// detectLocalIP 猜一个本机对外的 IPv4，用作本环境地址的初值。
//
// 优先私网地址（10/8、172.16/12、192.168/16）——控制台的切换入口通常在内网
// 可达；没有私网地址再取第一个公网 IPv4。多网卡、多地址的场景不做"替用户
// 挑对"的判断，页面上可以改，也把候选列表一并给出去。
func detectLocalIP() string {
	addrs := detectLocalIPs()
	if len(addrs) == 0 {
		return ""
	}
	return addrs[0]
}

// detectLocalIPs 列出本机全部可用 IPv4，私网在前。
//
// 只取已启用、非回环、非 link-local 的网卡地址：回环地址填进清单等于
// 让"另一套部署"指向自己，link-local（169.254/16）只在链路内有效。
func detectLocalIPs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var private, public []string
	seen := make(map[string]struct{})
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipn.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			s := ip4.String()
			if _, dup := seen[s]; dup {
				continue
			}
			seen[s] = struct{}{}
			if ip4.IsPrivate() {
				private = append(private, s)
			} else {
				public = append(public, s)
			}
		}
	}
	sort.Strings(private)
	sort.Strings(public)
	return append(private, public...)
}
