package model

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

// TraceFilter 是追踪列表的过滤条件。
//
// 列表查询不 join 报文：报文在日志库（ClickHouse），跨库 join 不可行，
// 也不该为了列表把 MB 级 body 拉出来。
type TraceFilter struct {
	RequestId   string
	UserId      int
	TokenId     int
	ModelName   string
	Status      string
	ChannelId   int
	HasRetry    *bool
	StartTime   int64
	EndTime     int64
	OnlyFailed  bool
	RequestPath string
}

func (f TraceFilter) apply(query *gorm.DB) *gorm.DB {
	if f.RequestId != "" {
		query = query.Where("request_id = ?", f.RequestId)
	}
	if f.UserId > 0 {
		query = query.Where("user_id = ?", f.UserId)
	}
	if f.TokenId > 0 {
		query = query.Where("token_id = ?", f.TokenId)
	}
	if f.ModelName != "" {
		query = query.Where("model_name = ?", f.ModelName)
	}
	if f.Status != "" {
		query = query.Where("status = ?", f.Status)
	}
	if f.OnlyFailed {
		query = query.Where("status IN ?", []string{"failed", "partial", "cancelled"})
	}
	if f.RequestPath != "" {
		query = query.Where("request_path = ?", f.RequestPath)
	}
	if f.ChannelId > 0 {
		query = query.Where(
			"EXISTS (SELECT 1 FROM request_attempts a WHERE a.request_id = request_traces.request_id AND a.channel_id = ?)",
			f.ChannelId,
		)
	}
	if f.HasRetry != nil {
		if *f.HasRetry {
			query = query.Where("attempt_count > 1")
		} else {
			query = query.Where("attempt_count <= 1")
		}
	}
	if f.StartTime > 0 {
		query = query.Where("created_at >= ?", f.StartTime)
	}
	if f.EndTime > 0 {
		query = query.Where("created_at <= ?", f.EndTime)
	}
	return query
}

// ListTraces 返回一页追踪记录与总数。
func ListTraces(filter TraceFilter, offset, limit int) ([]RequestTrace, int64, error) {
	var total int64
	if err := filter.apply(DB.Model(&RequestTrace{})).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []RequestTrace{}, 0, nil
	}
	traces := make([]RequestTrace, 0, limit)
	err := filter.apply(DB.Model(&RequestTrace{})).
		Order("created_at DESC").
		Order("request_id DESC").
		Offset(offset).
		Limit(limit).
		Find(&traces).Error
	return traces, total, err
}

// GetTrace 按 request_id 取追踪主记录。
func GetTrace(requestId string) (*RequestTrace, error) {
	var trace RequestTrace
	err := DB.Where("request_id = ?", requestId).Take(&trace).Error
	if err != nil {
		return nil, err
	}
	return &trace, nil
}

// GetTraceAttempts 按 attempt_no 升序返回一次请求的全部上游调用。
func GetTraceAttempts(requestId string) ([]RelayAttempt, error) {
	attempts := make([]RelayAttempt, 0, 4)
	err := DB.Where("request_id = ?", requestId).Order("attempt_no ASC").Find(&attempts).Error
	return attempts, err
}

// GetTraceEvents 按 seq 升序返回时间线。
func GetTraceEvents(requestId string) ([]TraceEvent, error) {
	events := make([]TraceEvent, 0, 16)
	err := DB.Where("request_id = ?", requestId).Order("seq ASC").Find(&events).Error
	return events, err
}

// TracePayloadMeta 是报文列表项：不含 body，避免详情页一次拉走几 MB。
type TracePayloadMeta struct {
	RequestId   string `json:"request_id"`
	AttemptNo   int    `json:"attempt_no"`
	PayloadType string `json:"payload_type"`
	Headers     string `json:"headers"`
	ContentType string `json:"content_type"`
	BodySize    int64  `json:"body_size"`
	BodySha256  string `json:"body_sha256"`
	Truncated   bool   `json:"truncated"`
	CreatedAt   int64  `json:"created_at"`
}

type chPayloadMetaRow struct {
	RequestId   string
	AttemptNo   int32
	PayloadType string
	Headers     string
	ContentType string
	BodySize    int64
	BodySha256  string
	Truncated   uint8
	CreatedAt   int64
}

type pgPayloadMetaRow struct {
	RequestId   string
	AttemptNo   int
	PayloadType string
	Headers     string
	ContentType string
	BodySize    int64
	BodySha256  string
	Truncated   bool
	CreatedAt   int64
}

// GetTracePayloads 返回一次请求的全部报文元信息。
//
// ClickHouse 没有唯一约束，重复写入靠查询侧 `LIMIT 1 BY` 去重；
// 不用 FINAL，那会把整个分区的合并压到查询路径上。
func GetTracePayloads(requestId string) ([]TracePayloadMeta, error) {
	if LOG_DB == nil {
		return []TracePayloadMeta{}, nil
	}
	const columns = `request_id, attempt_no, payload_type, headers, content_type, body_size, body_sha256, truncated, created_at`

	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		rows := make([]chPayloadMetaRow, 0, 8)
		err := LOG_DB.Raw(fmt.Sprintf(
			`SELECT %s FROM request_trace_payloads WHERE request_id = ? LIMIT 1 BY attempt_no, payload_type`,
			columns), requestId).Scan(&rows).Error
		if err != nil {
			return nil, err
		}
		metas := make([]TracePayloadMeta, 0, len(rows))
		for _, row := range rows {
			metas = append(metas, TracePayloadMeta{
				RequestId:   row.RequestId,
				AttemptNo:   int(row.AttemptNo),
				PayloadType: row.PayloadType,
				Headers:     row.Headers,
				ContentType: row.ContentType,
				BodySize:    row.BodySize,
				BodySha256:  row.BodySha256,
				Truncated:   row.Truncated == 1,
				CreatedAt:   row.CreatedAt,
			})
		}
		sortPayloadMetas(metas)
		return metas, nil
	}

	rows := make([]pgPayloadMetaRow, 0, 8)
	err := LOG_DB.Raw(fmt.Sprintf(
		`SELECT %s FROM request_trace_payloads WHERE request_id = ? ORDER BY attempt_no, payload_type`,
		columns), requestId).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	metas := make([]TracePayloadMeta, 0, len(rows))
	for _, row := range rows {
		metas = append(metas, TracePayloadMeta{
			RequestId:   row.RequestId,
			AttemptNo:   row.AttemptNo,
			PayloadType: row.PayloadType,
			Headers:     row.Headers,
			ContentType: row.ContentType,
			BodySize:    row.BodySize,
			BodySha256:  row.BodySha256,
			Truncated:   row.Truncated,
			CreatedAt:   row.CreatedAt,
		})
	}
	sortPayloadMetas(metas)
	return metas, nil
}

