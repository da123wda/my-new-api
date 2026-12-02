package middleware

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/trace"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

// 这些测试用真实 HTTP 请求驱动完整的 relay 中间件链：
//   RequestId -> RelayStatsMiddleware -> TraceMiddleware -> RouteTag -> handler
//
// handler 按 controller/relay.go 的方式调用 trace 埋点，请求结束后轮询
// 异步落库的结果，断言追踪表与统计表都收到了符合口径的数据。
//
// 为了不依赖外部 PostgreSQL（宿主机连不上 compose 内的 5432），测试用
// 隔离的 sqlite 主库并临时把主库类型切成 PostgreSQL 以启用 trace。
// 报文写日志库；LOG_DB 为 nil 时写入路径会跳过，不影响元数据断言。

type traceIntegrationEnv struct {
	db  *gorm.DB
	rid string
}

// setupTraceIntegrationEnv 建立隔离数据库并替换全局状态，返回清理函数。
func setupTraceIntegrationEnv(t *testing.T) *traceIntegrationEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	prevDB := model.DB
	prevMain := common.MainDatabaseType()
	prevLog := common.LogDatabaseType()
	prevSQLite := common.SQLitePath
	prevMaster := common.IsMasterNode
	prevRedis := common.RedisEnabled

	dbPath := filepath.Join(t.TempDir(), "trace-integration.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{
		Logger:         logger.Default.LogMode(logger.Silent),
		NamingStrategy: schema.NamingStrategy{},
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&model.RequestTrace{}, &model.RelayAttempt{}, &model.TraceEvent{},
		&model.APIUserModelMinute{}, &model.APIErrorStatusMinute{},
	))

	model.DB = db
	common.SetMainDatabaseType(common.DatabaseTypePostgreSQL)
	common.SetLogDatabaseType(common.DatabaseTypePostgreSQL)
	common.SQLitePath = dbPath
	common.IsMasterNode = false
	common.RedisEnabled = false

	t.Cleanup(func() {
		model.DB = prevDB
		common.SetDatabaseTypes(prevMain, prevLog)
		common.SQLitePath = prevSQLite
		common.IsMasterNode = prevMaster
		common.RedisEnabled = prevRedis
		sqlDB, _ := db.DB()
		if sqlDB != nil {
			_ = sqlDB.Close()
		}
	})

	return &traceIntegrationEnv{db: db}
}

// relayHandler 描述一次 relay 请求里 controller 会做的事。
type relayHandler struct {
	status      int
	body        string
	attempts    []attemptOutcome
	noteFailure bool
	failureCode string
	usingGroup  string
	modelName   string
	setIdentity bool
}

type attemptOutcome struct {
	channelId    int
	channelName  string
	retryIndex   int
	upstreamCode int
	errorCode    string
	decision     string
	reason       string
}

// newTraceRouter 组装真实中间件链。各 attempt 用 RetryIndex 递增模拟重试循环。
func newTraceRouter(env *traceIntegrationEnv, h relayHandler) *gin.Engine {
	router := gin.New()
	router.Use(RequestId())
	router.Use(RelayStatsMiddleware())
	router.Use(TraceMiddleware())
	router.Use(RouteTag("relay"))

	router.POST("/v1/chat/completions", func(c *gin.Context) {
		if h.setIdentity {
			c.Set("id", 42)
			c.Set("token_id", 7)
			c.Set("username", "alice")
			c.Set("token_name", "default")
			c.Set("group", h.usingGroup)
			c.Set("original_model", h.modelName)
		}

		channels := make([]string, 0, len(h.attempts))
		for _, outcome := range h.attempts {
			channels = append(channels, strconv.Itoa(outcome.channelId))
			info := &relaycommon.RelayInfo{
				RetryIndex:      outcome.retryIndex,
				OriginModelName: h.modelName,
			}
			attempt := trace.BeginAttempt(c, info, outcome.channelId, outcome.channelName, 0)
			attempt.NoteUpstream(http.MethodPost, "https://upstream.example.com/v1/chat/completions")
			attempt.NoteUpstreamResponse(outcome.upstreamCode, "upstream-"+strconv.Itoa(outcome.retryIndex))
			attempt.Finish(outcome.errorCode, "upstream", outcome.decision, outcome.reason)
		}
		c.Set("use_channel", channels)

		if h.noteFailure {
			trace.NoteFailure(c, h.failureCode, "relay failed")
		}
		c.Status(h.status)
		_, _ = c.Writer.WriteString(h.body)
	})
	return router
}

