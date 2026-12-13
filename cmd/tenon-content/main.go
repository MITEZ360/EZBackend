// Command tenon-content 是内容资讯发行版的启动入口，产物 bin/tenon-content。
// 产品由哪些模块组成，看 internal/distribution/content 的导入清单。
package main

import (
	"github.com/MITEZ360/tenon/internal/bootstrap"
	"github.com/MITEZ360/tenon/internal/distribution/content"
)

func main() { bootstrap.Main(content.Name, content.Product) }
