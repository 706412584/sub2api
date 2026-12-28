package handler

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

const (
	turnLimitErrorType = "invalid_request_error"
	// Report a context-overflow code/message so ordinary clients trigger their
	// automatic context compaction; keep session_turn_limit_exceeded in the
	// message so cc-haha can also parse the relay turn cap and trim before
	// summarizing.
	turnLimitErrorCode = "context_length_exceeded"
)

func formatAccountTurnLimitErrorMessage(limit int) string {
	return fmt.Sprintf(
		"prompt is too long: 当前会话模型已回复 %d 轮，达到上限。This conversation has reached %d model turns and exceeds the context window. session_turn_limit_exceeded",
		limit, limit,
	)
}

// accountTurnLimitTracker evaluates per-account turn limits for one request.
// Assistant turns are extracted from the request body at most once; accounts
// whose configured limit is reached are recorded so selection can skip them and
// only surface the context-overflow error when no other account can serve.
type accountTurnLimitTracker struct {
	protocol service.RequestTurnLimitProtocol
	body     []byte
	skip     bool

	counted bool
	turns   int
	known   bool

	blocked  map[int64]int
	minLimit int
}

func newAccountTurnLimitTracker(body []byte, protocol service.RequestTurnLimitProtocol) *accountTurnLimitTracker {
	return &accountTurnLimitTracker{
		protocol: protocol,
		body:     body,
	}
}

// Blocked reports whether account has an enabled turn limit reached by this
// request. Reached accounts are recorded for the lifetime of the request.
// Stateful requests whose history cannot be derived from the body fail closed
// for limited accounts instead of silently bypassing the cap.
func (t *accountTurnLimitTracker) Blocked(account *service.Account) (int, bool) {
	if t == nil || t.skip || account == nil || !account.IsTurnLimitEnabled() {
		return 0, false
	}
	if !t.counted {
		t.counted = true
		t.turns, t.known = service.CountRequestAssistantTurns(t.body, t.protocol)
	}
	limit := account.GetTurnLimitMaxTurns()
	if t.known && t.turns < limit {
		return 0, false
	}
	if t.blocked == nil {
		t.blocked = make(map[int64]int)
	}
	if _, exists := t.blocked[account.ID]; !exists {
		logger.L().Info("gateway.account_turn_limit_skipped_account",
			zap.Int64("account_id", account.ID),
			zap.String("account_name", account.Name),
			zap.Int("turns", t.turns),
			zap.Int("limit", limit),
			zap.Bool("unknown_history", !t.known),
		)
	}
	t.blocked[account.ID] = limit
	if t.minLimit == 0 || limit < t.minLimit {
		t.minLimit = limit
	}
	return limit, true
}

func (t *accountTurnLimitTracker) Turns() int {
	if t == nil {
		return 0
	}
	return t.turns
}

// OnlyBlocked reports whether every failed/excluded candidate in failedIDs was
// skipped by this request's turn limit. A false result means another exclusion
// reason (upstream failure, policy denial, ...) should keep its existing error.
func (t *accountTurnLimitTracker) OnlyBlocked(failedIDs map[int64]struct{}) bool {
	if t == nil || len(t.blocked) == 0 || len(failedIDs) == 0 {
		return false
	}
	minLimit := 0
	for id := range failedIDs {
		limit, ok := t.blocked[id]
		if !ok {
			return false
		}
		if minLimit == 0 || limit < minLimit {
			minLimit = limit
		}
	}
	t.minLimit = minLimit
	return true
}

// Restore re-adds turn-limit exclusions after a failover-state reset such as
// the 503 single-account backoff clearing FailedAccountIDs.
func (t *accountTurnLimitTracker) Restore(failedIDs map[int64]struct{}) {
	if t == nil || failedIDs == nil {
		return
	}
	for id := range t.blocked {
		failedIDs[id] = struct{}{}
	}
}

func (t *accountTurnLimitTracker) Limit() int {
	if t != nil && t.minLimit > 0 {
		return t.minLimit
	}
	return service.DefaultTurnLimitMaxTurns
}

func (h *GatewayHandler) writeAccountTurnLimitError(
	c *gin.Context,
	protocol service.RequestTurnLimitProtocol,
	limit int,
	streamStarted bool,
) {
	message := formatAccountTurnLimitErrorMessage(limit)
	logger.L().Info("gateway.account_turn_limit_rejected", zap.Int("limit", limit), zap.String("protocol", string(protocol)))
	if protocol == service.RequestTurnLimitProtocolGemini {
		googleErrorWithType(c, http.StatusBadRequest, turnLimitErrorType, turnLimitErrorCode, message)
		return
	}
	if protocol == service.RequestTurnLimitProtocolAnthropic {
		h.handleStreamingAwareErrorWithCode(c, http.StatusBadRequest, turnLimitErrorType, turnLimitErrorCode, message, streamStarted)
		return
	}
	if streamStarted {
		h.handleStreamingAwareErrorWithCode(c, http.StatusBadRequest, turnLimitErrorType, turnLimitErrorCode, message, true)
		return
	}
	c.JSON(http.StatusBadRequest, gin.H{
		"error": gin.H{
			"type":    turnLimitErrorType,
			"code":    turnLimitErrorCode,
			"message": message,
		},
	})
}

func (h *OpenAIGatewayHandler) writeAccountTurnLimitError(
	c *gin.Context,
	protocol service.RequestTurnLimitProtocol,
	limit int,
	streamStarted bool,
) {
	message := formatAccountTurnLimitErrorMessage(limit)
	logger.L().Info("gateway.account_turn_limit_rejected", zap.Int("limit", limit), zap.String("protocol", string(protocol)))
	if protocol == service.RequestTurnLimitProtocolAnthropic {
		h.anthropicTurnLimitError(c, message, streamStarted)
		return
	}
	h.handleStreamingAwareErrorWithCode(c, http.StatusBadRequest, turnLimitErrorType, turnLimitErrorCode, message, streamStarted, false)
}

func (h *OpenAIGatewayHandler) anthropicTurnLimitError(c *gin.Context, message string, streamStarted bool) {
	payload := gin.H{
		"type": "error",
		"error": gin.H{
			"type":    turnLimitErrorType,
			"code":    turnLimitErrorCode,
			"message": message,
		},
	}
	if streamStarted {
		flusher, ok := c.Writer.(http.Flusher)
		if !ok {
			return
		}
		data, err := json.Marshal(payload)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(c.Writer, "event: error\ndata: %s\n\n", data)
		flusher.Flush()
		return
	}
	c.JSON(http.StatusBadRequest, payload)
}
