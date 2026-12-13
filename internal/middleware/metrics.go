package middleware

import (
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/MITEZ360/tenon/pkg/telemetry"
)

// Metrics 采集 HTTP 指标。route 使用注册模板而非原始路径，避免标签基数爆炸。
func Metrics() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		telemetry.IncInflight()
		defer telemetry.DecInflight()

		c.Next()

		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}
		status := strconv.Itoa(c.Writer.Status())
		telemetry.ObserveHTTP(c.Request.Method, route, status, time.Since(start))
	}
}

// MetricsHandler 暴露 Prometheus 抓取端点，token 非空时需要 Bearer 校验。
func MetricsHandler(token string) gin.HandlerFunc {
	h := promhttp.Handler()
	return func(c *gin.Context) {
		if token != "" && c.GetHeader("Authorization") != "Bearer "+token {
			c.String(401, "unauthorized")
			c.Abort()
			return
		}
		h.ServeHTTP(c.Writer, c.Request)
	}
}

// ObserveBusiness 记录业务操作结果，供自定义指标面板使用。
func ObserveBusiness(module, result string) {
	telemetry.ObserveBusiness(module, result)
}
