package model

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm/clause"
)

// TracePayload 是一次请求中某一方向 HTTP 报文的原始内容。
//
// AttemptNo 为 0 表示请求级报文（client_request / client_response）。
// 用 0 而不是 NULL：PostgreSQL 中 NULL 不参与唯一约束，用 NULL 会让
// 重复写入拦不住。
//
// 报文优先写入 ClickHouse 日志库；日志库未配置 ClickHouse 时回落主库，
// 由 MigrateTracePayloads 与 InsertTracePayloads 分支处理。
type TracePayload struct {
	Id          int64  `gorm:"primaryKey" json:"id"`
	RequestId   string `gorm:"size:64" json:"request_id"`
	AttemptNo   int    `json:"attempt_no"`
	PayloadType string `gorm:"size:32" json:"payload_type"`
	Headers     string `json:"headers"`
	Body        []byte `json:"body"`
	ContentType string `gorm:"size:128" json:"content_type"`
	BodySize    int64  `json:"body_size"`
	BodySha256  string `gorm:"size:64" json:"body_sha256"`
	Truncated   bool   `json:"truncated"`
	CreatedAt   int64  `json:"created_at"`
}

func (TracePayload) TableName() string { return "request_trace_payloads" }

const tracePayloadPostgresDDL = `
CREATE TABLE IF NOT EXISTS request_trace_payloads (
    id           BIGSERIAL    PRIMARY KEY,
    request_id   VARCHAR(64)  NOT NULL,
    attempt_no   INT          NOT NULL DEFAULT 0,
    payload_type VARCHAR(32)  NOT NULL,
    headers      TEXT         NOT NULL DEFAULT '',
    body         BYTEA,
    content_type VARCHAR(128) NOT NULL DEFAULT '',
    body_size    BIGINT       NOT NULL DEFAULT 0,
    body_sha256  VARCHAR(64)  NOT NULL DEFAULT '',
    truncated    BOOLEAN      NOT NULL DEFAULT false,
    created_at   BIGINT       NOT NULL DEFAULT 0,
    UNIQUE (request_id, attempt_no, payload_type)
)`

// ClickHouse 版本：按天分区，按请求主键前缀排序。
//
// ORDER BY 不用 (created_at, request_id)：报文查询是「按 request_id 取全部
// 报文」，按时间排序会把同一次请求的多条报文打散到不同位置。
// created_at 是毫秒，toDateTime 需要秒，因此除以 1000。
const tracePayloadClickHouseDDL = `
CREATE TABLE IF NOT EXISTS request_trace_payloads (
    request_id   String,
    attempt_no   Int32,
    payload_type LowCardinality(String),
    headers      String,
    body         String,
    content_type String,
    body_size    Int64,
    body_sha256  String,
    truncated    UInt8,
    created_at   Int64
)
ENGINE = MergeTree()
PARTITION BY toYYYYMMDD(toDateTime(intDiv(created_at, 1000)))
ORDER BY (request_id, attempt_no, payload_type)
TTL toDateTime(intDiv(created_at, 1000)) + INTERVAL 7 DAY`

// chTracePayload 是 ClickHouse 写入行。CH 没有 BOOLEAN，用 UInt8 承载；
// GORM 的 CH 驱动不会替调用方做 bool → UInt8 转换，因此单独定义行结构。
type chTracePayload struct {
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

func (chTracePayload) TableName() string { return "request_trace_payloads" }

// MigrateTracePayloads 建报文表。日志库是 ClickHouse 时用 MergeTree DDL，
// 否则回落到主库（PostgreSQL）的 BYTEA 表。
func MigrateTracePayloads() error {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return LOG_DB.Exec(tracePayloadClickHouseDDL).Error
	}
	if !common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		return nil
	}
	if err := LOG_DB.Exec(tracePayloadPostgresDDL).Error; err != nil {
		return fmt.Errorf("migrate request trace payloads: %w", err)
	}
	// 报文里占比最大的是 base64 图片和 gzip 内容，本身已压缩。
	// TOAST 默认会再压一遍，纯属浪费 CPU，设为 EXTERNAL 直接外置存储。
	return LOG_DB.Exec(`ALTER TABLE request_trace_payloads ALTER COLUMN body SET STORAGE EXTERNAL`).Error
}

// InsertTracePayloads 批量写入报文。
//
// ClickHouse 没有 ON CONFLICT，重复写入由查询侧的
// LIMIT 1 BY request_id, attempt_no, payload_type 去重；主库分支用
// ON CONFLICT DO NOTHING 保证幂等。
func InsertTracePayloads(payloads []TracePayload) error {
	if len(payloads) == 0 || LOG_DB == nil {
		return nil
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		rows := make([]chTracePayload, 0, len(payloads))
		for _, p := range payloads {
			rows = append(rows, chTracePayload{
				RequestId:   p.RequestId,
				AttemptNo:   int32(p.AttemptNo),
				PayloadType: p.PayloadType,
				Headers:     p.Headers,
				Body:        string(p.Body),
				ContentType: p.ContentType,
				BodySize:    p.BodySize,
				BodySha256:  p.BodySha256,
				Truncated:   boolToUint8(p.Truncated),
				CreatedAt:   p.CreatedAt,
			})
		}
		return LOG_DB.Table("request_trace_payloads").CreateInBatches(rows, 200).Error
	}
	return LOG_DB.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(payloads, 100).Error
}

func boolToUint8(v bool) uint8 {
	if v {
		return 1
	}
	return 0
}
