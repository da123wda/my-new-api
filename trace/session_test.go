package trace

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
)

// newTestSession 在真实路由中创建 Session：Begin 依赖 c.FullPath()，
// 裸的测试上下文拿不到路由模板。
func newTestSession(t *testing.T) *Session {
	t.Helper()
	common.SetMainDatabaseType(common.DatabaseTypePostgreSQL)
	t.Cleanup(func() { common.SetMainDatabaseType(common.DatabaseTypeSQLite) })

	var session *Session
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(common.RequestIdKey, "req-trace-test")
		c.Set("original_model", "gpt-4o")
	})
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		session = Begin(c)
	})
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
	if session == nil {
		t.Fatal("session was not created")
	}
	return session
}

func TestSessionAttemptsRecordedInOrder(t *testing.T) {
	session := newTestSession(t)

	first := session.BeginAttempt(&relaycommon.RelayInfo{RetryIndex: 0, OriginModelName: "gpt-4o"}, 10, "channel-a", 0)
	first.NoteUpstream(http.MethodPost, "https://upstream-a.example.com/v1/chat/completions")
	first.NoteUpstreamResponse(http.StatusTooManyRequests, "upstream-1")
	session.addWritten(120)
	first.Finish("rate_limited", "upstream", "retry", "retry_status_matched")

	second := session.BeginAttempt(&relaycommon.RelayInfo{RetryIndex: 1, OriginModelName: "gpt-4o"}, 12, "channel-b", 1)
	second.NoteUpstream(http.MethodPost, "https://upstream-b.example.com/v1/chat/completions")
	second.NoteUpstreamResponse(http.StatusOK, "upstream-2")
	session.addWritten(880)
	second.Finish("", "", "stop", "request_completed")

	session.Finish(FinalState{HttpStatus: http.StatusOK, UsedChannels: []string{"10", "12"}})

	if len(session.attempts) != 2 {
		t.Fatalf("attempts = %d, want 2", len(session.attempts))
	}
	if session.attempts[0].AttemptNo != 0 || session.attempts[1].AttemptNo != 1 {
		t.Fatalf("attempt numbers = %d,%d, want 0,1", session.attempts[0].AttemptNo, session.attempts[1].AttemptNo)
	}
	if session.attempts[0].ClientBytesFrom != 0 || session.attempts[0].ClientBytesTo != 120 {
		t.Errorf("first attempt bytes = %d..%d, want 0..120",
			session.attempts[0].ClientBytesFrom, session.attempts[0].ClientBytesTo)
	}
	if session.attempts[1].ClientBytesFrom != 120 || session.attempts[1].ClientBytesTo != 1000 {
		t.Errorf("second attempt bytes = %d..%d, want 120..1000",
			session.attempts[1].ClientBytesFrom, session.attempts[1].ClientBytesTo)
	}
	if session.attempts[0].DecisionAction != "retry" || session.attempts[0].DecisionReason != "retry_status_matched" {
		t.Errorf("first attempt decision = %q/%q", session.attempts[0].DecisionAction, session.attempts[0].DecisionReason)
	}
	if session.attempts[0].UpstreamStatus != http.StatusTooManyRequests {
		t.Errorf("first attempt upstream status = %d, want 429", session.attempts[0].UpstreamStatus)
	}

	if session.trace.AttemptCount != 2 {
		t.Errorf("attempt_count = %d, want 2", session.trace.AttemptCount)
	}
	if session.trace.UsedChannels != "10->12" {
		t.Errorf("used_channels = %q, want 10->12", session.trace.UsedChannels)
	}
	if session.trace.BytesOut != 1000 {
		t.Errorf("bytes_out = %d, want 1000", session.trace.BytesOut)
	}
	if session.trace.Status != "success" {
		t.Errorf("status = %q, want success", session.trace.Status)
	}

	// 事件必须按 seq 严格递增，且重试决策出现在失败之后。
	previous := 0
	hasRetryDecided := false
	for _, event := range session.events {
		if event.Seq <= previous {
			t.Fatalf("event seq %d is not after %d", event.Seq, previous)
		}
		previous = event.Seq
		if event.EventType == "retry_decided" {
			hasRetryDecided = true
		}
	}
	if !hasRetryDecided {
		t.Error("retry_decided event was not recorded")
	}
}