func doRelayRequest(t *testing.T, router *gin.Engine, body string, apiKey string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	rid := rec.Header().Get(common.RequestIdKey)
	require.NotEmpty(t, rid, "request id must be set by RequestId middleware")
	return rid
}

// waitForTrace 轮询等待异步 persister 落库，避免 sleep 固定时长。
func waitForTrace(t *testing.T, requestId string, wantAttempts int) *model.RequestTrace {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		got, err := model.GetTrace(requestId)
		if err == nil && got != nil && got.AttemptCount == wantAttempts {
			return got
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("trace %s with %d attempts was not persisted in time", requestId, wantAttempts)
	return nil
}

func summaryFor(t *testing.T, userID int, modelName string) *model.APIUserModelMinute {
	t.Helper()
	var row model.APIUserModelMinute
	err := model.DB.Where("user_id = ? AND model_name = ?", userID, modelName).First(&row).Error
	if err != nil {
		return nil
	}
	return &row
}

func TestRelayMiddlewareChainSuccess(t *testing.T) {
	env := setupTraceIntegrationEnv(t)
	router := newTraceRouter(env, relayHandler{
		status:      http.StatusOK,
		body:        `{"id":"chatcmpl-1","object":"chat.completion"}`,
		modelName:   "gpt-4o",
		usingGroup:  "default",
		setIdentity: true,
		attempts: []attemptOutcome{{
			channelId: 10, channelName: "channel-a", retryIndex: 0,
			upstreamCode: http.StatusOK, decision: "stop", reason: "request_completed",
		}},
	})

	rid := doRelayRequest(t, router, `{"model":"gpt-4o","messages":[]}`, "sk-test")
	got := waitForTrace(t, rid, 1)

	assert.Equal(t, "success", got.Status)
	assert.Equal(t, http.StatusOK, got.HttpStatus)
	assert.Equal(t, "gpt-4o", got.ModelName)
	assert.Equal(t, "gpt-4o", got.UpstreamModel)
	assert.Equal(t, 42, got.UserId)
	assert.Equal(t, "alice", got.Username)
	assert.Equal(t, "default", got.GroupName)
	assert.Equal(t, "10", got.UsedChannels)
	assert.Greater(t, got.BytesOut, int64(0))

	attempts, err := model.GetTraceAttempts(rid)
	require.NoError(t, err)
	require.Len(t, attempts, 1)
	assert.Equal(t, http.StatusOK, attempts[0].UpstreamStatus)
	assert.Empty(t, attempts[0].ErrorCode)

	events, err := model.GetTraceEvents(rid)
	require.NoError(t, err)
	assert.Contains(t, eventTypes(events), "attempt_succeeded")

	// RelayStats：成功请求汇总 total+1、error+0，且不写错误明细。
	sum := summaryFor(t, 42, "gpt-4o")
	require.NotNil(t, sum)
	assert.Equal(t, int64(1), sum.TotalCount)
	assert.Equal(t, int64(0), sum.ErrorCount)
	var errRows int64
	require.NoError(t, env.db.Model(&model.APIErrorStatusMinute{}).Where("request_id = ?", rid).Count(&errRows).Error)
	assert.Zero(t, errRows)
}

func TestRelayMiddlewareChainUpstreamFailure(t *testing.T) {
	env := setupTraceIntegrationEnv(t)
	router := newTraceRouter(env, relayHandler{
		status:      http.StatusBadGateway,
		body:        `{"error":{"message":"upstream failed"}}`,
		modelName:   "gpt-4o",
		usingGroup:  "default",
		setIdentity: true,
		noteFailure: true,
		failureCode: "upstream_error",
		attempts: []attemptOutcome{{
			channelId: 11, channelName: "channel-bad", retryIndex: 0,
			upstreamCode: http.StatusBadGateway, errorCode: "upstream_error",
			decision: "stop", reason: "max_retries_exceeded",
		}},
	})

	rid := doRelayRequest(t, router, `{"model":"gpt-4o"}`, "sk-test")
	got := waitForTrace(t, rid, 1)

	assert.Equal(t, "failed", got.Status)
	assert.Equal(t, http.StatusBadGateway, got.HttpStatus)
	assert.Equal(t, "upstream_error", got.ErrorCode)

	attempts, err := model.GetTraceAttempts(rid)
	require.NoError(t, err)
	require.Len(t, attempts, 1)
	assert.Equal(t, http.StatusBadGateway, attempts[0].UpstreamStatus)
	assert.Equal(t, "upstream_error", attempts[0].ErrorCode)
	assert.Equal(t, "stop", attempts[0].DecisionAction)

	// RelayStats：失败请求 total+1、error+1，并按最终状态码写明细。
	sum := summaryFor(t, 42, "gpt-4o")
	require.NotNil(t, sum)
	assert.Equal(t, int64(1), sum.TotalCount)
	assert.Equal(t, int64(1), sum.ErrorCount)
	var detail model.APIErrorStatusMinute
	require.NoError(t, env.db.Where("request_id = ?", rid).First(&detail).Error)
	assert.Equal(t, http.StatusBadGateway, detail.HttpStatus)
	assert.Equal(t, 42, detail.UserId)
	assert.Equal(t, "gpt-4o", detail.ModelName)
}

func TestRelayMiddlewareChainRetryThenSuccess(t *testing.T) {
	env := setupTraceIntegrationEnv(t)
	router := newTraceRouter(env, relayHandler{
		status:      http.StatusOK,
		body:        `{"id":"chatcmpl-2","object":"chat.completion"}`,
		modelName:   "gpt-4o",
		usingGroup:  "default",
		setIdentity: true,
		attempts: []attemptOutcome{
			{
				channelId: 10, channelName: "channel-a", retryIndex: 0,
				upstreamCode: http.StatusTooManyRequests, errorCode: "rate_limited",
				decision: "retry", reason: "retry_status_matched",
			},
			{
				channelId: 12, channelName: "channel-b", retryIndex: 1,
				upstreamCode: http.StatusOK, decision: "stop", reason: "request_completed",
			},
		},
	})

	rid := doRelayRequest(t, router, `{"model":"gpt-4o"}`, "sk-test")
	got := waitForTrace(t, rid, 2)

	assert.Equal(t, "success", got.Status, "retry that succeeds must not be marked failed")
	assert.Equal(t, http.StatusOK, got.HttpStatus)
	assert.Equal(t, 2, got.AttemptCount)
	assert.Equal(t, "10->12", got.UsedChannels)

	attempts, err := model.GetTraceAttempts(rid)
	require.NoError(t, err)
	require.Len(t, attempts, 2)
	assert.Equal(t, 0, attempts[0].AttemptNo)
	assert.Equal(t, 1, attempts[1].AttemptNo)
	assert.Equal(t, http.StatusTooManyRequests, attempts[0].UpstreamStatus)
	assert.Equal(t, "retry", attempts[0].DecisionAction)
	assert.Equal(t, http.StatusOK, attempts[1].UpstreamStatus)
	assert.Empty(t, attempts[1].ErrorCode)

	events, err := model.GetTraceEvents(rid)
	require.NoError(t, err)
	types := eventTypes(events)
	assert.Contains(t, types, "retry_decided")
	assert.Contains(t, types, "attempt_failed")
	assert.Contains(t, types, "attempt_succeeded")
	// 事件 seq 必须按插入顺序严格递增。
	for i := 1; i < len(events); i++ {
		assert.Greater(t, events[i].Seq, events[i-1].Seq)
	}

	// RelayStats：重试两次但只记一个客户端请求，且最终成功不算错误。
	sum := summaryFor(t, 42, "gpt-4o")
	require.NotNil(t, sum)
	assert.Equal(t, int64(1), sum.TotalCount, "retry must be counted once")
	assert.Equal(t, int64(0), sum.ErrorCount, "succeeded retry must not count as error")
}

func TestRelayMiddlewareChainAuthRejectedBeforeAttempt(t *testing.T) {
	env := setupTraceIntegrationEnv(t)

	// 鉴权在 controller 之前拒绝：没有 attempt、没有身份，只有最终状态码。
	router := gin.New()
	router.Use(RequestId())
	router.Use(RelayStatsMiddleware())
	router.Use(TraceMiddleware())
	router.Use(RouteTag("relay"))
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		c.Status(http.StatusUnauthorized)
		_, _ = c.Writer.WriteString(`{"error":"invalid api key"}`)
	})

	rid := doRelayRequest(t, router, `{"model":"gpt-4o"}`, "sk-invalid")
	got := waitForTrace(t, rid, 0)

	assert.Equal(t, "failed", got.Status)
	assert.Equal(t, http.StatusUnauthorized, got.HttpStatus)
	assert.Equal(t, 0, got.AttemptCount)

	// 身份解析前的请求 user_id=0、model_name 为空，与统计口径一致。
	sum := summaryFor(t, 0, "")
	require.NotNil(t, sum)
	assert.Equal(t, int64(1), sum.TotalCount)
	assert.Equal(t, int64(1), sum.ErrorCount)
	var detail model.APIErrorStatusMinute
	require.NoError(t, env.db.Where("request_id = ?", rid).First(&detail).Error)
	assert.Equal(t, http.StatusUnauthorized, detail.HttpStatus)
}

