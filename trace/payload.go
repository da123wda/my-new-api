package trace

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// 报文类型。与前端 Tab 一一对应。
const (
	PayloadClientRequest    = "client_request"
	PayloadUpstreamRequest  = "upstream_request"
	PayloadUpstreamResponse = "upstream_response"
	PayloadClientResponse   = "client_response"
)

// 限额。全量采集不等于无上限：一个卡住的 SSE 流可以写入几十 MB，
// 那是事故而不是日志。
const (
	maxPayloadBody       = 2 << 20 // 单条报文 2MB
	maxTracePayloadTotal = 8 << 20 // 单请求 8MB
	streamHeadLimit      = 32 << 10
	streamTailLimit      = 32 << 10
	responseHeadLimit    = 128 << 10
	responseTailLimit    = 128 << 10
	clientEagerLimit     = 4 << 20 // 客户端请求体小于此值直接读全量再还原
	messageContentLimit  = 8 << 10 // 单条 message 正文
	systemPromptLimit    = 64 << 10
	toolDescriptionLimit = 512
	toolArgumentsLimit   = 2 << 10
	rerankDocLimit       = 512
	embeddingSampleCount = 3
)

// sensitiveHeaders 的值在落库前替换为 ***，头名保留：排查时需要知道
// 客户端到底带了哪个鉴权头，但不需要知道密钥本身。
var sensitiveHeaders = map[string]bool{
	"authorization":       true,
	"proxy-authorization": true,
	"x-api-key":           true,
	"api-key":             true,
	"x-goog-api-key":      true,
	"cookie":              true,
	"set-cookie":          true,
}

// bodySink 是有界缓冲：头部留 headLimit 字节，尾部留 tailLimit 字节，
// 中间丢弃并记录丢弃量。写成 io.Writer 是为了能直接 tee 到请求/响应流上，
// 全程不阻塞、不改变数据。
type bodySink struct {
	mu        sync.Mutex
	head      []byte
	headLimit int
	tail      []byte
	tailLimit int
	total     int64
	dropped   bool
}

func newBodySink(headLimit, tailLimit int) *bodySink {
	return &bodySink{headLimit: headLimit, tailLimit: tailLimit}
}

