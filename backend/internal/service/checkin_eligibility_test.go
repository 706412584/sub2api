//go:build unit

package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestValidateCheckinEligibilityMode(t *testing.T) {
	mode, err := ValidateCheckinEligibilityMode("ALL")
	require.NoError(t, err)
	require.Equal(t, CheckinEligibilityModeAll, mode)

	mode, err = ValidateCheckinEligibilityMode(" rules ")
	require.NoError(t, err)
	require.Equal(t, CheckinEligibilityModeRules, mode)

	_, err = ValidateCheckinEligibilityMode("whitelist")
	require.Error(t, err)
}

func TestValidateCheckinEligibilityRules_NormalizesAndRejectsInvalid(t *testing.T) {
	rules, err := ValidateCheckinEligibilityRules([]CheckinEligibilityRuleGroup{
		{
			ID:      "r1",
			Enabled: true,
			Conditions: []CheckinEligibilityRuleCondition{
				{Type: CheckinConditionPaidRechargeAmount, Value: 10.123456},
				{Type: " " + CheckinConditionAccountAgeHours + " ", Value: 24},
			},
		},
		{ID: "empty-disabled", Enabled: false, Conditions: nil},
		{
			ID:      "r1",
			Enabled: true,
			Conditions: []CheckinEligibilityRuleCondition{
				{Type: CheckinConditionEffectiveConsumptionUSD, Value: 5},
			},
		},
	})
	require.NoError(t, err)
	require.Len(t, rules, 2)
	require.Equal(t, 10.1235, rules[0].Conditions[0].Value)
	require.Equal(t, CheckinConditionAccountAgeHours, rules[0].Conditions[1].Type)
	require.Equal(t, "r1-2", rules[1].ID)

	cases := []struct {
		name  string
		rules []CheckinEligibilityRuleGroup
	}{
		{
			name:  "enabled group needs conditions",
			rules: []CheckinEligibilityRuleGroup{{ID: "a", Enabled: true}},
		},
		{
			name: "unsupported condition",
			rules: []CheckinEligibilityRuleGroup{{
				ID: "a", Enabled: true,
				Conditions: []CheckinEligibilityRuleCondition{{Type: "unknown", Value: 1}},
			}},
		},
		{
			name: "duplicate condition type",
			rules: []CheckinEligibilityRuleGroup{{
				ID: "a", Enabled: true,
				Conditions: []CheckinEligibilityRuleCondition{
					{Type: CheckinConditionPaidRechargeAmount, Value: 1},
					{Type: CheckinConditionPaidRechargeAmount, Value: 2},
				},
			}},
		},
		{
			name: "negative threshold",
			rules: []CheckinEligibilityRuleGroup{{
				ID: "a", Enabled: true,
				Conditions: []CheckinEligibilityRuleCondition{{Type: CheckinConditionPaidRechargeAmount, Value: -1}},
			}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateCheckinEligibilityRules(tc.rules)
			require.Error(t, err)
		})
	}
}

