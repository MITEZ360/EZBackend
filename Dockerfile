# ============================================================================
# 三阶段构建：
#   1. web      —— Node 仅在构建期使用，产出静态文件
#   2. builder  —— 编译 Go 静态二进制，并把前端产物一并嵌入
#   3. runtime  —— 仅含二进制与证书，不含 Node
# ============================================================================
FROM node:22-alpine AS web

WORKDIR /web

RUN corepack enable
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile

COPY web/ ./
RUN pnpm build

# ---------------------------------------------------------------------------
FROM golang:1.26-alpine AS builder

ARG VERSION=1.0.0
ARG COMMIT=dev
ARG BUILD_TIME=unknown

ENV GOPROXY=https://goproxy.cn,direct \
    GOSUMDB=off \
    CGO_ENABLED=0

WORKDIR /src
# 先复制依赖清单，利用镜像层缓存加速重复构建
COPY go.mod go.sum ./
RUN go mod download

COPY . .
COPY --from=web /web/dist ./web/dist

RUN go build -trimpath \
    -ldflags "-s -w \
      -X github.com/MITEZ360/tenon/pkg/version.Version=${VERSION} \
      -X github.com/MITEZ360/tenon/pkg/version.Commit=${COMMIT} \
      -X github.com/MITEZ360/tenon/pkg/version.BuildTime=${BUILD_TIME}" \
    -o /out/tenon ./cmd/tenon

# ---------------------------------------------------------------------------
FROM alpine:3.20

RUN apk add --no-cache ca-certificates tzdata wget && \
    addgroup -g 10001 -S tenon && adduser -u 10001 -S tenon -G tenon

ENV TZ=Asia/Shanghai

WORKDIR /app
COPY --from=builder /out/tenon /app/tenon
COPY configs/config.yaml /app/configs/config.yaml

# 不建 /app/logs：容器形态的日志出口是 stdout，由运行时日志驱动交给采集端。
# 落盘会让日志留在容器或匿名卷里，节点级采集器读不到，Pod 删除即丢。
RUN mkdir -p /app/data /app/data/uploads && chown -R tenon:tenon /app
USER tenon

EXPOSE 9000
VOLUME ["/app/data"]

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -qO- http://127.0.0.1:9000/healthz || exit 1

ENTRYPOINT ["/app/tenon"]
CMD ["-config", "/app/configs/config.yaml"]
