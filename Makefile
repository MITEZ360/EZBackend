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

# 产品（发行版）定义在代码里，本文件不维护任何产品清单：
#   internal/distribution/<产品>/   ← 一份空白导入清单，决定这个产品含哪些模块
#   cmd/tenon-<产品>/main.go        ← 一行调用 bootstrap.Main
#
# 产品名 = distribution 目录名 = cmd 目录名去掉 tenon- 前缀（默认产品 tenon 无前缀）。
# 现有四个：
#   tenon          默认版：后台管理 + 运维 + 消息/会员/资讯/服务治理
#   base           基础版：只有后台管理与运维，无业务模块、无服务治理
#   gov            治理面：基础版 + 注册发现 / 动态路由 / 治理面配置中心
#   msg            消息管理：基础版 + 资讯/开放密钥（内容中台）+ 邮箱注册 + 会员/充值
#
# 新增产品：建一个 distribution 包 + 一个 cmd main，然后 make dist-<产品名> 即可，
# 本文件不用改——下面的清单由 cmd/ 下的入口自动发现。
CMDS     := $(filter-out modlist,$(notdir $(wildcard cmd/*)))
PRODUCTS := $(patsubst tenon-%,%,$(CMDS))

# 交叉编译目标
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64

.DEFAULT_GOAL := help

.PHONY: help
help: ## 显示帮助
	@awk 'BEGIN{FS=":.*##"; printf "\n用法: make <目标>\n\n"} /^[a-zA-Z_%-]+:.*?##/ {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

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

.PHONY: test-web
test-web: ## 前端单元测试（Vitest + jsdom，不联网、不连库）
	@command -v $(PNPM) >/dev/null 2>&1 || { echo "缺少 pnpm：npm i -g pnpm"; exit 1; }
	cd $(WEB_DIR) && $(PNPM) exec vitest run

.PHONY: test-web-cover
test-web-cover: ## 前端单元测试 + 覆盖率报告（web/coverage）
	cd $(WEB_DIR) && $(PNPM) test:cover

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

.PHONY: lint
lint: ## 静态分析（golangci-lint：errcheck / govet / staticcheck / unused）
	@command -v golangci-lint >/dev/null 2>&1 || { echo "缺少 golangci-lint：go install github.com/golangci/golangci-lint/cmd/golangci-lint@v1.64.8"; exit 1; }
	golangci-lint run --timeout 6m ./...

.PHONY: check-arch
check-arch: ## 架构约束检查（import 边界 / 方言白名单 / pkg 签名快照）
	python3 scripts/check_architecture.py

.PHONY: check-docs
check-docs: ## 校验 README 事实数字（模块/接口/页面）与代码一致
	python3 scripts/check_docs.py

.PHONY: check-coverage
check-coverage: ## 覆盖率棘轮：低于基线即失败（先跑 make cover-unit 生成 coverage.unit.out）
	python3 scripts/check_coverage.py

.PHONY: vuln
vuln: ## 依赖漏洞扫描（govulncheck，需 go install golang.org/x/vuln/cmd/govulncheck@v1.11.0）
	@command -v govulncheck >/dev/null 2>&1 || { echo "缺少 govulncheck：go install golang.org/x/vuln/cmd/govulncheck@v1.11.0"; exit 1; }
	govulncheck ./...

# -coverpkg 必须显式列出：不带它时 coverprofile 只统计被测包自身，test/ 里起完整
# 应用产生的跨包调用全被记成 0%，bootstrap/router/database 会长期显示「零覆盖」，
# 让人误判成没测过。代价是编译时 instrument 全部内部包，跑得慢一些。
COVER_PKGS = ./internal/...,./pkg/...

.PHONY: cover
cover: ## 后端覆盖率（含 test/ 集成；coverage.out）
	go test -count=1 -coverpkg=$(COVER_PKGS) -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

.PHONY: cover-unit
cover-unit: ## 后端单元测试覆盖率（不含 test/，与 make verify 同口径）
	go test -count=1 -coverpkg=$(COVER_PKGS) -coverprofile=coverage.unit.out $$(go list ./... | grep -v '/test$$')
	go tool cover -func=coverage.unit.out | tail -1

.PHONY: bench
bench: ## 运行基准测试
	go test -run '^$$' -bench . -benchmem ./...

.PHONY: web-deps
web-deps: ## 安装前端依赖
	@command -v $(PNPM) >/dev/null 2>&1 || { echo "缺少 pnpm：npm i -g pnpm"; exit 1; }
	cd $(WEB_DIR) && $(PNPM) install

.PHONY: web
# 前端清单只有一个来源：产品二进制自己报的模块集。
#   go run ./cmd/tenon-base -print-modules  →  base 产品编译进来的模块名
# PRODUCT 为空时按默认产品（cmd/tenon）的清单构建：它才是 `make run` /
# `make build` 实际运行的二进制。若这里用"全部可装配模块"，默认二进制启动
# 自检会发现前端多出 cnauth/recharge 页面而拒绝启动。
FRONT_MODULES = $(if $(strip $(PRODUCT)),$(shell go run ./cmd/$(PRODUCT) -print-modules),$(shell go run ./cmd/tenon -print-modules))

# 全部可装配模块名，供前端校验"这个前端模块在后端真的存在"。
# 只算一次：$(shell) 在赋值时求值，下面的两个目标共用结果。
ALL_MODULES = $(shell go run ./cmd/modlist -names)

# 后端模块结构（菜单路径、权限点），供前端校验"菜单有页面、权限点声明过"。
# 落到 web/.cache/ 而不是仓库里：它是构建中间产物，不该被 review 或提交。
BACKEND_MODEL = $(WEB_DIR)/.cache/module-model.json

.PHONY: backend-model
backend-model: ## 导出后端模块结构（菜单/权限点）供前端校验
	@mkdir -p $(dir $(BACKEND_MODEL))
	@go run ./cmd/modlist -json $(BACKEND_MODEL)

web: backend-model ## 构建前端产物到 web/dist（PRODUCT 非空时按该产品的模块集裁剪页面）
	@command -v $(PNPM) >/dev/null 2>&1 || { echo "缺少 pnpm：npm i -g pnpm"; exit 1; }
	cd $(WEB_DIR) && $(PNPM) install --frozen-lockfile
	@test -n "$(strip $(PRODUCT))" && echo "前端按产品 $(PRODUCT) 裁剪：$(FRONT_MODULES)" || echo "前端按默认产品全量构建：$(words $(FRONT_MODULES)) 个模块"
	@# 页面调用的接口，其模块必须在装配清单里。全量构建也会给出完整清单。
	cd $(WEB_DIR) && MODULES="$(FRONT_MODULES)" MODULE_NAMES="$(ALL_MODULES)" BACKEND_MODEL="$(abspath $(BACKEND_MODEL))" node scripts/check-module-deps.mjs
	cd $(WEB_DIR) && VITE_MODULES="$(FRONT_MODULES)" VITE_PRODUCT="$(PRODUCT)" $(PNPM) build
	@# vite 的 emptyOutDir 会删掉占位文件；补回来，保证新克隆/清理后 embed 仍可编译。
	touch $(WEB_DIR)/dist/.gitkeep

.PHONY: check-web-deps
check-web-deps: backend-model ## 校验前端模块名/菜单路径/权限点/接口依赖与后端一致
	cd $(WEB_DIR) && MODULE_NAMES="$(ALL_MODULES)" BACKEND_MODEL="$(abspath $(BACKEND_MODEL))" node scripts/check-module-deps.mjs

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
	@for p in $(CMDS); do \
		go run ./cmd/$$p -check-modules || exit 1; \
	done

.PHONY: build-products
build-products: ## 编译全部产品（不做前端裁剪，供 CI 快速确认都能编译）
	@mkdir -p $(BIN_DIR)
	@for p in $(CMDS); do \
		CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/$$p ./cmd/$$p || exit 1; \
		echo "已生成 $(BIN_DIR)/$$p"; \
	done

.PHONY: dist
dist: $(addprefix dist-,$(PRODUCTS)) ## 构建全部产品（各自裁剪前端，产物 bin/<产品>）

# 通用产品构建规则：make dist-base / dist-gov / dist-msg / dist-tenon。
# 产品由 distribution 包与 cmd 入口定义，这里只做"前端按该产品裁剪 → 打包 → 恢复全量"。
#
# web/dist 是所有产品共用的构建目录，而 go build 会把当时目录里的内容嵌进二进制。
# 因此这一整段必须串行：拿锁 → 裁前端 → 编译 → 恢复全量，中间不能让另一个产品插进来。
# 锁在 scripts/build_product.py 里用 fcntl.flock 实现：进程退出自动释放，不留脏锁。
dist-%: ## 构建指定产品：make dist-base
	@python3 scripts/build_product.py --product $* --cmd $(if $(filter tenon,$*),tenon,tenon-$*) --ldflags "$(LDFLAGS)"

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
verify: lint vet check-arch check-docs check-web-deps check-dist test-unit test-integration test-web ## 快速校验：静态检查 + 架构约束 + 文档数字 + 前端依赖 + 产品闭包 + 单测 + 集成 + 前端测试
	@echo "快速校验通过。提交前还需要 make verify-full（含 race 全量与覆盖率棘轮）。"

.PHONY: verify-full
verify-full: lint vet check-arch check-docs check-web-deps check-dist test test-web-cover cover-unit check-coverage ## 完整校验：全部测试（含 race + 集成）+ 覆盖率棘轮

.PHONY: clean
clean: ## 清理构建产物
	rm -rf $(BIN_DIR) coverage.out $(WEB_DIR)/dist
	@mkdir -p $(WEB_DIR)/dist && touch $(WEB_DIR)/dist/.gitkeep
