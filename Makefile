# ============================================================================
# Tenon 企业服务端框架 - 构建与运维入口
# 常用：make build / make run / make test / make docker / make compose
# ============================================================================

APP        := tenon
MODULE     := github.com/MITEZ360/tenon
VERSION    ?= 1.0.0
COMMIT     := $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
BUILD_TIME := $(shell date -u '+%Y-%m-%dT%H:%M:%SZ')
LDFLAGS    := -s -w \
	-X $(MODULE)/pkg/version.Version=$(VERSION) \
	-X $(MODULE)/pkg/version.Commit=$(COMMIT) \
	-X $(MODULE)/pkg/version.BuildTime=$(BUILD_TIME)
BIN_DIR    := bin
CONFIG     ?= configs/config.yaml
WEB_DIR    := web
PNPM       ?= pnpm

# 产品（发行版）定义在代码里，不在这里：
#   internal/distribution/<产品>/  ← 一份空白导入清单，决定这个产品含哪些模块
#   cmd/<产品>/main.go             ← 一行调用 bootstrap.Main
#
# 现有四个产品：
#   tenon          默认版：后台管理 + 运维 + 消息/会员/资讯/服务治理
#   tenon-base     基础版：只有后台管理与运维，无业务模块、无服务治理
#   tenon-gov      治理面：基础版 + 注册发现 / 动态路由 / 治理面配置中心
#   tenon-content  内容中台：基础版 + 资讯中心 + 开放密钥
#
# 新增产品：复制 internal/distribution/base 为新包改清单，再加一个
# cmd/<产品>/main.go。清单入库，可 review、可 diff，构建完全封闭。
PRODUCTS := tenon tenon-base tenon-gov tenon-content

# 交叉编译目标
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64

.DEFAULT_GOAL := help

.PHONY: help
help: ## 显示帮助
	@awk 'BEGIN{FS=":.*##"; printf "\n用法: make <目标>\n\n"} /^[a-zA-Z_-]+:.*?##/ {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

# GOBIN 优先；未设置时回退 GOPATH/bin（go install 实际写到 GOBIN）
SWAG_DIR  := $(shell go env GOBIN)
ifeq ($(SWAG_DIR),)
SWAG_DIR  := $(shell go env GOPATH)/bin
endif
SWAG      := $(SWAG_DIR)/swag
SWAG_VER  := v1.16.4

.PHONY: tidy
tidy: ## 整理依赖
	GOTOOLCHAIN=local go mod tidy

.PHONY: swag-install
swag-install: ## 安装 swag 接口文档生成工具
	GOTOOLCHAIN=local go install github.com/swaggo/swag/cmd/swag@$(SWAG_VER)

.PHONY: docs
docs: ## 从代码注解重新生成 OpenAPI 文档
	python3 scripts/gen_swagger_annotations.py
	$(SWAG) init -g internal/apidocs/general.go -d . -o internal/apidocs --parseInternal --outputTypes go,json,yaml
	@echo "已生成 internal/apidocs/{docs.go,swagger.json,swagger.yaml}"

.PHONY: fmt
fmt: ## 格式化代码
	gofmt -w .

.PHONY: vet
vet: ## 静态检查
	go vet ./...

.PHONY: test
test: ## 运行全部测试（含 race 检测与集成测试）
	go test -count=1 -race ./...

.PHONY: test-unit
test-unit: ## 仅跑单元测试（不含 test/ 集成，毫秒级）
	go test -count=1 $$(go list ./... | grep -v '/test$$')

.PHONY: test-integration
test-integration: ## 仅跑 test/ 下的集成测试
	go test -count=1 ./test/...

.PHONY: test-mysql
test-mysql: ## 用临时 MySQL 容器跑跨方言契约测试
	bash scripts/dialect_test.sh mysql

.PHONY: test-pg
test-pg: ## 用临时 PostgreSQL 容器跑跨方言契约测试
	bash scripts/dialect_test.sh postgres

