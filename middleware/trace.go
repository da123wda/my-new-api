package middleware

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/trace"

	"github.com/gin-gonic/gin"
)

// TraceMiddleware 记录一次 relay 请求的执行过程并异步落库。
//
// 挂在 relay 路由上、RelayStatsMiddleware 之后：writer 包装必须在业务
// 处理之前完成，后续的流保活与请求插件检查会再次包裹 c.Writer，它们都
// 向下委托，因此字节计数不会丢失。
//
// 追踪不可用（非 PostgreSQL 主库或显式关闭）时直接放行，不产生任何开销。
func TraceMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		session := trace.Begin(c)
		if session == nil {
			c.Next()
			return
		}
		c.Writer = trace.WrapWriter(c.Writer, session)
		// 必须在任何请求插件（Ingress）改写请求体之前抓，否则存下来的是
		// 平台改写后的内容，不是客户端原样。
		trace.CaptureClientRequest(c, session)

		c.Next()

		session.Finish(trace.FinalState{
			// 复用统计口径：SSE 已发 200 但流中失败时，用最终错误状态码覆盖。
			HttpStatus:      relayStatsFinalStatus(c),
			IsStream:        common.GetContextKeyBool(c, constant.ContextKeyIsStream),
			UsedChannels:    c.GetStringSlice("use_channel"),
			ClientCancelled: c.Request.Context().Err() != nil,
			ResponseHeader:  c.Writer.Header(),
			// 这些 c.Set 值由 TokenAuth 和模型解析在 c.Next() 期间写入，
			// 必须此刻读取；Begin 时它们还不存在。
			UserId:        c.GetInt("id"),
			TokenId:       c.GetInt("token_id"),
			Username:      c.GetString("username"),
			TokenName:     c.GetString("token_name"),
			GroupName:     c.GetString("group"),
			ModelName:  c.GetString("original_model"),
			RouteTag:   c.GetString(RouteTagKey),
		})
	}
}
