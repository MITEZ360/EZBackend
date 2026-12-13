// Command tenon-gov 是治理面发行版的启动入口，产物 bin/tenon-gov。
// 产品由哪些模块组成，看 internal/distribution/gov 的导入清单。
package main

import (
	"github.com/MITEZ360/tenon/internal/bootstrap"
	"github.com/MITEZ360/tenon/internal/distribution/gov"
)

func main() { bootstrap.Main(gov.Name, gov.Product) }