func TestFinishDerivesStatus(t *testing.T) {
	cases := []struct {
		name       string
		failure    *failureInfo
		written    int64
		isStream   bool
		httpStatus int
		hijacked   bool
		cancelled  bool
		want       string
	}{
		{name: "success", httpStatus: http.StatusOK, want: "success"},
		{name: "failed before response", failure: &failureInfo{code: "bad_response"}, want: "failed"},
		{name: "failed after stream started", failure: &failureInfo{code: "bad_response"}, written: 10, isStream: true, want: "partial"},
		{name: "stream error without controller error", httpStatus: http.StatusBadGateway, written: 10, isStream: true, want: "partial"},
		{name: "rejected by middleware", httpStatus: http.StatusUnauthorized, want: "failed"},
		{name: "client cancelled", cancelled: true, want: "cancelled"},
		{name: "websocket hijacked", hijacked: true, want: "ws_unsupported"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			session := newTestSession(t)
			session.failure = testCase.failure
			session.written = testCase.written
			session.hijacked = testCase.hijacked
			session.Finish(FinalState{
				HttpStatus:      testCase.httpStatus,
				IsStream:        testCase.isStream,
				ClientCancelled: testCase.cancelled,
			})
			if session.trace.Status != testCase.want {
				t.Errorf("status = %q, want %q", session.trace.Status, testCase.want)
			}
		})
	}
}

func TestAttemptOfIgnoresUnknownAttempt(t *testing.T) {
	session := newTestSession(t)
	session.BeginAttempt(&relaycommon.RelayInfo{RetryIndex: 0}, 1, "channel-a", 0)

	router := gin.New()
	var scope *AttemptScope
	router.GET("/v1/models", func(c *gin.Context) {
		c.Set(common.RequestIdKey, "req-trace-test")
		c.Set(contextKey, session)
		scope = AttemptOf(c, 7)
	})
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v1/models", nil))

	if scope != nil {
		t.Error("AttemptOf returned a scope for an attempt that was never opened")
	}
}

func TestFinishBackfillsIdentityAfterAuth(t *testing.T) {
	// TraceMiddleware 挂载在鉴权之前：Begin 时 context 里没有用户和模型，
	// Finish 必须从 FinalState 回填，否则落库记录全是空字段。
	session := newTestSession(t)
	if session.trace.UserId != 0 {
		t.Fatalf("test precondition: fixture must not set user id")
	}

	session.Finish(FinalState{
		HttpStatus:     http.StatusOK,
		UserId:         7,
		TokenId:        12,
		Username:       "alice",
		TokenName:      "default",
		GroupName:      "vip",
		ModelName:      "deepseek-v4.1-flash",
		UsedChannels:   []string{"1"},
		ResponseHeader: http.Header{"Content-Type": []string{"application/json"}},
	})

	if session.trace.UserId != 7 || session.trace.TokenId != 12 {
		t.Errorf("identity not backfilled: user=%d token=%d", session.trace.UserId, session.trace.TokenId)
	}
	if session.trace.Username != "alice" || session.trace.TokenName != "default" || session.trace.GroupName != "vip" {
		t.Errorf("identity fields not backfilled: %+v", session.trace)
	}
	if session.trace.ModelName != "deepseek-v4.1-flash" {
		t.Errorf("model not backfilled: %q", session.trace.ModelName)
	}
}

func TestFinishDoesNotMarkCancelledWhenLastAttemptSucceeded(t *testing.T) {
	// c.Request.Context().Err() 在 handler 返回后可能已非 nil，
	// 但不能因此把一次成功完成（含重试）的请求标成 cancelled。
	session := newTestSession(t)
	scope := session.BeginAttempt(&relaycommon.RelayInfo{RetryIndex: 0}, 1, "channel-a", 0)
	scope.Finish("upstream_error", "upstream", "retry", "retry_status_matched")
	scope2 := session.BeginAttempt(&relaycommon.RelayInfo{RetryIndex: 1}, 2, "channel-b", 0)
	scope2.Finish("", "", "stop", "request_completed")

	session.Finish(FinalState{HttpStatus: http.StatusOK, ClientCancelled: true})
	if session.trace.Status != "success" {
		t.Errorf("status = %q, want success", session.trace.Status)
	}
	if session.trace.UpstreamModel != "" {
		t.Errorf("upstream model should stay empty when RelayInfo has none")
	}
}
