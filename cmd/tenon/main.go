// Command tenon 是默认发行版的启动入口，产物 bin/tenon。
// 产品由哪些模块组成，看 internal/distribution/tenon 的导入清单。
package main

import (
	"github.com/MITEZ360/tenon/internal/bootstrap"
	"github.com/MITEZ360/tenon/internal/distribution/tenon"
)

func main() { bootstrap.Main(tenon.Name, tenon.Product) }