func (s *bodySink) Write(p []byte) (int, error) {
	if s == nil {
		return len(p), nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	s.total += int64(len(p))
	if room := s.headLimit - len(s.head); room > 0 && len(p) > 0 {
		take := min(room, len(p))
		s.head = append(s.head, p[:take]...)
		p = p[take:]
	}
	if len(p) == 0 {
		return len(p), nil
	}
	if s.tailLimit <= 0 {
		s.dropped = true
		return len(p), nil
	}
	s.tail = append(s.tail, p...)
	if over := len(s.tail) - s.tailLimit; over > 0 {
		s.tail = append(s.tail[:0], s.tail[over:]...)
		s.dropped = true
	}
	return len(p), nil
}

// snapshot 拼出可读的报文视图。丢弃段插入一行标记，保证「被截断」
// 这件事在文本里也看得见，而不是静默少了一截。
func (s *bodySink) snapshot() (body []byte, total int64, truncated bool) {
	if s == nil {
		return nil, 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.dropped {
		return bytes.Clone(s.head), s.total, false
	}
	kept := len(s.head) + len(s.tail)
	out := make([]byte, 0, kept+64)
	out = append(out, s.head...)
	out = append(out, fmt.Sprintf("\n<<<trace: %d bytes dropped>>>\n", s.total-int64(kept))...)
	out = append(out, s.tail...)
	return out, s.total, true
}

// pendingPayload 是一条正在采集的报文。
type pendingPayload struct {
	sink        *bodySink
	headers     http.Header
	contentType string
	trim        func([]byte) []byte
}

// beginPayload 注册一条待采集报文并返回可写入的 sink。
// 超过单请求总量上限时返回 io.Discard，让调用方无感降级。
func (s *Session) beginPayload(attemptNo int, payloadType string, header http.Header, contentType string, headLimit, tailLimit int, trim func([]byte) []byte) io.Writer {
	if s == nil {
		return io.Discard
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.payloadBytes >= maxTracePayloadTotal {
		return io.Discard
	}
	if s.pending == nil {
		s.pending = make(map[string]*pendingPayload, 4)
	}
	key := payloadKey(attemptNo, payloadType)
	if _, ok := s.pending[key]; ok {
		return io.Discard
	}
	sink := newBodySink(headLimit, tailLimit)
	s.pending[key] = &pendingPayload{
		sink:        sink,
		headers:     header,
		contentType: contentType,
		trim:        trim,
	}
	return sink
}

// capturePayload 直接写入一份完整报文（客户端请求体已一次性读完）。
func (s *Session) capturePayload(attemptNo int, payloadType string, header http.Header, contentType string, body []byte) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.payloadBytes >= maxTracePayloadTotal {
		s.mu.Unlock()
		return
	}
	if s.pending == nil {
		s.pending = make(map[string]*pendingPayload, 4)
	}
	key := payloadKey(attemptNo, payloadType)
	sink := newBodySink(len(body), 0)
	_, _ = sink.Write(body)
	s.pending[key] = &pendingPayload{
		sink:        sink,
		headers:     header,
		contentType: contentType,
		trim:        trimRequestBody,
	}
	s.mu.Unlock()
	s.finishPayload(attemptNo, payloadType)
}

// finishPayload 收敛一条报文：裁剪 → 限长 → 追加到待落库列表。
func (s *Session) finishPayload(attemptNo int, payloadType string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	pending, ok := s.pending[payloadKey(attemptNo, payloadType)]
	if !ok {
		s.mu.Unlock()
		return
	}
	delete(s.pending, payloadKey(attemptNo, payloadType))
	s.mu.Unlock()

	body, total, truncated := pending.sink.snapshot()
	if pending.trim != nil && len(body) > 0 {
		body = pending.trim(body)
	}
	if len(body) > maxPayloadBody {
		body = truncateBytes(body, maxPayloadBody)
		truncated = true
	}

	payload := model.TracePayload{
		RequestId:   s.requestId,
		AttemptNo:   attemptNo,
		PayloadType: payloadType,
		Headers:     encodeHeaders(pending.headers),
		Body:        body,
		ContentType: pending.contentType,
		BodySize:    max(total, int64(len(body))),
		BodySha256:  sha256Hex(body),
		Truncated:   truncated,
		CreatedAt:   nowMillis(),
	}

	s.mu.Lock()
	if s.payloadBytes+int64(len(body)) <= maxTracePayloadTotal {
		s.payloads = append(s.payloads, payload)
		s.payloadBytes += int64(len(body))
	}
	s.mu.Unlock()
}

// finishAttemptPayloads 收敛一次上游调用的两条报文。
func (s *Session) finishAttemptPayloads(attemptNo int) {
	s.finishPayload(attemptNo, PayloadUpstreamRequest)
	s.finishPayload(attemptNo, PayloadUpstreamResponse)
}

// writeClientResponse 旁挂客户端响应流。首次写入时按 Content-Type 判定
// 是否为 SSE，流式只保留头尾各 32KB。
func (s *Session) writeClientResponse(header http.Header, p []byte) {
	if s == nil || len(p) == 0 {
		return
	}
	s.mu.Lock()
	if s.pending == nil {
		s.pending = make(map[string]*pendingPayload, 4)
	}
	key := payloadKey(0, PayloadClientResponse)
	pending, ok := s.pending[key]
	if !ok {
		contentType := header.Get("Content-Type")
		headLimit, tailLimit := responseHeadLimit, responseTailLimit
		if strings.Contains(strings.ToLower(contentType), "text/event-stream") {
			headLimit, tailLimit = streamHeadLimit, streamTailLimit
		}
		pending = &pendingPayload{
			sink:        newBodySink(headLimit, tailLimit),
			contentType: contentType,
			trim:        trimResponseBody,
		}
		s.pending[key] = pending
	}
	s.mu.Unlock()

	_, _ = pending.sink.Write(p)
}

func payloadKey(attemptNo int, payloadType string) string {
	return strconv.Itoa(attemptNo) + "|" + payloadType
}

// CaptureClientRequest 抓客户端发来的原始请求体。
//
// 必须在 requestplugin.Ingress 之前调用：Ingress 会改写请求体（参数覆盖、
// 系统提示词注入），之后看到的已经不是客户端原样。
//
// 小请求一次性读完再还原，避免 tee 到 GET 这类无人读取的 body 上导致
// 永远采不到；大请求或 chunked 才退化为 tee。
func CaptureClientRequest(c *gin.Context, s *Session) {
	if s == nil || c == nil || c.Request == nil || c.Request.Body == nil {
		return
	}
	header := c.Request.Header
	contentType := header.Get("Content-Type")

	if c.Request.ContentLength == 0 && c.Request.Method == http.MethodGet {
		return
	}
	if c.Request.ContentLength >= 0 && c.Request.ContentLength <= clientEagerLimit {
		body, err := io.ReadAll(io.LimitReader(c.Request.Body, clientEagerLimit+1))
		_ = c.Request.Body.Close()
		c.Request.Body = io.NopCloser(bytes.NewReader(body))
		if err != nil {
			return
		}
		s.capturePayload(0, PayloadClientRequest, header, contentType, body)
		return
	}

	sink := s.beginPayload(0, PayloadClientRequest, header, contentType, clientEagerLimit, 0, trimRequestBody)
	c.Request.Body = &teeReadCloser{
		Reader: io.TeeReader(c.Request.Body, sink),
		Closer: c.Request.Body,
	}
}

type teeReadCloser struct {
	io.Reader
	io.Closer
}

// CaptureRequestBody 旁挂上游请求体。必须在真正发出请求之前调用：
// 此刻的 req.Body 才是平台实际要发给上游的字节。
func (a *AttemptScope) CaptureRequestBody(req *http.Request) {
	if a == nil || a.session == nil || req == nil || req.Body == nil {
		return
	}
	sink := a.session.beginPayload(a.attemptNo, PayloadUpstreamRequest, req.Header, req.Header.Get("Content-Type"), maxPayloadBody, 0, trimRequestBody)
	req.Body = &teeReadCloser{Reader: io.TeeReader(req.Body, sink), Closer: req.Body}
}

// CaptureResponseBody 旁挂上游响应体。
func (a *AttemptScope) CaptureResponseBody(resp *http.Response) {
	if a == nil || a.session == nil || resp == nil || resp.Body == nil {
		return
	}
	contentType := resp.Header.Get("Content-Type")
	headLimit, tailLimit := responseHeadLimit, responseTailLimit
	if strings.Contains(strings.ToLower(contentType), "text/event-stream") {
		headLimit, tailLimit = streamHeadLimit, streamTailLimit
	}
	sink := a.session.beginPayload(a.attemptNo, PayloadUpstreamResponse, resp.Header, contentType, headLimit, tailLimit, trimResponseBody)
	resp.Body = &teeReadCloser{Reader: io.TeeReader(resp.Body, sink), Closer: resp.Body}
}

// encodeHeaders 序列化为有序数组而不是 map：HTTP 允许同名头重复出现，
// map 会把它们合并掉。
func encodeHeaders(header http.Header) string {
	if len(header) == 0 {
		return "[]"
	}
	names := make([]string, 0, len(header))
	for name := range header {
		names = append(names, name)
	}
	sort.Strings(names)

	pairs := make([][2]string, 0, len(names))
	for _, name := range names {
		values := header[name]
		value := strings.Join(values, ", ")
		if sensitiveHeaders[strings.ToLower(name)] {
			value = "***"
		}
		pairs = append(pairs, [2]string{name, value})
	}
	encoded, err := json.Marshal(pairs)
	if err != nil {
		return "[]"
	}
	return string(encoded)
}

// trimRequestBody 做结构化裁剪，不做字节截断。
//
// 走 gjson/sjson 原地改写而不是反序列化到 DTO：40+ 上游存在大量透传字段，
// 走 DTO 会静默丢掉未知字段，看到的就不是平台实际发出的报文。
func trimRequestBody(body []byte) []byte {
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return body
	}
	if !gjson.ParseBytes(body).IsObject() {
		return body
	}

	// 体积大、诊断价值低的字段直接丢弃。
	for _, path := range []string{
		"logit_bias", "prediction", "extra_body", "search_parameters",
		"metadata", "reasoning_content", "safety_identifier",
	} {
		body, _ = sjson.DeleteBytes(body, path)
	}
	// user 只留哈希：既能回答「两次请求是不是同一终端用户」，又不存标识。
	if user := gjson.GetBytes(body, "user"); user.Exists() && user.String() != "" {
		body, _ = sjson.SetBytes(body, "user", "sha256:"+sha256Short(user.String()))
	}

	body = trimMessages(body)
	body = trimTools(body)
	body = trimRerankDocuments(body)
	body = trimEmbeddingInput(body)
	return body
}

func trimMessages(body []byte) []byte {
	messages := gjson.GetBytes(body, "messages")
	if !messages.IsArray() {
		return body
	}
	for i, message := range messages.Array() {
		base := "messages." + strconv.Itoa(i)
		role := message.Get("role").String()
		body, _ = sjson.DeleteBytes(body, base+".reasoning_content")

		// system prompt 不裁剪：它是最常见的问题源，通常只有几 KB。
		limit := messageContentLimit
		if role == "system" {
			limit = systemPromptLimit
		}

		content := message.Get("content")
		switch {
		case content.IsArray():
			for j, part := range content.Array() {
				partPath := base + ".content." + strconv.Itoa(j)
				body = trimContentPart(body, partPath, part, limit)
			}
		case content.Type == gjson.String:
			body, _ = sjson.SetBytes(body, base+".content", truncateText(content.String(), limit))
		}

		toolCalls := message.Get("tool_calls")
		if toolCalls.IsArray() {
			for j, call := range toolCalls.Array() {
				args := call.Get("function.arguments")
				if args.Type != gjson.String || len(args.String()) <= toolArgumentsLimit {
					continue
				}
				body, _ = sjson.SetBytes(body,
					base+".tool_calls."+strconv.Itoa(j)+".function.arguments",
					truncateText(args.String(), toolArgumentsLimit))
			}
		}
	}
	return body
}

// trimContentPart 处理多模态分片：内联媒体换成摘要占位，远程 URL 原样保留。
func trimContentPart(body []byte, partPath string, part gjson.Result, limit int) []byte {
	switch part.Get("type").String() {
	case "image_url":
		return replaceInlineMedia(body, partPath+".image_url.url", part.Get("image_url.url").String())
	case "input_audio":
		return replaceInlineMedia(body, partPath+".input_audio.data", part.Get("input_audio.data").String())
	case "file":
		return replaceInlineMedia(body, partPath+".file.file_data", part.Get("file.file_data").String())
	case "video_url":
		return replaceInlineMedia(body, partPath+".video_url.url", part.Get("video_url.url").String())
	default:
		if text := part.Get("text"); text.Exists() {
			body, _ = sjson.SetBytes(body, partPath+".text", truncateText(text.String(), limit))
		}
		return body
	}
}

// replaceInlineMedia 把 data: URL 换成 {mime, bytes, sha256}。
//
// sha256 的价值不是省空间，而是能回答「两次请求是不是同一张图」——
// 「图片没变但结果变了」这类问题只有它能查。
func replaceInlineMedia(body []byte, path, value string) []byte {
	if !strings.HasPrefix(value, "data:") {
		return body
	}
	mime := "application/octet-stream"
	payload := value
	if semi := strings.Index(value, ";base64,"); semi > 5 {
		mime = value[5:semi]
		payload = value[semi+len(";base64,"):]
	} else if comma := strings.Index(value, ","); comma > 5 {
		mime = value[5:comma]
		payload = value[comma+1:]
	}
	placeholder := map[string]any{
		"type":   "inline_media",
		"mime":   mime,
		"bytes":  len(payload),
		"sha256": sha256Short(payload),
	}
	updated, err := sjson.SetBytes(body, path, placeholder)
	if err != nil {
		return body
	}
	return updated
}

// trimTools 只保留工具名、截断描述、把 parameters 折成 key 列表。
// 完整 JSON Schema 动辄十几 KB，而排障时真正要看的是「有没有这个字段」。
func trimTools(body []byte) []byte {
	tools := gjson.GetBytes(body, "tools")
	if !tools.IsArray() {
		return body
	}
	for i, tool := range tools.Array() {
		base := "tools." + strconv.Itoa(i) + ".function"
		if description := tool.Get("function.description"); len(description.String()) > toolDescriptionLimit {
			body, _ = sjson.SetBytes(body, base+".description",
				truncateText(description.String(), toolDescriptionLimit))
		}
		parameters := tool.Get("function.parameters")
		if !parameters.Exists() {
			continue
		}
		propertyKeys := make([]string, 0, 8)
		parameters.Get("properties").ForEach(func(key, _ gjson.Result) bool {
			propertyKeys = append(propertyKeys, key.String())
			return true
		})
		required := make([]string, 0, 4)
		parameters.Get("required").ForEach(func(_, value gjson.Result) bool {
			required = append(required, value.String())
			return true
		})
		body, _ = sjson.SetBytes(body, base+".parameters", map[string]any{
			"type":          parameters.Get("type").String(),
			"property_keys": propertyKeys,
			"required":      required,
		})
	}
	return body
}

func trimRerankDocuments(body []byte) []byte {
	documents := gjson.GetBytes(body, "documents")
	if !documents.IsArray() || len(documents.Array()) == 0 {
		return body
	}
	trimmed := make([]string, 0, len(documents.Array()))
	for _, document := range documents.Array() {
		trimmed = append(trimmed, truncateText(document.String(), rerankDocLimit))
	}
	body, _ = sjson.SetBytes(body, "documents", trimmed)
	return body
}

func trimEmbeddingInput(body []byte) []byte {
	input := gjson.GetBytes(body, "input")
	if !input.IsArray() || len(input.Array()) == 0 {
		return body
	}
	total := 0
	sample := make([]string, 0, embeddingSampleCount)
	for i, item := range input.Array() {
		total += len(item.String())
		if i < embeddingSampleCount {
			sample = append(sample, truncateText(item.String(), rerankDocLimit))
		}
	}
	body, _ = sjson.SetBytes(body, "input", map[string]any{
		"count":       len(input.Array()),
		"total_chars": total,
		"sample":      sample,
	})
	return body
}

// trimResponseBody 处理上游响应与客户端响应。
//
// 响应侧不按字段路径裁剪：不同上游的返回结构差异太大，逐个列路径必然
// 漏。这里做递归遍历，只把内联媒体字符串换成占位，其余字段全部保留。
func trimResponseBody(body []byte) []byte {
	if len(body) == 0 {
		return body
	}
	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "data:") || strings.HasPrefix(trimmed, "event:") {
		// SSE 已经由 bodySink 做过头尾截断，不再二次处理。
		return body
	}
	if !gjson.ValidBytes(body) {
		return body
	}

	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return body
	}
	if !walkMedia(value) {
		return body
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return body
	}
	return encoded
}

