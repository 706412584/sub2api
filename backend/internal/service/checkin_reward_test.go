//go:build unit

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckinRewardModeValidation(t *testing.T) {
	mode, err := ValidateCheckinRewardMode("")
	require.NoError(t, err)
	require.Equal(t, CheckinRewardModeFixed, mode)

	mode, err = ValidateCheckinRewardMode(" RANDOM ")
	require.NoError(t, err)
	require.Equal(t, CheckinRewardModeRandom, mode)

	mode, err = ValidateCheckinRewardMode("increment")
	require.NoError(t, err)
	require.Equal(t, CheckinRewardModeIncrement, mode)

	_, err = ValidateCheckinRewardMode("double")
	require.Error(t, err)
	require.Equal(t, CheckinRewardModeFixed, NormalizeCheckinRewardMode("unknown"))
}

func TestValidateCheckinRewardSettingAmounts(t *testing.T) {
	require.NoError(t, validateCheckinRewardSettingAmounts(CheckinRewardModeFixed, 0, 0, 0, 0, 0))
	require.NoError(t, validateCheckinRewardSettingAmounts(CheckinRewardModeRandom, 0, 0.1, 0.5, 0, 0))
	require.Error(t, validateCheckinRewardSettingAmounts(CheckinRewardModeRandom, 0, 0, 0.5, 0, 0))
	require.Error(t, validateCheckinRewardSettingAmounts(CheckinRewardModeRandom, 0, 0.6, 0.5, 0, 0))
	require.NoError(t, validateCheckinRewardSettingAmounts(CheckinRewardModeIncrement, 0.5, 0, 0, 0.1, 5))
	require.Error(t, validateCheckinRewardSettingAmounts(CheckinRewardModeIncrement, 0, 0, 0, 0.1, 5))
	require.Error(t, validateCheckinRewardSettingAmounts(CheckinRewardModeIncrement, 0.5, 0, 0, 0, 5))
	require.Error(t, validateCheckinRewardSettingAmounts(CheckinRewardModeIncrement, 0.5, 0, 0, 0.1, 0.4))
}

func TestCalculateCheckinIncrementReward(t *testing.T) {
	require.Equal(t, 0.5, calculateCheckinIncrementReward(0.5, 0.1, 2, 1))
	require.Equal(t, 0.7, calculateCheckinIncrementReward(0.5, 0.1, 2, 3))
	require.Equal(t, 2.0, calculateCheckinIncrementReward(0.5, 0.1, 2, 50))
	require.Equal(t, 0.5, calculateCheckinIncrementReward(0.5, 0.1, 2, 0))
}

func TestPickRandomCheckinReward(t *testing.T) {
	value, err := pickRandomCheckinReward(0.1, 0.5, func(span int64) (int64, error) {
		require.Equal(t, int64(41), span)
		return 0, nil
	})
	require.NoError(t, err)
	require.Equal(t, 0.1, value)

	value, err = pickRandomCheckinReward(0.1, 0.5, func(span int64) (int64, error) {
		require.Equal(t, int64(41), span)
		return 40, nil
	})
	require.NoError(t, err)
	require.Equal(t, 0.5, value)

	value, err = pickRandomCheckinReward(0.25, 0.25, nil)
	require.NoError(t, err)
	require.Equal(t, 0.25, value)

	_, err = pickRandomCheckinReward(0.1, 0.5, func(int64) (int64, error) {
		return 0, errors.New("entropy unavailable")
	})
	require.Error(t, err)

	value, err = pickRandomCheckinReward(0.1, 0.5, func(int64) (int64, error) {
		return 41, nil
	})
	require.Error(t, err, "out-of-range picker output must be rejected")

	value, err = pickRandomCheckinReward(0.6, 0.5, nil)
	require.NoError(t, err)
	require.Zero(t, value)
}

