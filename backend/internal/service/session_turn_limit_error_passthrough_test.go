package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const xingchiTurnLimitErrorBody = `{"error":{"code":"session_turn_limit_exceeded","message":"当前会话模型已回复 100 轮，达到上限。Codex 请输入 /compact 压缩上下文后继续，或输入 /new 新开会话；其他客户端请新建对话。This conversation has reached 100 model turns. Run /compact to continue with a summarized context, or /new to start a new session.","type":"invalid_request_error"}}`

func TestGatewayHandleErrorResponse_SessionTurnLimitCodePreserved(t *testing.T) {
	gin.SetMode(gin.TestMode)
	account := &Account{ID: 21, Platform: PlatformAnthropic, Type: AccountTypeAPIKey}
	newResponse := func() *http.Response {
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(xingchiTurnLimitErrorBody)),
		}
	}

	t.Run("raw body passthrough before SSE starts", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)

		_, err := (&GatewayService{}).handleErrorResponse(context.Background(), newResponse(), c, account)
		require.Error(t, err)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Equal(t, xingchiTurnLimitErrorBody, rec.Body.String())
		require.Contains(t, rec.Body.String(), "session_turn_limit_exceeded")
	})

	t.Run("keepalive SSE error keeps code in message", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		const ping = "data: {\"type\": \"ping\"}\n\n"
		c.Header("Content-Type", "text/event-stream")
		_, err := c.Writer.WriteString(ping)
		require.NoError(t, err)
		c.Writer.Flush()

		_, err = (&GatewayService{}).handleErrorResponse(context.Background(), newResponse(), c, account)
		require.Error(t, err)
		payload := requireGatewayKeepaliveErrorEvent(t, rec.Body.String(), ping)
		require.Contains(t, payload.Error.Message, "session_turn_limit_exceeded")
		require.Contains(t, payload.Error.Message, "已回复 100 轮")
		require.Contains(t, payload.Error.Message, "reached 100 model turns")
	})
}

func TestOpenAICompatAnthropicErrorResponse_SessionTurnLimitCodePreserved(t *testing.T) {
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	c, rec := newOpenAIUpstreamErrorTestContext(t)

	resp := &http.Response{
		StatusCode: http.StatusBadRequest,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(xingchiTurnLimitErrorBody)),
	}
	_, err := svc.handleAnthropicErrorResponse(resp, c, newOpenAIUpstreamErrorTestAccount(), "claude-sonnet-4-6")
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	body := rec.Body.String()
	require.Equal(t, "error", gjson.Get(body, "type").String())
	require.Equal(t, "invalid_request_error", gjson.Get(body, "error.type").String())
	message := gjson.Get(body, "error.message").String()
	require.Contains(t, message, "session_turn_limit_exceeded")
	require.Contains(t, message, "已回复 100 轮")
	require.Contains(t, message, "reached 100 model turns")
}

func TestOpenAIPassthroughErrorResponse_SessionTurnLimitCodePreserved(t *testing.T) {
	rec, c := newOpenAIPassthroughErrorTestContext()
	forwardOpenAIPassthroughErrorForTest(t, c, http.StatusBadRequest, xingchiTurnLimitErrorBody, map[string]any{"api_key": "sk-test"})
	require.Equal(t, http.StatusBadRequest, rec.Code)

	body := rec.Body.String()
	require.Equal(t, "invalid_request_error", gjson.Get(body, "error.type").String())
	require.Equal(t, "session_turn_limit_exceeded", gjson.Get(body, "error.code").String())
	message := gjson.Get(body, "error.message").String()
	require.Contains(t, message, "已回复 100 轮")
	require.Contains(t, message, "reached 100 model turns")
}
