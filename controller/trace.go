package controller

import (
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// GetTraces 返回请求追踪列表。
//
// 只查主库元数据，不碰报文：报文在 ClickHouse，跨库 join 不可行，
// 列表页也不需要 MB 级 body。
func GetTraces(c *gin.Context) {
	page := common.GetPageQuery(c)
	if page.Page < 1 || page.PageSize < 1 || page.Page > 100000000 {
		common.ApiErrorMsg(c, "Invalid trace pagination")
		return
	}
	if page.PageSize > 200 {
		page.PageSize = 200
	}

	filter := model.TraceFilter{
		RequestId:   c.Query("request_id"),
		ModelName:   c.Query("model"),
		Status:      c.Query("status"),
		RequestPath: c.Query("path"),
	}
	if raw := c.Query("user_id"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			common.ApiErrorMsg(c, "Invalid user_id")
			return
		}
		filter.UserId = value
	}
	if raw := c.Query("token_id"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			common.ApiErrorMsg(c, "Invalid token_id")
			return
		}
		filter.TokenId = value
	}
	if raw := c.Query("channel_id"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			common.ApiErrorMsg(c, "Invalid channel_id")
			return
		}
		filter.ChannelId = value
	}
	if raw := c.Query("has_retry"); raw == "true" || raw == "false" {
		hasRetry := raw == "true"
		filter.HasRetry = &hasRetry
	}
	for name, target := range map[string]*int64{"start_time": &filter.StartTime, "end_time": &filter.EndTime} {
		if raw := c.Query(name); raw != "" {
			parsed, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || parsed < 0 {
				common.ApiErrorMsg(c, "Invalid trace time range")
				return
			}
			*target = parsed
		}
	}
	if filter.EndTime > 0 && filter.EndTime < filter.StartTime {
		common.ApiErrorMsg(c, "Invalid trace time range")
		return
	}

	traces, total, err := model.ListTraces(filter, page.GetStartIdx(), page.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	page.SetItems(traces)
	page.SetTotal(int(total))
	common.ApiSuccess(c, page)
}

// GetTraceStats 返回列表页顶部的聚合概览。
func GetTraceStats(c *gin.Context) {
	filter := model.TraceFilter{ModelName: c.Query("model"), Status: c.Query("status")}
	for name, target := range map[string]*int64{"start_time": &filter.StartTime, "end_time": &filter.EndTime} {
		if raw := c.Query(name); raw != "" {
			if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed >= 0 {
				*target = parsed
			}
		}
	}
	stats, err := model.GetTraceStats(filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, stats)
}

// traceDetail 把一次请求的全部信息一次返回：详情页要同时展示概览、
// 重试链、时间线与报文清单，分成四个请求只会让首屏更慢。
type traceDetail struct {
	Trace    *model.RequestTrace      `json:"trace"`
	Attempts []model.RelayAttempt     `json:"attempts"`
	Events   []model.TraceEvent       `json:"events"`
	Payloads []model.TracePayloadMeta `json:"payloads"`
}

// GetTraceDetail 返回一次请求的追踪详情。
func GetTraceDetail(c *gin.Context) {
	requestId := c.Param("request_id")
	if requestId == "" {
		common.ApiErrorMsg(c, "request_id is required")
		return
	}
	trace, err := model.GetTrace(requestId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	attempts, err := model.GetTraceAttempts(requestId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	events, err := model.GetTraceEvents(requestId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// 报文在另一个库，失败只降级为「采集不可用」，不影响元数据展示。
	payloads, payloadErr := model.GetTracePayloads(requestId)
	if payloadErr != nil {
		payloads = []model.TracePayloadMeta{}
		common.SysError(common.LogText("failed to load trace payloads: %s", payloadErr.Error()))
	}
	common.ApiSuccess(c, traceDetail{
		Trace:    trace,
		Attempts: attempts,
		Events:   events,
		Payloads: payloads,
	})
}

// GetTracePayload 读取一条报文正文。
//
// 管理员可读到任意用户的 prompt，属于敏感操作，每次读取都落一条审计：
// 这是唯一的追溯依据，成本极低。
func GetTracePayload(c *gin.Context) {
	requestId := c.Param("request_id")
	payloadType := c.Query("type")
	if requestId == "" || payloadType == "" {
		common.ApiErrorMsg(c, "request_id and type are required")
		return
	}
	attemptNo := 0
	if raw := c.Query("attempt_no"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			common.ApiErrorMsg(c, "Invalid attempt_no")
			return
		}
		attemptNo = parsed
	}

	payload, err := model.GetTracePayload(requestId, attemptNo, payloadType)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "trace.payload_view", map[string]any{
		"request_id":   requestId,
		"payload_type": payloadType,
		"attempt_no":   attemptNo,
	})
	common.ApiSuccess(c, gin.H{
		"request_id":   payload.RequestId,
		"attempt_no":   payload.AttemptNo,
		"payload_type": payload.PayloadType,
		"headers":      payload.Headers,
		"content_type": payload.ContentType,
		"body":         string(payload.Body),
		"body_size":    payload.BodySize,
		"body_sha256":  payload.BodySha256,
		"truncated":    payload.Truncated,
		"created_at":   payload.CreatedAt,
	})
}
