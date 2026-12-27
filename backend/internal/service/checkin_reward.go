package service

import (
	cryptorand "crypto/rand"
	"fmt"
	"math"
	"math/big"
	"strings"
)

const (
	CheckinRewardModeFixed     = "fixed"
	CheckinRewardModeRandom    = "random"
	CheckinRewardModeIncrement = "increment"
)

const (
	DefaultCheckinRewardMinAmount          = 0.10
	DefaultCheckinRewardMaxAmount          = 0.50
	DefaultCheckinRewardIncrementAmount    = 0.10
	DefaultCheckinRewardIncrementMaxAmount = 5.00
	checkinRewardMaxCents                  = int64(CheckinMaxRewardAmount * 100)
)

// NormalizeCheckinRewardMode maps unknown/empty values to the legacy fixed mode.
func NormalizeCheckinRewardMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case CheckinRewardModeRandom:
		return CheckinRewardModeRandom
	case CheckinRewardModeIncrement:
		return CheckinRewardModeIncrement
	default:
		return CheckinRewardModeFixed
	}
}

// ValidateCheckinRewardMode validates an admin-provided reward mode.
func ValidateCheckinRewardMode(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		return CheckinRewardModeFixed, nil
	}
	switch mode {
	case CheckinRewardModeFixed, CheckinRewardModeRandom, CheckinRewardModeIncrement:
		return mode, nil
	default:
		return "", fmt.Errorf("checkin_reward_mode must be fixed, random or increment")
	}
}

// normalizeCheckinRewardSettingAmount keeps stored/configured amounts finite,
// non-negative, capped and rounded to two decimals.
func normalizeCheckinRewardSettingAmount(amount float64) float64 {
	if math.IsNaN(amount) || math.IsInf(amount, 0) || amount < 0 {
		return 0
	}
	if amount > CheckinMaxRewardAmount {
		amount = CheckinMaxRewardAmount
	}
	return math.Round(amount*100) / 100
}

func validateCheckinRewardSettingAmounts(mode string, base, minAmount, maxAmount, incrementAmount, incrementMaxAmount float64) error {
	switch mode {
	case CheckinRewardModeRandom:
		if minAmount <= 0 || maxAmount <= 0 || minAmount > maxAmount {
			return fmt.Errorf("random reward mode requires 0 < checkin_reward_min_amount <= checkin_reward_max_amount")
		}
	case CheckinRewardModeIncrement:
		if base <= 0 || incrementAmount <= 0 || incrementMaxAmount < base {
			return fmt.Errorf("increment reward mode requires checkin_reward_amount > 0, checkin_reward_increment_amount > 0 and checkin_reward_increment_max_amount >= checkin_reward_amount")
		}
	}
	return nil
}

// resolveCheckinClaimReward computes the reward for one claim.
// Random mode returns 0 when misconfigured; increment mode clamps at its cap.
func resolveCheckinClaimReward(settings *CheckinSettings, consecutiveDay int) (float64, error) {
	if settings == nil {
		return 0, nil
	}
	switch NormalizeCheckinRewardMode(settings.RewardMode) {
	case CheckinRewardModeRandom:
		minAmount := resolveCheckinRewardAmount(settings.RewardMinAmount)
		maxAmount := resolveCheckinRewardAmount(settings.RewardMaxAmount)
		if minAmount <= 0 || maxAmount <= 0 || minAmount > maxAmount {
			return 0, nil
		}
		return pickRandomCheckinReward(minAmount, maxAmount, secureRandomInt63)
	case CheckinRewardModeIncrement:
		base := resolveCheckinRewardAmount(settings.RewardAmount)
		increment := resolveCheckinRewardAmount(settings.RewardIncrementAmount)
		maxAmount := resolveCheckinRewardAmount(settings.RewardIncrementMaxAmount)
		if base <= 0 || increment <= 0 || maxAmount < base {
			return 0, nil
		}
		return calculateCheckinIncrementReward(base, increment, maxAmount, consecutiveDay), nil
	default:
		return resolveCheckinRewardAmount(settings.RewardAmount), nil
	}
}

func calculateCheckinIncrementReward(base, increment, maxAmount float64, consecutiveDay int) float64 {
	if consecutiveDay < 1 {
		consecutiveDay = 1
	}
	reward := base + float64(consecutiveDay-1)*increment
	if maxAmount > 0 && reward > maxAmount {
		reward = maxAmount
	}
	return resolveCheckinRewardAmount(reward)
}

func pickRandomCheckinReward(minAmount, maxAmount float64, pick func(int64) (int64, error)) (float64, error) {
	minCents := int64(math.Round(normalizeCheckinRewardSettingAmount(minAmount) * 100))
	maxCents := int64(math.Round(normalizeCheckinRewardSettingAmount(maxAmount) * 100))
	if minCents <= 0 || maxCents < minCents || maxCents > checkinRewardMaxCents {
		return 0, nil
	}
	span := maxCents - minCents + 1
	offset := int64(0)
	if span > 1 {
		if pick == nil {
			pick = secureRandomInt63
		}
		value, err := pick(span)
		if err != nil {
			return 0, err
		}
		if value < 0 || value >= span {
			return 0, fmt.Errorf("random checkin reward picker returned out-of-range value")
		}
		offset = value
	}
	return float64(minCents+offset) / 100, nil
}

func secureRandomInt63(n int64) (int64, error) {
	if n <= 1 {
		return 0, nil
	}
	value, err := cryptorand.Int(cryptorand.Reader, big.NewInt(n))
	if err != nil {
		return 0, fmt.Errorf("generate random checkin reward: %w", err)
	}
	return value.Int64(), nil
}

// resolveCheckinRewardPreview returns the amount shown in the status header.
// Random mode without today's record returns nil so the UI shows min-max range.
func resolveCheckinRewardPreview(settings *CheckinSettings, streakDays int, checkedInToday bool, todayReward float64) *float64 {
	if checkedInToday {
		value := resolveCheckinRewardAmount(todayReward)
		return &value
	}
	if settings == nil {
		return nil
	}
	switch NormalizeCheckinRewardMode(settings.RewardMode) {
	case CheckinRewardModeRandom:
		return nil
	case CheckinRewardModeIncrement:
		base := resolveCheckinRewardAmount(settings.RewardAmount)
		increment := resolveCheckinRewardAmount(settings.RewardIncrementAmount)
		maxAmount := resolveCheckinRewardAmount(settings.RewardIncrementMaxAmount)
		if base <= 0 || increment <= 0 || maxAmount < base {
			return nil
		}
		value := calculateCheckinIncrementReward(base, increment, maxAmount, streakDays+1)
		if value <= 0 {
			return nil
		}
		return &value
	default:
		value := resolveCheckinRewardAmount(settings.RewardAmount)
		return &value
	}
}

func applyCheckinRewardConfig(status *CheckinStatus, settings *CheckinSettings) {
	if status == nil {
		return
	}
	if settings == nil {
		status.RewardMode = CheckinRewardModeFixed
		return
	}
	status.RewardMode = NormalizeCheckinRewardMode(settings.RewardMode)
	status.RewardAmount = resolveCheckinRewardAmount(settings.RewardAmount)
	status.RewardMinAmount = resolveCheckinRewardAmount(settings.RewardMinAmount)
	status.RewardMaxAmount = resolveCheckinRewardAmount(settings.RewardMaxAmount)
	status.RewardIncrementAmount = resolveCheckinRewardAmount(settings.RewardIncrementAmount)
	status.RewardIncrementMaxAmount = resolveCheckinRewardAmount(settings.RewardIncrementMaxAmount)
}
