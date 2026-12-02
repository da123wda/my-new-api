package trace

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestTrimRequestBodyKeepsSystemPrompt(t *testing.T) {
	systemPrompt := strings.Repeat("sys-", 4000) // 16KB，超过普通消息上限
	body := []byte(`{
		"model": "gpt-4o",
		"messages": [
			{"role": "system", "content": "` + systemPrompt + `"},
			{"role": "user", "content": "` + strings.Repeat("u", 20000) + `"}
		]
	}`)

	trimmed := trimRequestBody(body)
	require.True(t, gjson.ValidBytes(trimmed))
	require.Equal(t, systemPrompt, gjson.GetBytes(trimmed, "messages.0.content").String())
	userContent := gjson.GetBytes(trimmed, "messages.1.content").String()
	require.Less(t, len(userContent), 20000)
	require.Contains(t, userContent, "chars]")
}

func TestTrimRequestBodyReplacesInlineMedia(t *testing.T) {
	payload := strings.Repeat("A", 5000)
	body := []byte(`{
		"model": "gpt-4o",
		"messages": [{"role": "user", "content": [
			{"type": "text", "text": "what is this"},
			{"type": "image_url", "image_url": {"url": "data:image/png;base64,` + payload + `"}}
		]}]
	}`)

	trimmed := trimRequestBody(body)
	media := gjson.GetBytes(trimmed, "messages.0.content.1.image_url.url")
	require.True(t, media.IsObject())
	require.Equal(t, "inline_media", media.Get("type").String())
	require.Equal(t, "image/png", media.Get("mime").String())
	require.Equal(t, int64(len(payload)), media.Get("bytes").Int())
	require.Len(t, media.Get("sha256").String(), 16)
	// 远程 URL 必须原样保留：排查时它是最关键的线索。
	require.Less(t, len(trimmed), len(body))
}

func TestTrimRequestBodyKeepsRemoteMediaURL(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":[
		{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}]}`)
	trimmed := trimRequestBody(body)
	require.Equal(t, "https://example.com/a.png",
		gjson.GetBytes(trimmed, "messages.0.content.0.image_url.url").String())
}

func TestTrimRequestBodyFoldsToolSchema(t *testing.T) {
	body := []byte(`{
		"model": "gpt-4o",
		"tools": [{"type":"function","function":{
			"name":"get_weather",
			"description":"` + strings.Repeat("d", 2000) + `",
			"parameters":{"type":"object","properties":{"city":{"type":"string"},"unit":{"type":"string"}},"required":["city"]}
		}}]
	}`)

	trimmed := trimRequestBody(body)
	require.Equal(t, "get_weather", gjson.GetBytes(trimmed, "tools.0.function.name").String())
	require.Less(t, len(gjson.GetBytes(trimmed, "tools.0.function.description").String()), 600)
	params := gjson.GetBytes(trimmed, "tools.0.function.parameters")
	require.Equal(t, []string{"city", "unit"}, toStrings(params.Get("property_keys")))
	require.Equal(t, []string{"city"}, toStrings(params.Get("required")))
}

func TestTrimRequestBodyDropsLowValueFields(t *testing.T) {
	body := []byte(`{
		"model": "gpt-4o",
		"logit_bias": {"50256": -100},
		"metadata": {"trace": "x"},
		"user": "end-user-42",
		"messages": [{"role":"user","content":"hi","reasoning_content":"long thoughts"}]
	}`)

	trimmed := trimRequestBody(body)
	require.False(t, gjson.GetBytes(trimmed, "logit_bias").Exists())
	require.False(t, gjson.GetBytes(trimmed, "metadata").Exists())
	require.False(t, gjson.GetBytes(trimmed, "messages.0.reasoning_content").Exists())
	require.True(t, strings.HasPrefix(gjson.GetBytes(trimmed, "user").String(), "sha256:"))
	require.Equal(t, "hi", gjson.GetBytes(trimmed, "messages.0.content").String())
}

func TestTrimRequestBodyKeepsUnknownFields(t *testing.T) {
	// 透传字段必须保留：走 DTO 会把它们静默丢掉。
	body := []byte(`{"model":"gpt-4o","vendor_specific_flag":{"a":1},"messages":[]}`)
	trimmed := trimRequestBody(body)
	require.Equal(t, int64(1), gjson.GetBytes(trimmed, "vendor_specific_flag.a").Int())
}

func TestBodySinkKeepsHeadAndTail(t *testing.T) {
	sink := newBodySink(8, 4)
	_, _ = sink.Write([]byte("HEADHEAD"))
	_, _ = sink.Write([]byte("0123456789"))
	_, _ = sink.Write([]byte("TAIL"))

	body, total, truncated := sink.snapshot()
	require.True(t, truncated)
	require.Equal(t, int64(22), total)
	require.Contains(t, string(body), "HEADHEAD")
	require.Contains(t, string(body), "TAIL")
	require.Contains(t, string(body), "dropped")
	require.NotContains(t, string(body), "0123456789")
}

func TestBodySinkNoTruncateWhenFits(t *testing.T) {
	sink := newBodySink(32, 32)
	_, _ = sink.Write([]byte("hello"))
	body, total, truncated := sink.snapshot()
	require.False(t, truncated)
	require.Equal(t, int64(5), total)
	require.Equal(t, "hello", string(body))
}

func TestEncodeHeadersMasksSecrets(t *testing.T) {
	header := map[string][]string{
		"Authorization": {"Bearer sk-secret"},
		"Content-Type":  {"application/json"},
		"X-Api-Key":     {"secret"},
	}
	encoded := encodeHeaders(header)
	require.NotContains(t, encoded, "sk-secret")
	require.NotContains(t, encoded, "secret")
	require.Contains(t, encoded, "application/json")
	require.Contains(t, encoded, "***")
}

func TestTrimResponseBodyReplacesBase64(t *testing.T) {
	payload := strings.Repeat("B", 4000)
	body := []byte(`{"data":[{"b64_json":"` + payload + `"}],"created":1}`)
	trimmed := trimResponseBody(body)
	require.True(t, gjson.ValidBytes(trimmed))
	media := gjson.GetBytes(trimmed, "data.0.b64_json")
	require.Equal(t, "inline_media", media.Get("type").String())
	require.Less(t, len(trimmed), len(body))
}

func TestTrimResponseBodyLeavesSSEUntouched(t *testing.T) {
	body := []byte("data: {\"delta\":\"hi\"}\n\ndata: [DONE]\n\n")
	require.Equal(t, string(body), string(trimResponseBody(body)))
}

func toStrings(result gjson.Result) []string {
	values := make([]string, 0, 4)
	result.ForEach(func(_, value gjson.Result) bool {
		values = append(values, value.String())
		return true
	})
	return values
}
