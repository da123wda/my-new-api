package trace

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
)

const contextKey = "request_trace_session"

// 请求级追踪状态。一个客户端请求对应一个 Session，跨重试不变。
//
// Session 只能通过 gin.Context 持有，禁止在内部保存 *gin.Context：
// gin 的 Context 由 pool 复用，请求结束后会被重置并交给下一个请求。
type Session struct {
	mu sync.Mutex

	requestId string
	startedAt int64

	trace    model.RequestTrace
	attempts []model.RelayAttempt
	events   []model.TraceEvent
	seq      int

	// payloads 是已收敛的报文，pending 是仍在写入的报文（tee 到请求/响应流上）。
	payloads     []model.TracePayload
	pending      map[string]*pendingPayload
	payloadBytes int64

	failure  *failureInfo
	written  int64
	hijacked bool
	finished bool
}

type failureInfo struct {
	code    string
	message string
}

// FinalState 是请求结束时才能确定的信息，由中间件在 c.Next() 之后回填。
//
// 身份、模型、分组字段不能放在 Begin 里读：中间件挂载在鉴权和模型解析之前，
// Begin 时 c 上还没有这些值。必须在 c.Next() 之后由 FinalState 回传。
type FinalState struct {
	HttpStatus      int
	IsStream        bool
	UsedChannels    []string
	ClientCancelled bool
	UserId          int
	TokenId         int
	Username        string
	TokenName       string
	GroupName       string
	ModelName       string
	UpstreamModel   string
	// ResponseHeader 是最终返回给客户端的响应头，用于落库 client_response。
	ResponseHeader http.Header
	// RouteTag 是路由分组标签。静态资源等非 relay 流量会共用这条中间件链，
	// 只有带 relay 标签或确实产生过上游调用的请求才落库。
	RouteTag string
}

// Begin 创建并挂载请求级 Session。追踪关闭或缺少 request_id 时返回 nil，
// 调用方必须把 nil 当作「追踪不可用」而不是错误。
//
// 只记录 relay 流量：控制台接口（/api/）与未匹配任何路由的请求直接跳过，
// 避免把管理操作混进上游调用追踪。
func Begin(c *gin.Context) *Session {
	if !Enabled() || c == nil || c.Request == nil {
		return nil
	}
	if c.FullPath() == "" || strings.HasPrefix(c.Request.URL.Path, "/api/") {
		return nil
	}
	requestId := c.GetString(common.RequestIdKey)
	if requestId == "" {
		return nil
	}

	now := time.Now().UnixMilli()
	session := &Session{requestId: requestId, startedAt: now}
	session.trace = model.RequestTrace{
		RequestId:     requestId,
		CreatedAt:     now,
		StartedAt:     now,
		UserId:        c.GetInt("id"),
		TokenId:       c.GetInt("token_id"),
		Username:      c.GetString("username"),
		TokenName:     c.GetString("token_name"),
		GroupName:     c.GetString("group"),
		ModelName:     c.GetString("original_model"),
		RequestMethod: c.Request.Method,
		RequestPath:   c.Request.URL.Path,
		ClientIp:      c.ClientIP(),
		BytesIn:       max(c.Request.ContentLength, 0),
		NodeName:      common.NodeName,
		Status:        "success",
	}
	c.Set(contextKey, session)
	session.Event(-1, "request_received", nil)
	return session
}

// Of 返回已挂载的 Session，未启用追踪时为 nil。
func Of(c *gin.Context) *Session {
	if c == nil {
		return nil
	}
	value, ok := c.Get(contextKey)
	if !ok {
		return nil
	}
	session, _ := value.(*Session)
	return session
}

// NoteFailure 记录本次请求最终返回给客户端的错误，由 relay 的错误出口调用。
func NoteFailure(c *gin.Context, code, message string) {
	session := Of(c)
	if session == nil {
		return
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	session.failure = &failureInfo{code: code, message: message}
}

// Event 追加一条时间线事件。attemptNo 为 -1 表示请求级事件。
func (s *Session) Event(attemptNo int, eventType string, data map[string]any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	event := model.TraceEvent{
		RequestId:  s.requestId,
		Seq:        s.seq,
		AttemptNo:  attemptNo,
		EventType:  eventType,
		OccurredAt: time.Now().UnixMilli(),
	}
	if len(data) > 0 {
		// 事件数据是诊断信息，编码失败不影响主流程，退化为空串。
		if encoded, err := json.Marshal(data); err == nil {
			event.EventData = string(encoded)
		}
	}
	s.events = append(s.events, event)
}

// BeginAttempt 是重试循环的入口：追踪未启用时返回 nil 作用域，
// 后续所有方法都对 nil 安全。
func BeginAttempt(c *gin.Context, info *relaycommon.RelayInfo, channelId int, channelName string, keyIndex int) *AttemptScope {
	return Of(c).BeginAttempt(info, channelId, channelName, keyIndex)
}

// BeginAttempt 开启一次上游调用记录。attemptNo 与 relayInfo.RetryIndex 一致（0 基）。
func (s *Session) BeginAttempt(info *relaycommon.RelayInfo, channelId int, channelName string, keyIndex int) *AttemptScope {
	if s == nil {
		return nil
	}
	now := time.Now().UnixMilli()
	upstreamModel := ""
	if info != nil {
		upstreamModel = info.OriginModelName
		if info.ChannelMeta != nil && info.UpstreamModelName != "" {
			upstreamModel = info.UpstreamModelName
		}
	}

	s.mu.Lock()
	attemptNo := 0
	if info != nil {
		attemptNo = info.RetryIndex
	}
	s.attempts = append(s.attempts, model.RelayAttempt{
		RequestId:       s.requestId,
		AttemptNo:       attemptNo,
		StartedAt:       now,
		ChannelId:       channelId,
		ChannelName:     channelName,
		KeyIndex:        keyIndex,
		UpstreamModel:   upstreamModel,
		ClientBytesFrom: s.written,
		ClientBytesTo:   s.written,
	})
	s.mu.Unlock()

	s.Event(attemptNo, "attempt_started", map[string]any{
		"channel_id":   channelId,
		"channel_name": channelName,
		"key_index":    keyIndex,
	})
	return &AttemptScope{session: s, attemptNo: attemptNo}
}

// AttemptOf 返回已开启的尝试作用域，供 doRequest 回填上游 URL 与状态码。
func AttemptOf(c *gin.Context, attemptNo int) *AttemptScope {
	session := Of(c)
	if session == nil {
		return nil
	}
	session.mu.Lock()
	found := session.attemptIndex(attemptNo) >= 0
	session.mu.Unlock()
	if !found {
		return nil
	}
	return &AttemptScope{session: session, attemptNo: attemptNo}
}

// Written 返回当前已写回客户端的字节数。
func (s *Session) Written() int64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.written
}