func TestRelayMiddlewareChainStreamPartialFailure(t *testing.T) {
	env := setupTraceIntegrationEnv(t)
	router := gin.New()
	router.Use(RequestId())
	router.Use(RelayStatsMiddleware())
	router.Use(TraceMiddleware())
	router.Use(RouteTag("relay"))
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		c.Set("id", 42)
		c.Set("token_id", 7)
		c.Set("original_model", "gpt-4o")
		c.Set("group", "default")
		c.Set("use_channel", []string{"10"})
		common.SetContextKey(c, constant.ContextKeyIsStream, true)

		info := &relaycommon.RelayInfo{RetryIndex: 0, OriginModelName: "gpt-4o"}
		attempt := trace.BeginAttempt(c, info, 10, "channel-a", 0)
		attempt.NoteUpstream(http.MethodPost, "https://upstream.example.com/v1/chat/completions")
		_, _ = c.Writer.WriteString("data: {\"choices\":[]}\n\n")
		attempt.NoteUpstreamResponse(http.StatusBadGateway, "")
		attempt.Finish("upstream_error", "upstream", "stop", "stream_failed")

		// 模拟 SSE 已发 200、流中失败后回填 StreamStatus。
		status := relaycommon.NewStreamStatus()
		status.MarkFailed("upstream_error", "api_error", http.StatusBadGateway)
		common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, status)
	})

	rid := doRelayRequest(t, router, `{"model":"gpt-4o","stream":true}`, "sk-test")
	got := waitForTrace(t, rid, 1)

	assert.Equal(t, "partial", got.Status, "stream that fails after writing bytes must be partial")
	assert.True(t, got.IsStream)
	assert.Equal(t, http.StatusBadGateway, got.HttpStatus,
		"final status must use StreamStatus override, not the 200 already written")

	// RelayStats 也必须用覆盖后的状态码记错误。
	sum := summaryFor(t, 42, "gpt-4o")
	require.NotNil(t, sum)
	assert.Equal(t, int64(1), sum.ErrorCount)
	var detail model.APIErrorStatusMinute
	require.NoError(t, env.db.Where("request_id = ?", rid).First(&detail).Error)
	assert.Equal(t, http.StatusBadGateway, detail.HttpStatus)
}