.PHONY: test-dialect
test-dialect: ## 用临时 MySQL + PostgreSQL 容器跑跨方言契约测试
	bash scripts/dialect_test.sh all

.PHONY: test-regression
test-regression: ## 一键接口回归（临时起服务 + mock OAuth，跑全部脚本后清理）
	bash test/regression/run_all.sh

.PHONY: check-arch
check-arch: ## 架构约束检查（import 边界 / 方言白名单 / pkg 签名快照）
	python3 scripts/check_architecture.py

.PHONY: cover
cover: ## 生成覆盖率报告
	go test -count=1 -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

.PHONY: bench
bench: ## 运行基准测试
	go test -run '^$$' -bench . -benchmem ./...

.PHONY: web-deps
web-deps: ## 安装前端依赖
	@command -v $(PNPM) >/dev/null 2>&1 || { echo "缺少 pnpm：npm i -g pnpm"; exit 1; }
	cd $(WEB_DIR) && $(PNPM) install

.PHONY: web
# 前端裁剪清单由产品二进制自己报，不在这里再写一份：
#   go run ./cmd/tenon-base -print-modules  →  base 产品编译进来的模块名
# 因此前端清单与后端清单物理上不可能不一致。PRODUCT 为空表示全量构建。
FRONT_MODULES = $(if $(strip $(PRODUCT)),$(shell go run ./cmd/$(PRODUCT) -print-modules),)

web: ## 构建前端产物到 web/dist（PRODUCT 非空时按该产品的模块集裁剪页面）
	@command -v $(PNPM) >/dev/null 2>&1 || { echo "缺少 pnpm：npm i -g pnpm"; exit 1; }
	cd $(WEB_DIR) && $(PNPM) install --frozen-lockfile
	@test -n "$(FRONT_MODULES)" && echo "前端按产品 $(PRODUCT) 裁剪：$(FRONT_MODULES)" || echo "前端按全量构建"
	@# 页面调用的接口，其模块必须在装配清单里。清单为空表示全量构建，只校验声明本身。
	cd $(WEB_DIR) && MODULES="$(FRONT_MODULES)" node scripts/check-module-deps.mjs
	cd $(WEB_DIR) && VITE_EDITION="$(VITE_EDITION)" VITE_MODULES="$(FRONT_MODULES)" $(PNPM) build

.PHONY: check-web-deps
check-web-deps: ## 校验前端模块的跨模块接口依赖与实际 import 一致
	cd $(WEB_DIR) && node scripts/check-module-deps.mjs

.PHONY: web-dev
web-dev: ## 启动前端开发服务器（另开终端 make run）
	cd $(WEB_DIR) && $(PNPM) dev

.PHONY: build-go
build-go: ## 仅编译 Go（复用已有 web/dist）
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/$(APP) ./cmd/tenon
	@echo "已生成 $(BIN_DIR)/$(APP)（$$(du -h $(BIN_DIR)/$(APP) | cut -f1)）"

.PHONY: build
build: web ## 构建前端 + 编译当前平台二进制（默认发行版）
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/$(APP) ./cmd/tenon
	@echo "已生成 $(BIN_DIR)/$(APP)（$$(du -h $(BIN_DIR)/$(APP) | cut -f1)）"

.PHONY: build-all
build-all: ## 交叉编译多平台
	@mkdir -p $(BIN_DIR)
	@for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; \
		out=$(BIN_DIR)/$(APP)-$$os-$$arch; \
		[ "$$os" = "windows" ] && out=$$out.exe; \
		echo "编译 $$os/$$arch"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o $$out ./cmd/tenon || exit 1; \
	done
	@ls -lh $(BIN_DIR)

.PHONY: modules
modules: ## 列出可装配的模块与依赖关系
	@go run ./cmd/modlist

.PHONY: check-dist
check-dist: ## 校验每个产品的模块依赖闭包（缺依赖、常驻缺失即失败）
	@for p in $(PRODUCTS); do \
		go run ./cmd/$$p -check-modules || exit 1; \
	done

