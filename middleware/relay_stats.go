package middleware

import (
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"

	. "github.com/lee-ext/go-extend/ext"
)

const relayStatsBatchSize = 350 //111

var relayStatsSender = func() Sender[model.RelayStatsRecord] {
	var sx, rx = Chan_[model.RelayStatsRecord](4096).Split()
	LaunchSturdy(func() {
		for it := range rx {
			opt := Some(it)
			batch := Vec_[model.RelayStatsRecord](relayStatsBatchSize)
			count := 0

			for count < relayStatsBatchSize {
				if opt.IsNone() {
					opt = rx.TryRecv().ToOpt()
				}
				if r, b := opt.Take().D(); b {
					batch.Append(r)
					count++
				} else {
					break
				}
			}
			if err := model.WriteRelayStatsBatch(batch); err != nil {
				common.SysError(common.LogText("failed to flush relay stats batch: %s", err.Error()))
			}
		}
	}, func(a any) {
		switch e := a.(type) {
		case error:
			common.SysError(common.LogText("relay stats actor panic: %v", e))
		}
	})
	return sx
}()

// RelayStatsMiddleware 在请求结束后按最终结果记录一次统计，供后续按用户/模型
// 查看报错次数、报错率以及按 HTTP 错误状态码查看明细。
//
// 需要挂在 SetRelayRouter 顶部（StatsMiddleware 之后），利用 c.Next() 之后
// 读取 c.Writer.Status() 得到最终返回给客户端的状态码。
func RelayStatsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		// 只统计 relay 流量。本中间件挂在全局引擎上，前端页面（NoRoute）
		// 与控制台 API 都会经过它；若不过滤，刷新一次页面就会被记成一次
		// 请求，污染报错统计口径。所有 relay 路由组都带 RouteTag("relay")。
		if c.GetString(RouteTagKey) != "relay" {
			return
		}
		status := relayStatsFinalStatus(c)
		now := time.Now()
		minute := time.Date(now.Year(), now.Month(), now.Day(),
			now.Hour(), now.Minute(), 0, 0, now.Location()).UnixMilli()
		// 队列满时 TrySend 返回 false，直接丢弃本次记录，不阻塞网关请求。
		relayStatsSender.TrySend(model.RelayStatsRecord{
			RequestId:  c.GetString(common.RequestIdKey),
			BucketTs:   minute,
			UserId:     c.GetInt("id"),
			ModelName:  c.GetString("original_model"),
			HttpStatus: status,
			// 报错按 HTTP 错误状态码（4xx/5xx）判定，与看板的状态码明细口径一致。
			IsError: status >= http.StatusBadRequest,
		})
	}
}

// relayStatsFinalStatus 返回最终统计用的状态码。SSE 流式场景下响应头可能已以
// 200 发出，随后才在流中失败；此时 controller 会把最终错误状态码回填到
// StreamStatus，用它覆盖 c.Writer.Status() 的 200，避免流式报错统计成成功。
func relayStatsFinalStatus(c *gin.Context) int {
	status := c.Writer.Status()
	streamStatus, _ := common.GetContextKeyType[*relaycommon.StreamStatus](c, constant.ContextKeyResponseStreamStatus)
	if outcome := streamStatus.OutcomeSnapshot(); outcome.Response == relaycommon.ResponseOutcomeFailed && outcome.ErrorStatus != 0 {
		status = outcome.ErrorStatus
	}
	return status
}
