// Command tenon-base 是 Base 发行版的启动入口，产物 bin/tenon-base。
// 产品由哪些模块组成，看 internal/distribution/base 的导入清单。
package main

import (
	"github.com/MITEZ360/tenon/internal/bootstrap"
	"github.com/MITEZ360/tenon/internal/distribution/base"
)

func main() { bootstrap.Main(base.Name, base.Product) }