func TestCheckinService_RandomRewardClaim(t *testing.T) {
	svc, repo, _ := newCheckinTestService(map[string]string{
		SettingKeyCheckinEnabled:         "true",
		SettingKeyCheckinRewardMode:      CheckinRewardModeRandom,
		SettingKeyCheckinRewardMinAmount: "0.37",
		SettingKeyCheckinRewardMaxAmount: "0.37",
		SettingKeyCheckinEligibilityMode: CheckinEligibilityModeAll,
	})
	status, err := svc.Status(context.Background(), 7, "UTC", "")
	require.NoError(t, err)
	require.Equal(t, CheckinRewardModeRandom, status.RewardMode)
	require.Equal(t, 0.37, status.RewardMinAmount)
	require.Equal(t, 0.37, status.RewardMaxAmount)
	require.Nil(t, status.RewardPreviewAmount)

	claimed, err := svc.Claim(context.Background(), 7, "UTC")
	require.NoError(t, err)
	require.Equal(t, 0.37, *claimed.AwardedAmount)
	require.Equal(t, 0.37, repo.snapshot.CheckinBalance)
	require.NotNil(t, claimed.RewardPreviewAmount)
	require.Equal(t, 0.37, *claimed.RewardPreviewAmount)
}

func TestCheckinService_IncrementRewardClaimAndPreview(t *testing.T) {
	settings := map[string]string{
		SettingKeyCheckinEnabled:                  "true",
		SettingKeyCheckinRewardMode:               CheckinRewardModeIncrement,
		SettingKeyCheckinRewardAmount:             "0.5",
		SettingKeyCheckinRewardIncrementAmount:    "0.25",
		SettingKeyCheckinRewardIncrementMaxAmount: "2",
		SettingKeyCheckinEligibilityMode:          CheckinEligibilityModeAll,
	}
	svc, repo, _ := newCheckinTestService(settings)
	status, err := svc.Status(context.Background(), 7, "UTC", "")
	require.NoError(t, err)
	require.Equal(t, CheckinRewardModeIncrement, status.RewardMode)
	require.NotNil(t, status.RewardPreviewAmount)
	require.Equal(t, 0.5, *status.RewardPreviewAmount)

	checkinDate, _ := checkinDateWindow("UTC")
	previousDate := previousCheckinDate(checkinDate)
	repo.records[previousDate] = &UserCheckin{CheckinDate: previousDate, RewardAmount: 0.5}
	status, err = svc.Status(context.Background(), 7, "UTC", "")
	require.NoError(t, err)
	require.Equal(t, 1, status.StreakDays)
	require.NotNil(t, status.RewardPreviewAmount)
	require.Equal(t, 0.75, *status.RewardPreviewAmount)

	claimed, err := svc.Claim(context.Background(), 7, "UTC")
	require.NoError(t, err)
	require.Equal(t, 0.75, *claimed.AwardedAmount)
	require.Equal(t, 0.75, repo.snapshot.CheckinBalance)
	require.Equal(t, CheckinRewardModeIncrement, claimed.RewardMode)
	require.NotNil(t, claimed.RewardPreviewAmount)
	require.Equal(t, 0.75, *claimed.RewardPreviewAmount)
}

func TestCheckinService_RewardDisabledWhenRandomOrIncrementMisconfigured(t *testing.T) {
	randomSvc, _, _ := newCheckinTestService(map[string]string{
		SettingKeyCheckinEnabled:         "true",
		SettingKeyCheckinRewardMode:      CheckinRewardModeRandom,
		SettingKeyCheckinRewardMinAmount: "0.6",
		SettingKeyCheckinRewardMaxAmount: "0.5",
		SettingKeyCheckinEligibilityMode: CheckinEligibilityModeAll,
	})
	_, err := randomSvc.Claim(context.Background(), 7, "UTC")
	require.ErrorIs(t, err, ErrCheckinRewardDisabled)

	incrementSvc, _, _ := newCheckinTestService(map[string]string{
		SettingKeyCheckinEnabled:                  "true",
		SettingKeyCheckinRewardMode:               CheckinRewardModeIncrement,
		SettingKeyCheckinRewardAmount:             "0.5",
		SettingKeyCheckinRewardIncrementAmount:    "0.1",
		SettingKeyCheckinRewardIncrementMaxAmount: "0.4",
		SettingKeyCheckinEligibilityMode:          CheckinEligibilityModeAll,
	})
	_, err = incrementSvc.Claim(context.Background(), 7, "UTC")
	require.ErrorIs(t, err, ErrCheckinRewardDisabled)
}