// sortPayloadMetas 固定输出顺序：请求级报文在前，其余按 attempt 递增。
func sortPayloadMetas(metas []TracePayloadMeta) {
	order := map[string]int{
		PayloadTypeClientRequest:    0,
		PayloadTypeUpstreamRequest:  1,
		PayloadTypeUpstreamResponse: 2,
		PayloadTypeClientResponse:   3,
	}
	rank := func(meta TracePayloadMeta) int {
		if value, ok := order[meta.PayloadType]; ok {
			return value
		}
		return 99
	}
	for i := 1; i < len(metas); i++ {
		for j := i; j > 0; j-- {
			left, right := metas[j-1], metas[j]
			if rank(left) < rank(right) || (rank(left) == rank(right) && left.AttemptNo <= right.AttemptNo) {
				break
			}
			metas[j-1], metas[j] = metas[j], metas[j-1]
		}
	}
}

// 报文类型常量与 trace 包保持一致。这里单独定义是为了避免 model → trace
// 的反向依赖（trace 已经 import model）。
const (
	PayloadTypeClientRequest    = "client_request"
	PayloadTypeUpstreamRequest  = "upstream_request"
	PayloadTypeUpstreamResponse = "upstream_response"
	PayloadTypeClientResponse   = "client_response"
)

// chPayloadRow 是 ClickHouse 的整行。CH 没有 BOOLEAN，truncated 用 UInt8；
// 用结构体 Scan 而不是逐列 Scan，避免驱动对 int32/uint8 的类型推断差异。
type chPayloadRow struct {
	RequestId   string
	AttemptNo   int32
	PayloadType string
	Headers     string
	Body        string
	ContentType string
	BodySize    int64
	BodySha256  string
	Truncated   uint8
	CreatedAt   int64
}

// GetTracePayload 按需读取一条报文正文。单次点查，不做列表 join。
func GetTracePayload(requestId string, attemptNo int, payloadType string) (*TracePayload, error) {
	if LOG_DB == nil {
		return nil, gorm.ErrRecordNotFound
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		row := chPayloadRow{}
		err := LOG_DB.Raw(`SELECT request_id, attempt_no, payload_type, headers, body, content_type,
			body_size, body_sha256, truncated, created_at
			FROM request_trace_payloads
			WHERE request_id = ? AND attempt_no = ? AND payload_type = ?
			LIMIT 1`, requestId, attemptNo, payloadType).Scan(&row).Error
		if err != nil {
			return nil, err
		}
		if row.RequestId == "" {
			return nil, gorm.ErrRecordNotFound
		}
		return &TracePayload{
			RequestId:   row.RequestId,
			AttemptNo:   int(row.AttemptNo),
			PayloadType: row.PayloadType,
			Headers:     row.Headers,
			Body:        []byte(row.Body),
			ContentType: row.ContentType,
			BodySize:    row.BodySize,
			BodySha256:  row.BodySha256,
			Truncated:   row.Truncated == 1,
			CreatedAt:   row.CreatedAt,
		}, nil
	}

	payload := &TracePayload{}
	err := LOG_DB.Raw(`SELECT request_id, attempt_no, payload_type, headers, body, content_type,
		body_size, body_sha256, truncated, created_at
		FROM request_trace_payloads
		WHERE request_id = ? AND attempt_no = ? AND payload_type = ?
		LIMIT 1`, requestId, attemptNo, payloadType).Scan(payload).Error
	if err != nil {
		return nil, err
	}
	if payload.RequestId == "" {
		return nil, gorm.ErrRecordNotFound
	}
	return payload, nil
}

// TraceStats 是列表页顶部的聚合概览。
type TraceStats struct {
	Total     int64 `json:"total"`
	Failed    int64 `json:"failed"`
	Retried   int64 `json:"retried"`
	AvgCostMs int64 `json:"avg_cost_ms"`
}

// GetTraceStats 统计最近一段时间内的总量、失败、重试与平均耗时。
//
// 追踪表只在 PostgreSQL 建，这里用 PG 的 FILTER 聚合语法是安全的。
func GetTraceStats(filter TraceFilter) (*TraceStats, error) {
	stats := &TraceStats{}
	row := filter.apply(DB.Model(&RequestTrace{})).
		Select(`COUNT(*) AS total,
			COUNT(*) FILTER (WHERE status IN ('failed','partial','cancelled')) AS failed,
			COUNT(*) FILTER (WHERE attempt_count > 1) AS retried,
			COALESCE(AVG(duration_ms), 0)::BIGINT AS avg_cost_ms`).
		Row()
	if err := row.Scan(&stats.Total, &stats.Failed, &stats.Retried, &stats.AvgCostMs); err != nil {
		return nil, err
	}
	return stats, nil
}
