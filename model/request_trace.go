package model

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RequestTrace 是一次客户端请求的追踪主记录。
//
// 时间字段统一为 Unix 毫秒，与仓库其它表一致，避免跨库时区转换。
// 追踪表只在 PostgreSQL 主库可用：DDL 直接执行，不走 AutoMigrate，
// 因为共享 AutoMigrate 列表里的表必须同时能在 SQLite 单测环境建表。
//
// 所有 JSON 内容都以 TEXT 保存而不是 JSONB：写入路径不解析报文，
// 存原始文本可以避免驱动层的类型转换，也保留字段顺序。
type RequestTrace struct {
	RequestId     string `gorm:"primaryKey;size:64" json:"request_id"`
	CreatedAt     int64  `json:"created_at"`
	StartedAt     int64  `json:"started_at"`
	FinishedAt    int64  `json:"finished_at"`
	DurationMs    int64  `json:"duration_ms"`
	UserId        int    `json:"user_id"`
	TokenId       int    `json:"token_id"`
	Username      string `gorm:"size:64" json:"username"`
	TokenName     string `gorm:"size:128" json:"token_name"`
	GroupName     string `gorm:"column:group_name;size:64" json:"group"`
	ModelName     string `gorm:"size:128" json:"model_name"`
	UpstreamModel string `gorm:"size:128" json:"upstream_model"`
	RequestMethod string `gorm:"size:16" json:"request_method"`
	RequestPath   string `json:"request_path"`
	ClientIp      string `gorm:"size:64" json:"client_ip"`
	IsStream      bool   `json:"is_stream"`
	Status        string `gorm:"size:16" json:"status"`
	HttpStatus    int    `json:"http_status"`
	AttemptCount  int    `json:"attempt_count"`
	UsedChannels  string `gorm:"size:255" json:"used_channels"`
	BytesIn       int64  `json:"bytes_in"`
	BytesOut      int64  `json:"bytes_out"`
	ErrorCode     string `gorm:"size:64" json:"error_code"`
	ErrorMessage  string `json:"error_message"`
	NodeName      string `gorm:"size:64" json:"node_name"`
}

func (RequestTrace) TableName() string { return "request_traces" }

// RelayAttempt 记录一次真实的上游 HTTP 调用。
//
// AttemptNo 从 0 开始，与 relayInfo.RetryIndex 对齐。不要用自增 Id 代替
// 重试序号：Id 由数据库分配，批量写入时顺序不可靠。
//
// ClientBytesFrom/To 是该次尝试期间写回客户端的字节区间。流式重试时
// 客户端收到的是多次尝试的拼接，只有区间才能把字节归因到具体渠道。
type RelayAttempt struct {
	Id                int64  `gorm:"primaryKey" json:"id"`
	RequestId         string `gorm:"size:64" json:"request_id"`
	AttemptNo         int    `json:"attempt_no"`
	StartedAt         int64  `json:"started_at"`
	FinishedAt        int64  `json:"finished_at"`
	DurationMs        int64  `json:"duration_ms"`
	ChannelId         int    `json:"channel_id"`
	ChannelName       string `gorm:"size:128" json:"channel_name"`
	KeyIndex          int    `json:"key_index"`
	UpstreamMethod    string `gorm:"size:16" json:"upstream_method"`
	UpstreamUrl       string `json:"upstream_url"`
	UpstreamModel     string `gorm:"size:128" json:"upstream_model"`
	UpstreamStatus    int    `json:"upstream_status"`
	UpstreamRequestId string `gorm:"size:256" json:"upstream_request_id"`
	ClientBytesFrom   int64  `json:"client_bytes_from"`
	ClientBytesTo     int64  `json:"client_bytes_to"`
	ErrorCode         string `gorm:"size:64" json:"error_code"`
	ErrorSource       string `gorm:"size:16" json:"error_source"`
	DecisionAction    string `gorm:"size:16" json:"decision_action"`
	DecisionReason    string `gorm:"size:64" json:"decision_reason"`
}

