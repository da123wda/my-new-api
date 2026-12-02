package trace

import (
	"time"

	"github.com/QuantumNous/new-api/model"
)

// AttemptScope 指向一次已开启的上游调用记录。
//
// 所有写入都按 attemptNo 反查切片，不持有切片元素指针：切片追加可能
// 重新分配，指针会失效。
type AttemptScope struct {
	session   *Session
	attemptNo int
}

func (a *AttemptScope) update(fn func(*model.RelayAttempt)) {
	if a == nil || a.session == nil {
		return
	}
	a.session.mu.Lock()
	defer a.session.mu.Unlock()
	index := a.session.attemptIndex(a.attemptNo)
	if index < 0 {
		return
	}
	fn(&a.session.attempts[index])
}

// NoteUpstream 记录实际发往上游的方法与 URL。
//
// 必须在 doRequest 中调用：只有那里能看到参数覆盖、模型映射、协议转换
// 全部完成后的最终请求。URL 由调用方先脱敏。
func (a *AttemptScope) NoteUpstream(method, sanitizedURL string) {
	if a == nil || a.session == nil {
		return
	}
	a.update(func(attempt *model.RelayAttempt) {
		attempt.UpstreamMethod = method
		attempt.UpstreamUrl = sanitizedURL
	})
	a.session.Event(a.attemptNo, "upstream_request_sent", nil)
}

// NoteUpstreamResponse 记录上游返回的状态码与上游请求 ID。
func (a *AttemptScope) NoteUpstreamResponse(status int, upstreamRequestId string) {
	if a == nil || a.session == nil {
		return
	}
	a.update(func(attempt *model.RelayAttempt) {
		attempt.UpstreamStatus = status
		attempt.UpstreamRequestId = upstreamRequestId
	})
	a.session.Event(a.attemptNo, "upstream_response_received", map[string]any{
		"status":              status,
		"upstream_request_id": upstreamRequestId,
	})
}

// NoteTransportError 记录传输层失败（DNS、TLS、超时、连接重置）。
//
// 这类失败没有上游响应，只能通过事件保留原因，状态码保持 0。
func (a *AttemptScope) NoteTransportError(reason string) {
	if a == nil || a.session == nil {
		return
	}
	a.session.Event(a.attemptNo, "upstream_transport_error", map[string]any{
		"reason": reason,
	})
}

// Finish 收敛一次尝试的结果。
//
// 必须在重试循环进入下一轮、relayInfo.StreamStatus 被重置之前调用，
// 否则最后一次失败的流状态会被清掉。
func (a *AttemptScope) Finish(errorCode, errorSource, decisionAction, decisionReason string) {
	if a == nil || a.session == nil {
		return
	}
	now := time.Now().UnixMilli()

	a.session.mu.Lock()
	index := a.session.attemptIndex(a.attemptNo)
	if index < 0 {
		a.session.mu.Unlock()
		return
	}
	attempt := &a.session.attempts[index]
	attempt.FinishedAt = now
	attempt.DurationMs = now - attempt.StartedAt
	attempt.ClientBytesTo = a.session.written
	attempt.ErrorCode = errorCode
	attempt.ErrorSource = errorSource
	attempt.DecisionAction = decisionAction
	attempt.DecisionReason = decisionReason
	durationMs := attempt.DurationMs
	succeeded := errorCode == ""
	a.session.mu.Unlock()

	eventType := "attempt_failed"
	if succeeded {
		eventType = "attempt_succeeded"
	}
	a.session.Event(a.attemptNo, eventType, map[string]any{"duration_ms": durationMs})
	if decisionAction == "retry" {
		a.session.Event(a.attemptNo, "retry_decided", map[string]any{
			"reason": decisionReason,
			"source": errorSource,
		})
	}
	// 上游响应在此时已经读完，把两条报文收敛落库。
	a.session.finishAttemptPayloads(a.attemptNo)
}
