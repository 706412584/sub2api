//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSettingService_GetCheckinSettings(t *testing.T) {
	t.Run("missing keys use safe defaults", func(t *testing.T) {
		svc := NewSettingService(&checkinTestSettingRepo{values: map[string]string{}}, nil)
		settings, err := svc.GetCheckinSettings(context.Background())
		require.NoError(t, err)
		require.False(t, settings.Enabled)
		require.Equal(t, CheckinRewardModeFixed, settings.RewardMode)
		require.Equal(t, 0.0, settings.RewardAmount)
		require.Equal(t, CheckinEligibilityModeRules, settings.EligibilityMode)
		require.Equal(t, DefaultCheckinEligibilityRules(), settings.EligibilityRules)
	})

	t.Run("explicit empty rules means manual only", func(t *testing.T) {
		svc := NewSettingService(&checkinTestSettingRepo{values: map[string]string{
			SettingKeyCheckinEnabled:          "true",
			SettingKeyCheckinRewardAmount:     "0.5",
			SettingKeyCheckinEligibilityMode:  "all",
			SettingKeyCheckinEligibilityRules: "[]",
		}}, nil)
		settings, err := svc.GetCheckinSettings(context.Background())
		require.NoError(t, err)
		require.True(t, settings.Enabled)
		require.Equal(t, 0.5, settings.RewardAmount)
		require.Equal(t, CheckinEligibilityModeAll, settings.EligibilityMode)
		require.Empty(t, settings.EligibilityRules)
	})

	t.Run("invalid rules degrade to manual only", func(t *testing.T) {
		svc := NewSettingService(&checkinTestSettingRepo{values: map[string]string{
			SettingKeyCheckinEligibilityMode:  "rules",
			SettingKeyCheckinEligibilityRules: "{bad",
		}}, nil)
		settings, err := svc.GetCheckinSettings(context.Background())
		require.NoError(t, err)
		require.Empty(t, settings.EligibilityRules)
	})
}

func TestSettingService_UpdateSettings_CheckinEligibilityDefaults(t *testing.T) {
	repo := &checkinTestSettingRepo{values: map[string]string{}}
	svc := NewSettingService(repo, nil)
	err := svc.UpdateSettings(context.Background(), &SystemSettings{
		CheckinEnabled:      true,
		CheckinRewardAmount: 0.5,
	})
	require.NoError(t, err)
	require.Equal(t, CheckinRewardModeFixed, repo.values[SettingKeyCheckinRewardMode])
	require.Equal(t, CheckinEligibilityModeRules, repo.values[SettingKeyCheckinEligibilityMode])
	require.Contains(t, repo.values[SettingKeyCheckinEligibilityRules], "paid_recharge_amount")
}

func TestSettingService_UpdateSettings_CheckinRewardModes(t *testing.T) {
	t.Run("random mode round trip", func(t *testing.T) {
		repo := &checkinTestSettingRepo{values: map[string]string{}}
		svc := NewSettingService(repo, nil)
		err := svc.UpdateSettings(context.Background(), &SystemSettings{
			CheckinEnabled:         true,
			CheckinRewardMode:      CheckinRewardModeRandom,
			CheckinRewardMinAmount: 0.12,
			CheckinRewardMaxAmount: 0.88,
		})
		require.NoError(t, err)
		require.Equal(t, "random", repo.values[SettingKeyCheckinRewardMode])
		require.Equal(t, "0.12000000", repo.values[SettingKeyCheckinRewardMinAmount])
		require.Equal(t, "0.88000000", repo.values[SettingKeyCheckinRewardMaxAmount])

		loaded, err := svc.GetCheckinSettings(context.Background())
		require.NoError(t, err)
		require.Equal(t, CheckinRewardModeRandom, loaded.RewardMode)
		require.Equal(t, 0.12, loaded.RewardMinAmount)
		require.Equal(t, 0.88, loaded.RewardMaxAmount)

		parsed := svc.parseSettings(repo.values)
		require.Equal(t, CheckinRewardModeRandom, parsed.CheckinRewardMode)
		require.Equal(t, 0.12, parsed.CheckinRewardMinAmount)
		require.Equal(t, 0.88, parsed.CheckinRewardMaxAmount)
	})

	t.Run("increment mode round trip", func(t *testing.T) {
		repo := &checkinTestSettingRepo{values: map[string]string{}}
		svc := NewSettingService(repo, nil)
		err := svc.UpdateSettings(context.Background(), &SystemSettings{
			CheckinEnabled:                  true,
			CheckinRewardMode:               CheckinRewardModeIncrement,
			CheckinRewardAmount:             0.5,
			CheckinRewardIncrementAmount:    0.15,
			CheckinRewardIncrementMaxAmount: 3,
		})
		require.NoError(t, err)
		require.Equal(t, "increment", repo.values[SettingKeyCheckinRewardMode])
		require.Equal(t, "0.50000000", repo.values[SettingKeyCheckinRewardAmount])
		require.Equal(t, "0.15000000", repo.values[SettingKeyCheckinRewardIncrementAmount])
		require.Equal(t, "3.00000000", repo.values[SettingKeyCheckinRewardIncrementMaxAmount])

		loaded, err := svc.GetCheckinSettings(context.Background())
		require.NoError(t, err)
		require.Equal(t, CheckinRewardModeIncrement, loaded.RewardMode)
		require.Equal(t, 0.5, loaded.RewardAmount)
		require.Equal(t, 0.15, loaded.RewardIncrementAmount)
		require.Equal(t, 3.0, loaded.RewardIncrementMaxAmount)
	})

	t.Run("invalid mode and ranges rejected", func(t *testing.T) {
		svc := NewSettingService(&checkinTestSettingRepo{values: map[string]string{}}, nil)
		err := svc.UpdateSettings(context.Background(), &SystemSettings{
			CheckinRewardMode: "double",
		})
		require.Error(t, err)

		err = svc.UpdateSettings(context.Background(), &SystemSettings{
			CheckinRewardMode:      CheckinRewardModeRandom,
			CheckinRewardMinAmount: 0.8,
			CheckinRewardMaxAmount: 0.5,
		})
		require.Error(t, err)

		err = svc.UpdateSettings(context.Background(), &SystemSettings{
			CheckinRewardMode:               CheckinRewardModeIncrement,
			CheckinRewardAmount:             0.5,
			CheckinRewardIncrementAmount:    0.1,
			CheckinRewardIncrementMaxAmount: 0.4,
		})
		require.Error(t, err)
	})
}