func (RelayAttempt) TableName() string { return "request_attempts" }

// TraceEvent 是请求生命周期中的一个关键事件。
//
// Seq 由 recorder 在单次请求内单调递增，查询按 Seq 排序。不能按自增 Id
// 排序：多个 worker 批量写入时，Id 顺序不等于事件发生顺序。
type TraceEvent struct {
	Id         int64  `gorm:"primaryKey" json:"id"`
	RequestId  string `gorm:"size:64" json:"request_id"`
	Seq        int    `json:"seq"`
	AttemptNo  int    `json:"attempt_no"`
	EventType  string `gorm:"size:64" json:"event_type"`
	EventData  string `json:"event_data"`
	OccurredAt int64  `json:"occurred_at"`
}

func (TraceEvent) TableName() string { return "request_trace_events" }

// TraceRecord 汇总一次请求的全部追踪行，作为落库的最小单元。
//
// Payloads 与其余三张表不同库：元数据进主库，报文进日志库（ClickHouse），
// 因此落库时分成两条路径写入，不共享事务。
type TraceRecord struct {
	Trace    RequestTrace
	Attempts []RelayAttempt
	Events   []TraceEvent
	Payloads []TracePayload
}

const traceTracesDDL = `
CREATE TABLE IF NOT EXISTS request_traces (
    request_id      VARCHAR(64) PRIMARY KEY,
    created_at      BIGINT      NOT NULL DEFAULT 0,
    started_at      BIGINT      NOT NULL DEFAULT 0,
    finished_at     BIGINT      NOT NULL DEFAULT 0,
    duration_ms     BIGINT      NOT NULL DEFAULT 0,
    user_id         BIGINT      NOT NULL DEFAULT 0,
    token_id        BIGINT      NOT NULL DEFAULT 0,
    username        VARCHAR(64) NOT NULL DEFAULT '',
    token_name      VARCHAR(128) NOT NULL DEFAULT '',
    group_name      VARCHAR(64) NOT NULL DEFAULT '',
    model_name      VARCHAR(128) NOT NULL DEFAULT '',
    upstream_model  VARCHAR(128) NOT NULL DEFAULT '',
    request_method  VARCHAR(16) NOT NULL DEFAULT '',
    request_path    TEXT        NOT NULL DEFAULT '',
    client_ip       VARCHAR(64) NOT NULL DEFAULT '',
    is_stream       BOOLEAN     NOT NULL DEFAULT false,
    status          VARCHAR(16) NOT NULL DEFAULT 'success',
    http_status     INT         NOT NULL DEFAULT 0,
    attempt_count   INT         NOT NULL DEFAULT 0,
    used_channels   VARCHAR(255) NOT NULL DEFAULT '',
    bytes_in        BIGINT      NOT NULL DEFAULT 0,
    bytes_out       BIGINT      NOT NULL DEFAULT 0,
    error_code      VARCHAR(64) NOT NULL DEFAULT '',
    error_message   TEXT        NOT NULL DEFAULT '',
    node_name       VARCHAR(64) NOT NULL DEFAULT ''
)`

var traceIndexDDL = []string{
	`CREATE INDEX IF NOT EXISTS idx_traces_created ON request_traces (created_at DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_traces_user_created ON request_traces (user_id, created_at DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_traces_status_created ON request_traces (status, created_at DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_traces_model_created ON request_traces (model_name, created_at DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_traces_retry ON request_traces (created_at DESC) WHERE attempt_count > 1`,
}