func (s *Session) addWritten(n int64) {
	if s == nil || n <= 0 {
		return
	}
	s.mu.Lock()
	s.written += n
	s.mu.Unlock()
}

func (s *Session) markHijacked() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.hijacked = true
	s.mu.Unlock()
}

// attemptIndex 返回该序号在切片中的位置，调用方必须已持有锁。
func (s *Session) attemptIndex(attemptNo int) int {
	return slices.IndexFunc(s.attempts, func(a model.RelayAttempt) bool {
		return a.AttemptNo == attemptNo
	})
}

// Finish 收敛请求级状态并投递落库。调用后 Session 不再接受写入。
func (s *Session) Finish(state FinalState) {
	if s == nil {
		return
	}
	now := time.Now().UnixMilli()

	s.mu.Lock()
	if s.finished {
		s.mu.Unlock()
		return
	}
	s.finished = true

	// 静态资源与未匹配 relay 分组的流量共用这条中间件链，不落库。
	if state.RouteTag != "relay" && len(s.attempts) == 0 && s.trace.ModelName == "" {
		s.mu.Unlock()
		return
	}

	// 失败来源有两类：controller 记录的业务错误，以及没走到 controller 就
	// 被中间件拒绝的请求（鉴权、限流），后者只有最终状态码可用。
	failed := s.failure != nil || state.HttpStatus >= http.StatusBadRequest
	// 客户端断开只应在本次请求确实没有成功结果时判定。Go 的 request
	// context 在 handler 返回后即被取消，中间件 c.Next() 之后读到 Err()
	// 不一定代表客户端真的中途断开；重试成功的请求曾被误判为 cancelled。
	lastSucceeded := len(s.attempts) > 0 && s.attempts[len(s.attempts)-1].ErrorCode == ""
	status := "success"
	switch {
	case state.ClientCancelled && !lastSucceeded:
		status = "cancelled"
	case s.hijacked:
		status = "ws_unsupported"
	case failed && state.IsStream && s.written > 0:
		// 流已开始写回客户端后失败：客户端拿到的是不完整内容。
		status = "partial"
	case failed:
		status = "failed"
	}

	s.trace.FinishedAt = now
	s.trace.DurationMs = now - s.startedAt
	s.trace.Status = status
	s.trace.HttpStatus = state.HttpStatus
	s.trace.IsStream = state.IsStream
	s.trace.AttemptCount = len(s.attempts)
	s.trace.UsedChannels = joinChannels(state.UsedChannels)
	s.trace.BytesOut = s.written
	// 身份与模型在鉴权/模型解析之后才有，统一在结束时回填。
	if state.UserId > 0 {
		s.trace.UserId = state.UserId
	}
	if state.TokenId > 0 {
		s.trace.TokenId = state.TokenId
	}
	if state.Username != "" {
		s.trace.Username = state.Username
	}
	if state.TokenName != "" {
		s.trace.TokenName = state.TokenName
	}
	if state.GroupName != "" {
		s.trace.GroupName = state.GroupName
	}
	if state.ModelName != "" {
		s.trace.ModelName = state.ModelName
	}
	// 上游模型由 BeginAttempt 从 RelayInfo 取到，存在最后一个 attempt 中。
	if len(s.attempts) > 0 && s.attempts[len(s.attempts)-1].UpstreamModel != "" {
		s.trace.UpstreamModel = s.attempts[len(s.attempts)-1].UpstreamModel
	}
	if s.failure != nil {
		s.trace.ErrorCode = s.failure.code
		s.trace.ErrorMessage = s.failure.message
	}

	s.mu.Unlock()

	// 客户端请求体若是 tee 采集（chunked 或超过 4MB），此刻才收敛；
	// 客户端响应边写边采，收尾时补上响应头。
	s.mu.Lock()
	if pending, ok := s.pending[payloadKey(0, PayloadClientResponse)]; ok && pending.headers == nil {
		pending.headers = state.ResponseHeader
	}
	s.mu.Unlock()
	s.finishPayload(0, PayloadClientRequest)
	s.finishPayload(0, PayloadClientResponse)

	s.mu.Lock()
	record := model.TraceRecord{
		Trace:    s.trace,
		Attempts: slices.Clone(s.attempts),
		Events:   slices.Clone(s.events),
		Payloads: slices.Clone(s.payloads),
	}
	s.mu.Unlock()

	enqueue(record)
}

func joinChannels(channels []string) string {
	if len(channels) == 0 {
		return ""
	}
	result := channels[0]
	for _, id := range channels[1:] {
		result += "->" + id
	}
	return result
}