// walkMedia 返回是否发生过替换，没替换就不重新编码，保持原始字节。
func walkMedia(value any) bool {
	changed := false
	switch typed := value.(type) {
	case string:
		return false
	case []any:
		for i := range typed {
			if walkMedia(typed[i]) {
				changed = true
			}
			if text, ok := typed[i].(string); ok && isInlineMedia(text) {
				typed[i] = inlineMediaPlaceholder(text)
				changed = true
			}
		}
	case map[string]any:
		for key := range typed {
			// b64_json 是没有 data: 前缀的裸 base64，按字段名单独识别。
			if text, ok := typed[key].(string); ok {
				if isInlineMedia(text) || (key == "b64_json" && len(text) > 1024) {
					typed[key] = inlineMediaPlaceholder(text)
					changed = true
					continue
				}
			}
			if walkMedia(typed[key]) {
				changed = true
			}
		}
	}
	return changed
}

func isInlineMedia(value string) bool {
	return len(value) > 1024 && strings.HasPrefix(value, "data:")
}

func inlineMediaPlaceholder(value string) map[string]any {
	mime := "application/octet-stream"
	payload := value
	if semi := strings.Index(value, ";base64,"); semi > 5 {
		mime = value[5:semi]
		payload = value[semi+len(";base64,"):]
	}
	return map[string]any{
		"type":   "inline_media",
		"mime":   mime,
		"bytes":  len(payload),
		"sha256": sha256Short(payload),
	}
}

// truncateText 保留头 3/4、尾 1/4，中间插入省略量。
// 头尾都留：报错信息常在尾部，字段名常在头部。
func truncateText(value string, limit int) string {
	if limit <= 0 || len(value) <= limit {
		return value
	}
	head := limit * 3 / 4
	tail := limit - head
	return value[:head] + fmt.Sprintf("…[+%d chars]…", len(value)-limit) + value[len(value)-tail:]
}

func truncateBytes(value []byte, limit int) []byte {
	if limit <= 0 || len(value) <= limit {
		return value
	}
	head := limit * 3 / 4
	tail := limit - head
	out := make([]byte, 0, limit+32)
	out = append(out, value[:head]...)
	out = append(out, fmt.Sprintf("\n<<<trace: truncated %d bytes>>>\n", len(value)-limit)...)
	out = append(out, value[len(value)-tail:]...)
	return out
}

func sha256Hex(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func sha256Short(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])[:16]
}

func nowMillis() int64 {
	return time.Now().UnixMilli()
}