const traceAttemptsDDL = `
CREATE TABLE IF NOT EXISTS request_attempts (
    id                  BIGSERIAL    PRIMARY KEY,
    request_id          VARCHAR(64)  NOT NULL,
    attempt_no          INT          NOT NULL,
    started_at          BIGINT       NOT NULL DEFAULT 0,
    finished_at         BIGINT       NOT NULL DEFAULT 0,
    duration_ms         BIGINT       NOT NULL DEFAULT 0,
    channel_id          BIGINT       NOT NULL DEFAULT 0,
    channel_name        VARCHAR(128) NOT NULL DEFAULT '',
    key_index           INT          NOT NULL DEFAULT 0,
    upstream_method     VARCHAR(16)  NOT NULL DEFAULT '',
    upstream_url        TEXT         NOT NULL DEFAULT '',
    upstream_model      VARCHAR(128) NOT NULL DEFAULT '',
    upstream_status     INT          NOT NULL DEFAULT 0,
    upstream_request_id VARCHAR(256) NOT NULL DEFAULT '',
    client_bytes_from   BIGINT       NOT NULL DEFAULT 0,
    client_bytes_to     BIGINT       NOT NULL DEFAULT 0,
    error_code          VARCHAR(64)  NOT NULL DEFAULT '',
    error_source        VARCHAR(16)  NOT NULL DEFAULT '',
    decision_action     VARCHAR(16)  NOT NULL DEFAULT '',
    decision_reason     VARCHAR(64)  NOT NULL DEFAULT '',
    UNIQUE (request_id, attempt_no)
)`

const traceEventsDDL = `
CREATE TABLE IF NOT EXISTS request_trace_events (
    id          BIGSERIAL   PRIMARY KEY,
    request_id  VARCHAR(64) NOT NULL,
    seq         INT         NOT NULL,
    attempt_no  INT         NOT NULL DEFAULT -1,
    event_type  VARCHAR(64) NOT NULL,
    event_data  TEXT        NOT NULL DEFAULT '',
    occurred_at BIGINT      NOT NULL DEFAULT 0,
    UNIQUE (request_id, seq)
)`

// MigrateTraceTables 建追踪表。非 PostgreSQL 环境直接跳过：
// 追踪依赖 PG 原生类型与 ON CONFLICT 语义，其它主库不提供该能力。
func MigrateTraceTables() error {
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		return nil
	}
	for _, stmt := range []string{traceTracesDDL, traceAttemptsDDL, traceEventsDDL} {
		if err := DB.Exec(stmt).Error; err != nil {
			return fmt.Errorf("migrate request trace tables: %w", err)
		}
	}
	for _, stmt := range traceIndexDDL {
		if err := DB.Exec(stmt).Error; err != nil {
			return fmt.Errorf("migrate request trace indexes: %w", err)
		}
	}
	return DB.Exec(`CREATE INDEX IF NOT EXISTS idx_events_request ON request_trace_events (request_id, seq)`).Error
}

// InsertTraceRecords 批量写入一批请求的追踪行。
//
// 使用 ON CONFLICT DO NOTHING：同一请求可能因队列重试被写入两次，
// 主键与 (request_id, attempt_no) 唯一键保证幂等，不需要额外的去重表。
func InsertTraceRecords(records []TraceRecord) error {
	if len(records) == 0 || DB == nil {
		return nil
	}
	traces := make([]RequestTrace, 0, len(records))
	attempts := make([]RelayAttempt, 0, len(records))
	events := make([]TraceEvent, 0, len(records)*4)
	for _, record := range records {
		traces = append(traces, record.Trace)
		attempts = append(attempts, record.Attempts...)
		events = append(events, record.Events...)
	}

	conflict := clause.OnConflict{DoNothing: true}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(conflict).CreateInBatches(traces, 100).Error; err != nil {
			return fmt.Errorf("insert request traces: %w", err)
		}
		if len(attempts) > 0 {
			if err := tx.Clauses(conflict).CreateInBatches(attempts, 200).Error; err != nil {
				return fmt.Errorf("insert request attempts: %w", err)
			}
		}
		if len(events) > 0 {
			if err := tx.Clauses(conflict).CreateInBatches(events, 500).Error; err != nil {
				return fmt.Errorf("insert request trace events: %w", err)
			}
		}
		return nil
	})
}