func TestEvaluateCheckinEligibility_PrioritiesAndRuleGroups(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	created := now.Add(-48 * time.Hour)
	rules := []CheckinEligibilityRuleGroup{
		{
			ID: "recharge", Enabled: true,
			Conditions: []CheckinEligibilityRuleCondition{{Type: CheckinConditionPaidRechargeAmount, Value: 10}},
		},
		{
			ID: "usage", Enabled: true,
			Conditions: []CheckinEligibilityRuleCondition{
				{Type: CheckinConditionEffectiveConsumptionUSD, Value: 5},
				{Type: CheckinConditionAccountAgeHours, Value: 72},
			},
		},
	}

	t.Run("rule group OR match", func(t *testing.T) {
		result := EvaluateCheckinEligibility(CheckinEligibilityInput{
			Mode: CheckinEligibilityModeRules, Rules: rules, Override: CheckinOverrideInherit,
			Active: true, CreatedAt: created, Now: now, PaidRechargeAmount: 10, EffectiveConsumptionUSD: 5,
		})
		require.True(t, result.Eligible)
		require.Equal(t, checkinEligibilitySourceRule, result.Source)
		require.True(t, result.RuleGroups[0].Matched)
		require.False(t, result.RuleGroups[1].Matched)
		require.True(t, result.RuleGroups[1].Conditions[0].Met)
		require.False(t, result.RuleGroups[1].Conditions[1].Met)
		require.Equal(t, 48.0, result.RuleGroups[1].Conditions[1].Current)
	})

	t.Run("conditions inside a group are ANDed", func(t *testing.T) {
		result := EvaluateCheckinEligibility(CheckinEligibilityInput{
			Mode: CheckinEligibilityModeRules, Rules: rules, Override: CheckinOverrideInherit,
			Active: true, CreatedAt: created, Now: now,
			PaidRechargeAmount: 0, EffectiveConsumptionUSD: 5,
		})
		require.False(t, result.Eligible)
		require.Equal(t, checkinEligibilitySourceIneligible, result.Source)
	})

	t.Run("manual allow bypasses rules", func(t *testing.T) {
		result := EvaluateCheckinEligibility(CheckinEligibilityInput{
			Mode: CheckinEligibilityModeRules, Rules: rules, Override: CheckinOverrideAllow,
			Active: true, CreatedAt: created, Now: now,
		})
		require.True(t, result.Eligible)
		require.Equal(t, checkinEligibilitySourceManualAllow, result.Source)
	})

	t.Run("manual deny overrides all mode", func(t *testing.T) {
		result := EvaluateCheckinEligibility(CheckinEligibilityInput{
			Mode: CheckinEligibilityModeAll, Override: CheckinOverrideDeny,
			Active: true, CreatedAt: created, Now: now,
		})
		require.False(t, result.Eligible)
		require.Equal(t, checkinEligibilitySourceManualDeny, result.Source)
	})

	t.Run("all mode", func(t *testing.T) {
		result := EvaluateCheckinEligibility(CheckinEligibilityInput{
			Mode: CheckinEligibilityModeAll, Override: CheckinOverrideInherit,
			Active: true, CreatedAt: created, Now: now,
		})
		require.True(t, result.Eligible)
		require.Equal(t, checkinEligibilitySourceAllUsers, result.Source)
		require.Nil(t, result.RuleGroups)
	})

	t.Run("disabled account wins", func(t *testing.T) {
		result := EvaluateCheckinEligibility(CheckinEligibilityInput{
			Mode: CheckinEligibilityModeAll, Override: CheckinOverrideAllow,
			Active: false, CreatedAt: created, Now: now,
		})
		require.False(t, result.Eligible)
		require.Equal(t, checkinEligibilitySourceDisabled, result.Source)
	})
}

func TestParseCheckinEligibilityRules(t *testing.T) {
	rules, err := ParseCheckinEligibilityRules(`[{"id":"r","enabled":true,"conditions":[{"type":"paid_recharge_amount","value":20}]}]`)
	require.NoError(t, err)
	require.Len(t, rules, 1)
	require.Equal(t, 20.0, rules[0].Conditions[0].Value)

	_, err = ParseCheckinEligibilityRules(`not-json`)
	require.Error(t, err)

	raw, err := MarshalCheckinEligibilityRules(DefaultCheckinEligibilityRules())
	require.NoError(t, err)
	parsed, err := ParseCheckinEligibilityRules(raw)
	require.NoError(t, err)
	require.Len(t, parsed, 2)
}

func TestCheckinBalanceModeValidation(t *testing.T) {
	for raw, want := range map[string]string{
		"":          CheckinBalanceModeOff,
		"off":       CheckinBalanceModeOff,
		"whitelist": CheckinBalanceModeWhitelist,
		"all":       CheckinBalanceModeAll,
		"only":      CheckinBalanceModeOnly,
		" ONLY ":    CheckinBalanceModeOnly,
		"bogus":     CheckinBalanceModeOff,
	} {
		require.Equal(t, want, NormalizeCheckinBalanceMode(raw), "raw=%q", raw)
	}
	mode, err := ValidateCheckinBalanceMode("only")
	require.NoError(t, err)
	require.Equal(t, CheckinBalanceModeOnly, mode)
	_, err = ValidateCheckinBalanceMode("bogus")
	require.Error(t, err)
}
