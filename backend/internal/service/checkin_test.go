//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type checkinTestSettingRepo struct {
	values map[string]string
}

func (r *checkinTestSettingRepo) Get(context.Context, string) (*Setting, error) { return nil, nil }
func (r *checkinTestSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	return r.values[key], nil
}
func (r *checkinTestSettingRepo) Set(_ context.Context, key, value string) error {
	r.values[key] = value
	return nil
}
func (r *checkinTestSettingRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, key := range keys {
		if value, ok := r.values[key]; ok {
			out[key] = value
		}
	}
	return out, nil
}
func (r *checkinTestSettingRepo) SetMultiple(_ context.Context, settings map[string]string) error {
	for k, v := range settings {
		r.values[k] = v
	}
	return nil
}
func (r *checkinTestSettingRepo) GetAll(context.Context) (map[string]string, error) {
	return r.values, nil
}
func (r *checkinTestSettingRepo) Delete(_ context.Context, key string) error {
	delete(r.values, key)
	return nil
}

type checkinTestRepo struct {
	records map[string]*UserCheckin
}

func newCheckinTestRepo() *checkinTestRepo {
	return &checkinTestRepo{records: map[string]*UserCheckin{}}
}

func (r *checkinTestRepo) key(userID int64, date string) string {
	return date
}

func (r *checkinTestRepo) GetByUserAndDate(_ context.Context, _ int64, checkinDate string) (*UserCheckin, error) {
	return r.records[checkinDate], nil
}

func (r *checkinTestRepo) ListByUserAndDateRange(_ context.Context, _ int64, startDate, endDate string) ([]*UserCheckin, error) {
	out := make([]*UserCheckin, 0)
	for _, record := range r.records {
		if record.CheckinDate >= startDate && record.CheckinDate <= endDate {
			out = append(out, record)
		}
	}
	return out, nil
}

func (r *checkinTestRepo) CountAndSumByUser(context.Context, int64) (int64, float64, error) {
	var total float64
	for _, record := range r.records {
		total += record.RewardAmount
	}
	return int64(len(r.records)), total, nil
}

func (r *checkinTestRepo) CountCurrentStreak(context.Context, int64, string) (int, error) {
	return len(r.records), nil
}

func (r *checkinTestRepo) Claim(_ context.Context, userID int64, checkinDate string, rewardAmount float64) (*UserCheckin, error) {
	if _, exists := r.records[checkinDate]; exists {
		return nil, ErrCheckinAlreadyClaimed
	}
	record := &UserCheckin{
		ID:           int64(len(r.records) + 1),
		UserID:       userID,
		CheckinDate:  checkinDate,
		RewardAmount: rewardAmount,
		BalanceAfter: 10 + rewardAmount,
		Source:       "daily_checkin",
		CreatedAt:    time.Now().UTC(),
	}
	r.records[checkinDate] = record
	return record, nil
}

type checkinTestAuthInvalidator struct {
	userIDs []int64
}

func (i *checkinTestAuthInvalidator) InvalidateAuthCacheByKey(context.Context, string) {}
func (i *checkinTestAuthInvalidator) InvalidateAuthCacheByUserID(_ context.Context, userID int64) {
	i.userIDs = append(i.userIDs, userID)
}
func (i *checkinTestAuthInvalidator) InvalidateAuthCacheByGroupID(context.Context, int64) {}

func newCheckinTestService(settings map[string]string) (*CheckinService, *checkinTestRepo, *checkinTestAuthInvalidator) {
	repo := newCheckinTestRepo()
	invalidator := &checkinTestAuthInvalidator{}
	settingService := NewSettingService(&checkinTestSettingRepo{values: settings}, nil)
	return NewCheckinService(repo, settingService, invalidator, nil), repo, invalidator
}

func TestCheckinService_StatusDisabled(t *testing.T) {
	svc, _, invalidator := newCheckinTestService(map[string]string{
		SettingKeyCheckinEnabled:      "false",
		SettingKeyCheckinRewardAmount: "0.1",
	})
	status, err := svc.Status(context.Background(), 7, "UTC", "")
	require.NoError(t, err)
	require.False(t, status.Enabled)
	require.Equal(t, 0.1, status.RewardAmount)
	require.False(t, status.CheckedInToday)
	require.Empty(t, invalidator.userIDs)
}

func TestCheckinService_ClaimAndStatus(t *testing.T) {
	svc, _, invalidator := newCheckinTestService(map[string]string{
		SettingKeyCheckinEnabled:      "true",
		SettingKeyCheckinRewardAmount: "0.25",
	})
	ctx := context.Background()
	status, err := svc.Status(ctx, 7, "UTC", "")
	require.NoError(t, err)
	require.True(t, status.Enabled)
	require.False(t, status.CheckedInToday)
	require.Equal(t, 0.25, status.RewardAmount)

	claimed, err := svc.Claim(ctx, 7, "UTC")
	require.NoError(t, err)
	require.True(t, claimed.CheckedInToday)
	require.NotNil(t, claimed.AwardedAmount)
	require.Equal(t, 0.25, *claimed.AwardedAmount)
	require.NotNil(t, claimed.NewBalance)
	require.Equal(t, 10.25, *claimed.NewBalance)
	require.Equal(t, []int64{7}, invalidator.userIDs)

	status, err = svc.Status(ctx, 7, "UTC", claimed.CheckinDate[:7])
	require.NoError(t, err)
	require.True(t, status.CheckedInToday)
	require.NotNil(t, status.Stats)
	require.Equal(t, int64(1), status.Stats.TotalCheckins)
	require.Equal(t, 0.25, status.Stats.TotalQuota)
	require.Len(t, status.Stats.Records, 1)

	_, err = svc.Claim(ctx, 7, "UTC")
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrCheckinAlreadyClaimed))
}

func TestCheckinService_ClaimRequiresEnabledAndReward(t *testing.T) {
	disabledSvc, _, _ := newCheckinTestService(map[string]string{
		SettingKeyCheckinEnabled:      "false",
		SettingKeyCheckinRewardAmount: "1",
	})
	_, err := disabledSvc.Claim(context.Background(), 7, "UTC")
	require.ErrorIs(t, err, ErrCheckinDisabled)

	zeroSvc, _, _ := newCheckinTestService(map[string]string{
		SettingKeyCheckinEnabled:      "true",
		SettingKeyCheckinRewardAmount: "0",
	})
	_, err = zeroSvc.Claim(context.Background(), 7, "UTC")
	require.Error(t, err)
}
