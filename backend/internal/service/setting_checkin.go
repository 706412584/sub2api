package service

import (
	"context"
	"log/slog"
	"strings"
)

// GetCheckinSettings reads only the settings required by user check-in endpoints.
func (s *SettingService) GetCheckinSettings(ctx context.Context) (*CheckinSettings, error) {
	out := &CheckinSettings{
		RewardMode:       CheckinRewardModeFixed,
		EligibilityMode:  CheckinEligibilityModeRules,
		EligibilityRules: DefaultCheckinEligibilityRules(),
	}
	if s == nil || s.settingRepo == nil {
		return out, nil
	}
	values, err := s.settingRepo.GetMultiple(ctx, []string{
		SettingKeyCheckinEnabled,
		SettingKeyCheckinRewardMode,
		SettingKeyCheckinRewardAmount,
		SettingKeyCheckinRewardMinAmount,
		SettingKeyCheckinRewardMaxAmount,
		SettingKeyCheckinRewardIncrementAmount,
		SettingKeyCheckinRewardIncrementMaxAmount,
		SettingKeyCheckinEligibilityMode,
		SettingKeyCheckinEligibilityRules,
	})
	if err != nil {
		return nil, err
	}
	out.Enabled = values[SettingKeyCheckinEnabled] == "true"
	out.RewardMode = NormalizeCheckinRewardMode(values[SettingKeyCheckinRewardMode])
	out.RewardAmount = parseNonNegativeFloatSetting(values[SettingKeyCheckinRewardAmount])
	out.RewardMinAmount = parseNonNegativeFloatSetting(values[SettingKeyCheckinRewardMinAmount])
	out.RewardMaxAmount = parseNonNegativeFloatSetting(values[SettingKeyCheckinRewardMaxAmount])
	out.RewardIncrementAmount = parseNonNegativeFloatSetting(values[SettingKeyCheckinRewardIncrementAmount])
	out.RewardIncrementMaxAmount = parseNonNegativeFloatSetting(values[SettingKeyCheckinRewardIncrementMaxAmount])
	if rawMode, ok := values[SettingKeyCheckinEligibilityMode]; ok {
		out.EligibilityMode = NormalizeCheckinEligibilityMode(rawMode)
	}
	if rawRules, ok := values[SettingKeyCheckinEligibilityRules]; ok {
		if strings.TrimSpace(rawRules) == "" {
			out.EligibilityRules = []CheckinEligibilityRuleGroup{}
		} else if rules, parseErr := ParseCheckinEligibilityRules(rawRules); parseErr != nil {
			slog.Warn("[Setting] load checkin_eligibility_rules failed; manual grants only", "error", parseErr)
			out.EligibilityRules = []CheckinEligibilityRuleGroup{}
		} else {
			out.EligibilityRules = rules
		}
	}
	return out, nil
}