// TestRelayStatsIgnoresNonRelayRoutes 回归：刷新前端页面（NoRoute, RouteTag=web）
// 和控制台 API（RouteTag=api）都不应计入 relay 统计。这两个请求都经过全局
// 挂载的 RelayStatsMiddleware，若不按 RouteTag 过滤，F5 一次就会让请求数 +1。
func TestRelayStatsIgnoresNonRelayRoutes(t *testing.T) {
	env := setupTraceIntegrationEnv(t)

	router := gin.New()
	router.Use(RequestId())
	router.Use(RelayStatsMiddleware())
	router.Use(TraceMiddleware())
	// 前端页面走 NoRoute，RouteTag 为 web。
	router.NoRoute(RouteTag("web"), func(c *gin.Context) {
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte("<html></html>"))
	})
	// 控制台 API 走 api 标签。
	router.GET("/api/data/error-stats", RouteTag("api"), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true})
	})

	for _, path := range []string{"/dashboard", "/request-trace", "/api/data/error-stats"} {
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusOK, resp.Code, "GET %s", path)
	}

	// 异步 sender 的 flush 周期约 1s；等待足够长时间确认「没有」写入，
	// 而不是在 flush 之前查询导致假阴性。
	time.Sleep(1500 * time.Millisecond)

	var summaries, details int64
	require.NoError(t, env.db.Model(&model.APIUserModelMinute{}).Count(&summaries).Error)
	require.NoError(t, env.db.Model(&model.APIErrorStatusMinute{}).Count(&details).Error)
	assert.Zero(t, summaries, "non-relay routes must not be counted in summary")
	assert.Zero(t, details, "non-relay routes must not produce error details")
}

func eventTypes(events []model.TraceEvent) []string {
	out := make([]string, 0, len(events))
	for _, e := range events {
		out = append(out, e.EventType)
	}
	return out
}