.PHONY: build-products
build-products: ## 编译全部产品（不做前端裁剪，供 CI 快速确认都能编译）
	@mkdir -p $(BIN_DIR)
	@for p in $(PRODUCTS); do \
		CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/$$p ./cmd/$$p || exit 1; \
		echo "已生成 $(BIN_DIR)/$$p"; \
	done

.PHONY: dist-base
dist-base: ## 构建 Base 发行版（仅后台管理基础功能），产物 bin/tenon-base
	@$(MAKE) --no-print-directory web PRODUCT=tenon-base VITE_EDITION=base
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/tenon-base ./cmd/tenon-base
	@echo "已生成 $(BIN_DIR)/tenon-base（$$(du -h $(BIN_DIR)/tenon-base | cut -f1)）"
	@# web/dist 是四个产品共用的构建目录：上面的前端是 Base 版，已随 go build 打进二进制，
	@# 这里恢复全量前端，避免目录停在裁剪状态、与 bin/tenon 不一致。
	@$(MAKE) --no-print-directory web >/dev/null && echo "web/dist 已恢复为全量前端"

.PHONY: dist-gov
dist-gov: ## 构建治理面发行版（Base + 注册发现 + 动态路由 + 配置中心），产物 bin/tenon-gov
	@$(MAKE) --no-print-directory web PRODUCT=tenon-gov VITE_EDITION=gov
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/tenon-gov ./cmd/tenon-gov
	@echo "已生成 $(BIN_DIR)/tenon-gov（$$(du -h $(BIN_DIR)/tenon-gov | cut -f1)）"
	@$(MAKE) --no-print-directory web >/dev/null && echo "web/dist 已恢复为全量前端"

.PHONY: dist-content
dist-content: ## 构建内容资讯发行版（Base + 资讯中心 + 开放密钥），产物 bin/tenon-content
	@$(MAKE) --no-print-directory web PRODUCT=tenon-content VITE_EDITION=content
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/tenon-content ./cmd/tenon-content
	@echo "已生成 $(BIN_DIR)/tenon-content（$$(du -h $(BIN_DIR)/tenon-content | cut -f1)）"
	@$(MAKE) --no-print-directory web >/dev/null && echo "web/dist 已恢复为全量前端"

.PHONY: run
run: ## 本地运行（默认配置）
	go run ./cmd/tenon -config $(CONFIG)

.PHONY: dev
dev: ## 以 debug 模式运行
	TENON_SERVER_MODE=debug TENON_LOG_LEVEL=debug go run ./cmd/tenon -config $(CONFIG)

.PHONY: gateway
gateway: ## 以网关形态运行
	go run ./cmd/tenon -config configs/config.gateway.yaml

.PHONY: service
service: ## 以领域服务形态运行
	go run ./cmd/tenon -config configs/config.service.yaml

.PHONY: docker
docker: ## 构建镜像
	docker build -t $(APP):$(VERSION) -t $(APP):latest \
		--build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg BUILD_TIME=$(BUILD_TIME) .

.PHONY: compose
compose: ## 启动单机编排（MySQL + Redis + Tenon）
	docker compose -f deploy/docker-compose.yml up -d --build

.PHONY: compose-down
compose-down: ## 停止编排
	docker compose -f deploy/docker-compose.yml down

.PHONY: compose-logs
compose-logs: ## 查看编排日志
	docker compose -f deploy/docker-compose.yml logs -f tenon

.PHONY: verify
verify: vet check-arch check-web-deps check-dist test-unit ## 快速校验：静态检查 + 架构约束 + 前端依赖 + 产品闭包 + 单元测试

.PHONY: verify-full
verify-full: vet check-arch check-web-deps check-dist test ## 完整校验：静态检查 + 架构约束 + 前端依赖 + 产品闭包 + 全量测试（含 race + 集成）

.PHONY: clean
clean: ## 清理构建产物
	rm -rf $(BIN_DIR) coverage.out $(WEB_DIR)/dist
	@mkdir -p $(WEB_DIR)/dist && touch $(WEB_DIR)/dist/.gitkeep
