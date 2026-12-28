package service

import (
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/tidwall/gjson"
)

const (
	// AccountTurnLimitEnabledExtraKey enables the per-account model turn limit.
	AccountTurnLimitEnabledExtraKey = "turn_limit_enabled"
	// AccountTurnLimitMaxTurnsExtraKey stores the per-account turn cap.
	AccountTurnLimitMaxTurnsExtraKey = "turn_limit_max_turns"
	// DefaultTurnLimitMaxTurns leaves headroom below relay hard caps (~99/105
	// assistant replies) and above cc-haha's default proactive compaction (90).
	DefaultTurnLimitMaxTurns = 95
	// MaxTurnLimitMaxTurns bounds operator input.
	MaxTurnLimitMaxTurns = 10000
)

// RequestTurnLimitProtocol identifies the inbound request body shape.
type RequestTurnLimitProtocol string

const (
	RequestTurnLimitProtocolAnthropic       RequestTurnLimitProtocol = "messages"
	RequestTurnLimitProtocolChatCompletions RequestTurnLimitProtocol = "chat_completions"
	RequestTurnLimitProtocolResponses       RequestTurnLimitProtocol = "responses"
	RequestTurnLimitProtocolGemini          RequestTurnLimitProtocol = "gemini"
)

func (a *Account) IsTurnLimitEnabled() bool {
	if a == nil {
		return false
	}
	return a.getExtraBool(AccountTurnLimitEnabledExtraKey)
}

func (a *Account) GetTurnLimitMaxTurns() int {
	if a != nil && a.Extra != nil {
		if value, ok := a.Extra[AccountTurnLimitMaxTurnsExtraKey]; ok {
			if turns := parseExtraInt(value); turns > 0 {
				if turns > MaxTurnLimitMaxTurns {
					return MaxTurnLimitMaxTurns
				}
				return turns
			}
		}
	}
	return DefaultTurnLimitMaxTurns
}

// TurnLimitExceeded returns the assistant turn count in body and whether it
// reaches the account's configured cap. Requests whose full history cannot be
// derived from the body (stateful Responses requests) fail closed for limited
// accounts instead of silently bypassing the cap.
func (a *Account) TurnLimitExceeded(body []byte, protocol RequestTurnLimitProtocol) (turns, limit int, exceeded bool) {
	if a == nil || !a.IsTurnLimitEnabled() {
		return 0, 0, false
	}
	limit = a.GetTurnLimitMaxTurns()
	turns, known := CountRequestAssistantTurns(body, protocol)
	if !known {
		return 0, limit, true
	}
	return turns, limit, turns >= limit
}

// CountRequestAssistantTurns extracts assistant replies from an API request
// body. The second return value is false when the conversation is stateful and
// its total turn count cannot be derived from the request alone.
//
// Unlike cc-haha's internal session messages (where content blocks of one reply
// share a trusted message.id), gateway request bodies only carry client-supplied
// ids. Those ids are intentionally ignored so a client cannot collapse many
// assistant replies into one counted turn; normalized API bodies already carry
// one entry per assistant reply. Counting streams over gjson without
// materializing slices or maps proportional to the request size.
func CountRequestAssistantTurns(body []byte, protocol RequestTurnLimitProtocol) (int, bool) {
	if len(body) == 0 {
		return 0, false
	}
	root := parseRawJSONView(body)
	if !root.Exists() || !root.IsObject() {
		return 0, false
	}

	switch protocol {
	case RequestTurnLimitProtocolAnthropic, RequestTurnLimitProtocolChatCompletions:
		messages := root.Get("messages")
		if !messages.Exists() || !messages.IsArray() {
			return 0, true
		}
		turns := 0
		messages.ForEach(func(_, message gjson.Result) bool {
			if !message.IsObject() {
				return true
			}
			if strings.EqualFold(strings.TrimSpace(message.Get("role").String()), "assistant") {
				turns++
				if turns >= MaxTurnLimitMaxTurns {
					return false
				}
			}
			return true
		})
		return turns, true

	case RequestTurnLimitProtocolResponses:
		if strings.TrimSpace(root.Get("previous_response_id").String()) != "" ||
			strings.TrimSpace(root.Get("conversation").String()) != "" {
			return 0, false
		}
		input := root.Get("input")
		if !input.Exists() || !input.IsArray() {
			return 0, true
		}
		return countResponsesInputAssistantTurns(input), true

	case RequestTurnLimitProtocolGemini:
		if strings.TrimSpace(root.Get("previous_interaction_id").String()) != "" {
			return 0, false
		}
		entries := root.Get("contents")
		if !entries.Exists() || !entries.IsArray() {
			entries = root.Get("input")
		}
		if !entries.Exists() || !entries.IsArray() {
			return 0, true
		}
		turns := 0
		entries.ForEach(func(_, item gjson.Result) bool {
			if !item.IsObject() {
				return true
			}
			role := strings.ToLower(strings.TrimSpace(item.Get("role").String()))
			if role == "model" || role == "assistant" {
				turns++
				if turns >= MaxTurnLimitMaxTurns {
					return false
				}
			}
			return true
		})
		return turns, true
	}
	return 0, false
}

