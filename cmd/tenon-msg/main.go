// Command tenon-msg 是消息管理发行版的启动入口，产物 bin/tenon-msg。
// 产品由哪些模块组成，看 internal/distribution/msg 的导入清单。
package main

import (
	"github.com/MITEZ360/tenon/internal/bootstrap"
	"github.com/MITEZ360/tenon/internal/distribution/msg"
)

func main() { bootstrap.Main(msg.Name, msg.Product) }
