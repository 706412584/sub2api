//go:build unit

package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func buildMessagesRequestBody(turns int) []byte {
	var b strings.Builder
	b.WriteString(`{"model":"test-model","messages":[`)
	for i := 0; i < turns; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"role":"user","content":"hi"},{"role":"assistant","content":"ok"}`)
	}
	b.WriteString(`]}`)
	return []byte(b.String())
}

func TestCountRequestAssistantTurns_AnthropicAndChatMessages(t *testing.T) {
	body := buildMessagesRequestBody(95)
	turns, ok := CountRequestAssistantTurns(body, RequestTurnLimitProtocolAnthropic)
	require.True(t, ok)
	require.Equal(t, 95, turns)

	turns, ok = CountRequestAssistantTurns(body, RequestTurnLimitProtocolChatCompletions)
	require.True(t, ok)
	require.Equal(t, 95, turns)

	// Client-supplied ids are untrusted and must not let repeated assistant
	// entries collapse into fewer counted turns.
	split := []byte(`{"messages":[
		{"role":"user","content":"hi"},
		{"role":"assistant","id":"reply-1","content":"a"},
		{"role":"assistant","id":"reply-1","content":"b"},
		{"role":"user","content":"again"},
		{"role":"assistant","message":{"id":"reply-1"},"content":"c"}
	]}`)
	turns, ok = CountRequestAssistantTurns(split, RequestTurnLimitProtocolAnthropic)
	require.True(t, ok)
	require.Equal(t, 3, turns)
}

func TestCountRequestAssistantTurns_Responses(t *testing.T) {
	body := []byte(`{"model":"gpt-test","input":[
		{"type":"message","role":"user","content":"hi"},
		{"type":"reasoning","id":"rs_1"},
		{"type":"function_call","id":"fc_1","call_id":"c1","name":"tool","arguments":"{}"},
		{"type":"function_call","id":"fc_2","call_id":"c2","name":"tool","arguments":"{}"},
		{"type":"function_call_output","call_id":"c1","output":"ok"},
		{"type":"function_call_output","call_id":"c2","output":"ok"},
		{"type":"message","role":"assistant","id":"msg_1","content":[{"type":"output_text","text":"done"}]},
		{"type":"message","role":"user","content":"next"},
		{"role":"assistant","content":"last"}
	]}`)
	turns, ok := CountRequestAssistantTurns(body, RequestTurnLimitProtocolResponses)
	require.True(t, ok)
	require.Equal(t, 3, turns)

	// Repeating an item id across separate model replies must not collapse turns.
	repeatedIDs := []byte(`{"model":"gpt-test","input":[
		{"role":"assistant","id":"same","content":"a"},
		{"role":"user","content":"u"},
		{"role":"assistant","id":"same","content":"b"}
	]}`)
	turns, ok = CountRequestAssistantTurns(repeatedIDs, RequestTurnLimitProtocolResponses)
	require.True(t, ok)
	require.Equal(t, 2, turns)

	stateful := []byte(`{"model":"gpt-test","previous_response_id":"resp_1","input":[{"role":"assistant","content":"x"}]}`)
	_, ok = CountRequestAssistantTurns(stateful, RequestTurnLimitProtocolResponses)
	require.False(t, ok)

	withConversation := []byte(`{"model":"gpt-test","conversation":"conv_1","input":[{"role":"assistant","content":"x"}]}`)
	_, ok = CountRequestAssistantTurns(withConversation, RequestTurnLimitProtocolResponses)
	require.False(t, ok)

	stringInput := []byte(`{"model":"gpt-test","input":"just a prompt"}`)
	turns, ok = CountRequestAssistantTurns(stringInput, RequestTurnLimitProtocolResponses)
	require.True(t, ok)
	require.Zero(t, turns)
}

func TestCountRequestAssistantTurns_Gemini(t *testing.T) {
	body := []byte(`{"contents":[
		{"role":"user","parts":[{"text":"hi"}]},
		{"role":"model","parts":[{"text":"ok"}]},
		{"role":"user","parts":[{"text":"again"}]},
		{"role":"model","parts":[{"text":"ok"}]}
	]}`)
	turns, ok := CountRequestAssistantTurns(body, RequestTurnLimitProtocolGemini)
	require.True(t, ok)
	require.Equal(t, 2, turns)

	interactions := []byte(`{"model":"gemini-test","input":[
		{"role":"user","content":"hi"},
		{"role":"model","content":"ok"},
		{"role":"user","content":"again"},
		{"role":"model","content":"ok"}
	]}`)
	turns, ok = CountRequestAssistantTurns(interactions, RequestTurnLimitProtocolGemini)
	require.True(t, ok)
	require.Equal(t, 2, turns)

	stateful := []byte(`{"model":"gemini-test","previous_interaction_id":"int_1","input":[{"role":"model","content":"ok"}]}`)
	_, ok = CountRequestAssistantTurns(stateful, RequestTurnLimitProtocolGemini)
	require.False(t, ok)
}

func TestAccountTurnLimitConfigAndThreshold(t *testing.T) {
	account := &Account{Extra: map[string]any{AccountTurnLimitEnabledExtraKey: true}}
	require.True(t, account.IsTurnLimitEnabled())
	require.Equal(t, DefaultTurnLimitMaxTurns, account.GetTurnLimitMaxTurns())

	body94 := buildMessagesRequestBody(94)
	turns, limit, exceeded := account.TurnLimitExceeded(body94, RequestTurnLimitProtocolAnthropic)
	require.Equal(t, 94, turns)
	require.Equal(t, 95, limit)
	require.False(t, exceeded)

	turns, limit, exceeded = account.TurnLimitExceeded(buildMessagesRequestBody(95), RequestTurnLimitProtocolAnthropic)
	require.Equal(t, 95, turns)
	require.Equal(t, 95, limit)
	require.True(t, exceeded)

	account.Extra[AccountTurnLimitMaxTurnsExtraKey] = float64(80)
	require.Equal(t, 80, account.GetTurnLimitMaxTurns())
	_, _, exceeded = account.TurnLimitExceeded(buildMessagesRequestBody(80), RequestTurnLimitProtocolAnthropic)
	require.True(t, exceeded)

	account.Extra[AccountTurnLimitMaxTurnsExtraKey] = 0
	require.Equal(t, DefaultTurnLimitMaxTurns, account.GetTurnLimitMaxTurns())

	disabled := &Account{Extra: map[string]any{AccountTurnLimitMaxTurnsExtraKey: 10}}
	_, _, exceeded = disabled.TurnLimitExceeded(buildMessagesRequestBody(100), RequestTurnLimitProtocolAnthropic)
	require.False(t, exceeded)

	statefulBody := []byte(`{"previous_response_id":"resp_1","input":[{"role":"assistant","content":"x"}]}`)
	_, _, exceeded = account.TurnLimitExceeded(statefulBody, RequestTurnLimitProtocolResponses)
	require.True(t, exceeded, "stateful request history is unverifiable; limited accounts fail closed")

	account.Extra[AccountTurnLimitMaxTurnsExtraKey] = MaxTurnLimitMaxTurns + 500
	require.Equal(t, MaxTurnLimitMaxTurns, account.GetTurnLimitMaxTurns())
}

func TestApplyAccountTurnLimitSettings(t *testing.T) {
	enabled := true
	maxTurns := 120
	extra, err := applyAccountTurnLimitSettings(map[string]any{
		AccountTurnLimitEnabledExtraKey: false,
	}, &enabled, nil)
	require.NoError(t, err)
	require.Equal(t, true, extra[AccountTurnLimitEnabledExtraKey])
	require.Equal(t, DefaultTurnLimitMaxTurns, extra[AccountTurnLimitMaxTurnsExtraKey])

	extra, err = applyAccountTurnLimitSettings(extra, &enabled, &maxTurns)
	require.NoError(t, err)
	require.Equal(t, 120, extra[AccountTurnLimitMaxTurnsExtraKey])

	disabled := false
	extra, err = applyAccountTurnLimitSettings(extra, &disabled, nil)
	require.NoError(t, err)
	require.NotContains(t, extra, AccountTurnLimitEnabledExtraKey)
	require.Equal(t, 120, extra[AccountTurnLimitMaxTurnsExtraKey])

	_, err = applyAccountTurnLimitSettings(nil, &enabled, turnLimitIntPtr(0))
	require.Error(t, err)
	_, err = applyAccountTurnLimitSettings(nil, &enabled, turnLimitIntPtr(MaxTurnLimitMaxTurns+1))
	require.Error(t, err)
}

func TestBuildAccountForCreate_AppliesTurnLimitFields(t *testing.T) {
	enabled := true
	maxTurns := 88
	rawExtra := map[string]any{
		AccountTurnLimitEnabledExtraKey:  false,
		AccountTurnLimitMaxTurnsExtraKey: 5,
	}
	account, err := buildAccountForCreate(&CreateAccountInput{
		Name:              "turn-limit",
		Platform:          PlatformAnthropic,
		Type:              AccountTypeAPIKey,
		Credentials:       map[string]any{"api_key": "sk-test"},
		Extra:             rawExtra,
		TurnLimitEnabled:  &enabled,
		TurnLimitMaxTurns: &maxTurns,
	}, rawExtra)
	require.NoError(t, err)
	require.Equal(t, true, account.Extra[AccountTurnLimitEnabledExtraKey])
	require.Equal(t, 88, account.Extra[AccountTurnLimitMaxTurnsExtraKey])
	require.True(t, account.IsTurnLimitEnabled())
	require.Equal(t, 88, account.GetTurnLimitMaxTurns())

	_, err = buildAccountForCreate(&CreateAccountInput{
		Name:              "turn-limit-invalid",
		Platform:          PlatformAnthropic,
		Type:              AccountTypeAPIKey,
		Credentials:       map[string]any{"api_key": "sk-test"},
		TurnLimitEnabled:  &enabled,
		TurnLimitMaxTurns: turnLimitIntPtr(0),
	}, map[string]any{})
	require.Error(t, err)
}

func turnLimitIntPtr(v int) *int { return &v }