// countResponsesInputAssistantTurns counts model replies in a Responses API
// input list. A single model reply can emit several contiguous output items
// (reasoning, message, function_call, ...), so contiguous output items count as
// one turn; a non-assistant item (user message, function_call_output, ...) ends
// the current reply.
func countResponsesInputAssistantTurns(input gjson.Result) int {
	inAssistantReply := false
	turns := 0
	input.ForEach(func(_, item gjson.Result) bool {
		if !responsesAssistantItem(item) {
			inAssistantReply = false
			return true
		}
		if !inAssistantReply {
			turns++
			inAssistantReply = true
			if turns >= MaxTurnLimitMaxTurns {
				return false
			}
		}
		return true
	})
	return turns
}

func responsesAssistantItem(item gjson.Result) bool {
	if !item.IsObject() {
		return false
	}
	itemType := strings.ToLower(strings.TrimSpace(item.Get("type").String()))
	role := strings.ToLower(strings.TrimSpace(item.Get("role").String()))
	switch itemType {
	case "message", "":
		return role == "assistant"
	case "reasoning", "function_call", "custom_tool_call", "local_shell_call",
		"computer_call", "web_search_call", "file_search_call", "code_interpreter_call",
		"image_generation_call", "mcp_call", "mcp_approval_request", "apply_patch_call":
		return true
	default:
		// Tool outputs (function_call_output, custom_tool_call_output, ...) are
		// client/tool roles, not assistant replies.
		return role == "assistant" && !strings.HasSuffix(itemType, "_output")
	}
}

func validateAccountTurnLimitMaxTurns(value int) error {
	if value < 1 || value > MaxTurnLimitMaxTurns {
		return infraerrors.BadRequest(
			"ACCOUNT_TURN_LIMIT_MAX_TURNS_INVALID",
			"turn_limit_max_turns must be between 1 and 10000",
		)
	}
	return nil
}

// applyAccountTurnLimitSettings writes explicit turn-limit fields into Extra.
// Raw turn-limit keys from Extra are never trusted; callers delete them first.
func applyAccountTurnLimitSettings(extra map[string]any, enabled *bool, maxTurns *int) (map[string]any, error) {
	if enabled == nil && maxTurns == nil {
		return extra, nil
	}
	if maxTurns != nil {
		if err := validateAccountTurnLimitMaxTurns(*maxTurns); err != nil {
			return nil, err
		}
	}
	if extra == nil {
		extra = make(map[string]any, 2)
	}
	if maxTurns != nil {
		extra[AccountTurnLimitMaxTurnsExtraKey] = *maxTurns
	}
	if enabled != nil {
		if *enabled {
			extra[AccountTurnLimitEnabledExtraKey] = true
			if maxTurns == nil {
				if _, ok := extra[AccountTurnLimitMaxTurnsExtraKey]; !ok {
					extra[AccountTurnLimitMaxTurnsExtraKey] = DefaultTurnLimitMaxTurns
				}
			}
		} else {
			delete(extra, AccountTurnLimitEnabledExtraKey)
		}
	}
	return extra, nil
}
