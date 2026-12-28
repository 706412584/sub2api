package handler

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func newTurnLimitTestContext(t *testing.T, path string, body []byte) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	return c, rec
}

func turnLimitMessagesBody(assistantTurns int) []byte {
	var b bytes.Buffer
	b.WriteString(`{"model":"test-model","stream":false,"messages":[`)
	for i := 0; i < assistantTurns; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"role":"user","content":"u"},{"role":"assistant","content":"a"}`)
	}
	b.WriteString(`]}`)
	return b.Bytes()
}

func newTurnLimitTestAccount(id int64, turns int) *service.Account {
	return &service.Account{
		ID:   id,
		Name: "limit-relay",
		Extra: map[string]any{
			service.AccountTurnLimitEnabledExtraKey:  true,
			service.AccountTurnLimitMaxTurnsExtraKey: turns,
		},
	}
}

func assertTurnLimitMessage(t *testing.T, message string, limit int) {
	t.Helper()
	require.Contains(t, message, "prompt is too long")
	require.Contains(t, message, "exceeds the context window")
	require.Contains(t, message, "已回复 3 轮")
	require.Contains(t, message, "reached 3 model turns")
	require.Contains(t, message, "session_turn_limit_exceeded")
	if limit != 3 {
		t.Fatalf("unexpected limit %d", limit)
	}
}

func TestAccountTurnLimitTracker_SkipsBlockedAccounts(t *testing.T) {
	account := newTurnLimitTestAccount(7, 3)
	disabled := &service.Account{ID: 8}

	t.Run("blocks at threshold and records exclusion", func(t *testing.T) {
		body := turnLimitMessagesBody(3)
		newTurnLimitTestContext(t, "/v1/messages", body)
		tracker := newAccountTurnLimitTracker(body, service.RequestTurnLimitProtocolAnthropic)

		limit, blocked := tracker.Blocked(disabled)
		require.False(t, blocked)
		require.Zero(t, limit)

		limit, blocked = tracker.Blocked(account)
		require.True(t, blocked)
		require.Equal(t, 3, limit)
		require.True(t, tracker.OnlyBlocked(map[int64]struct{}{7: {}}))
		require.False(t, tracker.OnlyBlocked(map[int64]struct{}{7: {}, 9: {}}))

		failed := map[int64]struct{}{}
		tracker.Restore(failed)
		require.Contains(t, failed, int64(7))
	})

	t.Run("below threshold does not block", func(t *testing.T) {
		body := turnLimitMessagesBody(2)
		newTurnLimitTestContext(t, "/v1/messages", body)
		tracker := newAccountTurnLimitTracker(body, service.RequestTurnLimitProtocolAnthropic)
		_, blocked := tracker.Blocked(account)
		require.False(t, blocked)
		require.False(t, tracker.OnlyBlocked(map[int64]struct{}{7: {}}))
	})

	t.Run("minimum blocked limit is reported", func(t *testing.T) {
		body := turnLimitMessagesBody(5)
		newTurnLimitTestContext(t, "/v1/messages", body)
		tracker := newAccountTurnLimitTracker(body, service.RequestTurnLimitProtocolAnthropic)
		_, blocked := tracker.Blocked(newTurnLimitTestAccount(1, 5))
		require.True(t, blocked)
		_, blocked = tracker.Blocked(newTurnLimitTestAccount(2, 4))
		require.True(t, blocked)
		require.Equal(t, 4, tracker.Limit())
		require.True(t, tracker.OnlyBlocked(map[int64]struct{}{1: {}, 2: {}}))
		require.Equal(t, 4, tracker.Limit())
	})
}

func TestGatewayHandlerWriteAccountTurnLimitError_AnthropicEnvelope(t *testing.T) {
	h := &GatewayHandler{}
	account := newTurnLimitTestAccount(7, 3)
	body := turnLimitMessagesBody(3)

	c, rec := newTurnLimitTestContext(t, "/v1/messages", body)
	tracker := newAccountTurnLimitTracker(body, service.RequestTurnLimitProtocolAnthropic)
	limit, blocked := tracker.Blocked(account)
	require.True(t, blocked)
	require.True(t, tracker.OnlyBlocked(map[int64]struct{}{account.ID: {}}))
	h.writeAccountTurnLimitError(c, service.RequestTurnLimitProtocolAnthropic, limit, false)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	payload := rec.Body.String()
	require.Equal(t, "error", gjson.Get(payload, "type").String())
	require.Equal(t, "invalid_request_error", gjson.Get(payload, "error.type").String())
	require.Equal(t, "context_length_exceeded", gjson.Get(payload, "error.code").String())
	assertTurnLimitMessage(t, gjson.Get(payload, "error.message").String(), 3)
}

func TestGatewayHandlerWriteAccountTurnLimitError_OpenAIEnvelopes(t *testing.T) {
	h := &GatewayHandler{}
	account := newTurnLimitTestAccount(7, 3)
	responsesBody := []byte(`{"model":"gpt-test","input":[{"role":"user","content":"u"},{"role":"assistant","content":"a"},{"role":"user","content":"u"},{"role":"assistant","content":"b"},{"role":"user","content":"u"},{"role":"assistant","content":"c"}],"stream":false}`)

	for _, tc := range []struct {
		name     string
		path     string
		protocol service.RequestTurnLimitProtocol
		body     []byte
	}{
		{name: "responses", path: "/v1/responses", protocol: service.RequestTurnLimitProtocolResponses, body: responsesBody},
		{name: "chat completions", path: "/v1/chat/completions", protocol: service.RequestTurnLimitProtocolChatCompletions, body: turnLimitMessagesBody(3)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := newTurnLimitTestContext(t, tc.path, tc.body)
			tracker := newAccountTurnLimitTracker(tc.body, tc.protocol)
			limit, blocked := tracker.Blocked(account)
			require.True(t, blocked)
			h.writeAccountTurnLimitError(c, tc.protocol, limit, false)
			require.Equal(t, http.StatusBadRequest, rec.Code)
			payload := rec.Body.String()
			require.Equal(t, "invalid_request_error", gjson.Get(payload, "error.type").String())
			require.Equal(t, "context_length_exceeded", gjson.Get(payload, "error.code").String())
			assertTurnLimitMessage(t, gjson.Get(payload, "error.message").String(), 3)
		})
	}
}

func TestOpenAIGatewayHandlerWriteAccountTurnLimitError_Envelopes(t *testing.T) {
	h := &OpenAIGatewayHandler{}
	account := newTurnLimitTestAccount(7, 3)

	t.Run("responses", func(t *testing.T) {
		body := []byte(`{"model":"gpt-test","input":[{"role":"user","content":"u"},{"role":"assistant","content":"a"},{"role":"user","content":"u"},{"role":"assistant","content":"b"},{"role":"user","content":"u"},{"role":"assistant","content":"c"}],"stream":false}`)
		c, rec := newTurnLimitTestContext(t, "/v1/responses", body)
		tracker := newAccountTurnLimitTracker(body, service.RequestTurnLimitProtocolResponses)
		limit, blocked := tracker.Blocked(account)
		require.True(t, blocked)
		h.writeAccountTurnLimitError(c, service.RequestTurnLimitProtocolResponses, limit, false)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		payload := rec.Body.String()
		require.Equal(t, "invalid_request_error", gjson.Get(payload, "error.type").String())
		require.Equal(t, "context_length_exceeded", gjson.Get(payload, "error.code").String())
		assertTurnLimitMessage(t, gjson.Get(payload, "error.message").String(), 3)
	})

	t.Run("chat completions", func(t *testing.T) {
		body := turnLimitMessagesBody(3)
		c, rec := newTurnLimitTestContext(t, "/v1/chat/completions", body)
		tracker := newAccountTurnLimitTracker(body, service.RequestTurnLimitProtocolChatCompletions)
		limit, blocked := tracker.Blocked(account)
		require.True(t, blocked)
		h.writeAccountTurnLimitError(c, service.RequestTurnLimitProtocolChatCompletions, limit, false)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		payload := rec.Body.String()
		require.Equal(t, "invalid_request_error", gjson.Get(payload, "error.type").String())
		require.Equal(t, "context_length_exceeded", gjson.Get(payload, "error.code").String())
		assertTurnLimitMessage(t, gjson.Get(payload, "error.message").String(), 3)
	})

	t.Run("messages anthropic envelope", func(t *testing.T) {
		body := turnLimitMessagesBody(3)
		c, rec := newTurnLimitTestContext(t, "/v1/messages", body)
		tracker := newAccountTurnLimitTracker(body, service.RequestTurnLimitProtocolAnthropic)
		limit, blocked := tracker.Blocked(account)
		require.True(t, blocked)
		h.writeAccountTurnLimitError(c, service.RequestTurnLimitProtocolAnthropic, limit, false)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		payload := rec.Body.String()
		require.Equal(t, "error", gjson.Get(payload, "type").String())
		require.Equal(t, "invalid_request_error", gjson.Get(payload, "error.type").String())
		require.Equal(t, "context_length_exceeded", gjson.Get(payload, "error.code").String())
		assertTurnLimitMessage(t, gjson.Get(payload, "error.message").String(), 3)
	})
}

func TestGatewayHandlerWriteAccountTurnLimitError_GeminiEnvelope(t *testing.T) {
	h := &GatewayHandler{}
	account := newTurnLimitTestAccount(7, 3)
	body := []byte(`{"contents":[
		{"role":"user","parts":[{"text":"u"}]},
		{"role":"model","parts":[{"text":"a"}]},
		{"role":"user","parts":[{"text":"u"}]},
		{"role":"model","parts":[{"text":"b"}]},
		{"role":"user","parts":[{"text":"u"}]},
		{"role":"model","parts":[{"text":"c"}]}
	]}`)
	c, rec := newTurnLimitTestContext(t, "/v1beta/models/gemini:generateContent", body)
	tracker := newAccountTurnLimitTracker(body, service.RequestTurnLimitProtocolGemini)
	limit, blocked := tracker.Blocked(account)
	require.True(t, blocked)
	h.writeAccountTurnLimitError(c, service.RequestTurnLimitProtocolGemini, limit, false)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	payload := rec.Body.String()
	require.Equal(t, int64(http.StatusBadRequest), gjson.Get(payload, "error.code").Int())
	assertTurnLimitMessage(t, gjson.Get(payload, "error.message").String(), 3)
}

func TestAccountTurnLimitTracker_CompactAndStateful(t *testing.T) {
	account := newTurnLimitTestAccount(7, 3)
	responsesBody := []byte(`{"model":"gpt-test","input":[{"role":"user","content":"u"},{"role":"assistant","content":"a"},{"role":"user","content":"u"},{"role":"assistant","content":"b"},{"role":"user","content":"u"},{"role":"assistant","content":"c"}]}`)

	t.Run("explicit compact bypass", func(t *testing.T) {
		tracker := newAccountTurnLimitTracker(responsesBody, service.RequestTurnLimitProtocolResponses)
		tracker.skip = true
		_, blocked := tracker.Blocked(account)
		require.False(t, blocked)
		require.False(t, tracker.OnlyBlocked(map[int64]struct{}{account.ID: {}}))
	})

	t.Run("generic responses request is not bypassed by path alone", func(t *testing.T) {
		newTurnLimitTestContext(t, "/v1/responses/compact", responsesBody)
		tracker := newAccountTurnLimitTracker(responsesBody, service.RequestTurnLimitProtocolResponses)
		_, blocked := tracker.Blocked(account)
		require.True(t, blocked)
	})

	t.Run("stateful responses request fails closed for limited account", func(t *testing.T) {
		stateful := []byte(`{"model":"gpt-test","previous_response_id":"resp_1","input":[{"role":"user","content":"u"},{"role":"assistant","content":"a"}]}`)
		tracker := newAccountTurnLimitTracker(stateful, service.RequestTurnLimitProtocolResponses)
		_, blocked := tracker.Blocked(account)
		require.True(t, blocked)
	})

	t.Run("stateful responses request allowed for unlimited account", func(t *testing.T) {
		stateful := []byte(`{"model":"gpt-test","previous_response_id":"resp_1","input":[{"role":"user","content":"u"},{"role":"assistant","content":"a"}]}`)
		tracker := newAccountTurnLimitTracker(stateful, service.RequestTurnLimitProtocolResponses)
		_, blocked := tracker.Blocked(&service.Account{ID: 9})
		require.False(t, blocked)
	})
}
