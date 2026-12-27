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
	records          map[string]*UserCheckin
	snapshot         CheckinUserSnapshot
	metrics          CheckinEligibilityMetrics
	batchSetCalls    [][]int64
	batchSetOverride string
}

func newCheckinTestRepo() *checkinTestRepo {
	return &checkinTestRepo{
		records: map[string]*UserCheckin{},
		snapshot: CheckinUserSnapshot{
			Balance:         10,
			CheckinBalance:  0,
			Status:          StatusActive,
			CheckinOverride: CheckinOverrideInherit,
			CreatedAt:       time.Now().Add(-48 * time.Hour),
		},
	}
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
	r.snapshot.CheckinBalance += rewardAmount
	record := &UserCheckin{
		ID:                  int64(len(r.records) + 1),
		UserID:              userID,
		CheckinDate:         checkinDate,
		RewardAmount:        rewardAmount,
		BalanceAfter:        r.snapshot.Balance,
		CheckinBalanceAfter: r.snapshot.CheckinBalance,
		Source:              "daily_checkin",
		CreatedAt:           time.Now().UTC(),
	}
	r.records[checkinDate] = record
	return record, nil
}

func (r *checkinTestRepo) GetUserSnapshot(context.Context, int64) (*CheckinUserSnapshot, error) {
	snapshot := r.snapshot
	return &snapshot, nil
}

func (r *checkinTestRepo) GetEligibilityMetrics(context.Context, int64) (CheckinEligibilityMetrics, error) {
	return r.metrics, nil
}

func (r *checkinTestRepo) GetEligibilityMetricsBatch(_ context.Context, userIDs []int64) (map[int64]CheckinEligibilityMetrics, error) {
	out := make(map[int64]CheckinEligibilityMetrics, len(userIDs))
	for _, id := range userIDs {
		out[id] = r.metrics
	}
	return out, nil
}

func (r *checkinTestRepo) ListLedgerPaginated(context.Context, int64, int, int) ([]CheckinBalanceLedgerEntry, int64, error) {
	return []CheckinBalanceLedgerEntry{}, 0, nil
}

func (r *checkinTestRepo) BatchSetCheckinOverride(_ context.Context, userIDs []int64, override string) (int64, error) {
	r.batchSetCalls = append(r.batchSetCalls, append([]int64(nil), userIDs...))
	r.batchSetOverride = override
	return int64(len(userIDs)), nil
}

func (r *checkinTestRepo) ResetUserCheckinBalance(_ context.Context, userID int64) (BalanceChange, error) {
	change := BalanceChange{Old: r.snapshot.CheckinBalance, New: 0}
	r.snapshot.CheckinBalance = 0
	return change, nil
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
	svc, repo, invalidator := newCheckinTestService(map[string]string{
		SettingKeyCheckinEnabled:         "true",
		SettingKeyCheckinRewardAmount:    "0.25",
		SettingKeyCheckinEligibilityMode: CheckinEligibilityModeAll,
	})
	ctx := context.Background()
	status, err := svc.Status(ctx, 7, "UTC", "")
	require.NoError(t, err)
	require.True(t, status.Enabled)
	require.True(t, status.Eligible)
	require.False(t, status.CheckedInToday)
	require.Equal(t, 0.25, status.RewardAmount)
	require.NotNil(t, status.CheckinBalance)
	require.InDelta(t, 0, *status.CheckinBalance, 1e-9)
	require.NotNil(t, status.Balance)
	require.InDelta(t, 10, *status.Balance, 1e-9)

	claimed, err := svc.Claim(ctx, 7, "UTC")
	require.NoError(t, err)
	require.True(t, claimed.CheckedInToday)
	require.NotNil(t, claimed.AwardedAmount)
	require.Equal(t, 0.25, *claimed.AwardedAmount)
	require.NotNil(t, claimed.NewBalance)
	require.InDelta(t, 10, *claimed.NewBalance, 1e-9, "general balance must not change")
	require.NotNil(t, claimed.NewCheckinBalance)
	require.InDelta(t, 0.25, *claimed.NewCheckinBalance, 1e-9)
	require.InDelta(t, 0.25, repo.snapshot.CheckinBalance, 1e-9)
	require.InDelta(t, 10, repo.snapshot.Balance, 1e-9)
	require.Equal(t, []int64{7}, invalidator.userIDs)

	status, err = svc.Status(ctx, 7, "UTC", claimed.CheckinDate[:7])
	require.NoError(t, err)
	require.True(t, status.CheckedInToday)
	require.NotNil(t, status.CheckinBalance)
	require.InDelta(t, 0.25, *status.CheckinBalance, 1e-9)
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
		SettingKeyCheckinEnabled:         "false",
		SettingKeyCheckinRewardAmount:    "1",
		SettingKeyCheckinEligibilityMode: CheckinEligibilityModeAll,
	})
	_, err := disabledSvc.Claim(context.Background(), 7, "UTC")
	require.ErrorIs(t, err, ErrCheckinDisabled)

	zeroSvc, _, _ := newCheckinTestService(map[string]string{
		SettingKeyCheckinEnabled:         "true",
		SettingKeyCheckinRewardAmount:    "0",
		SettingKeyCheckinEligibilityMode: CheckinEligibilityModeAll,
	})
	_, err = zeroSvc.Claim(context.Background(), 7, "UTC")
	require.Error(t, err)
}

func TestCheckinService_ClaimRequiresEligibility(t *testing.T) {
	svc, repo, _ := newCheckinTestService(map[string]string{
		SettingKeyCheckinEnabled:          "true",
		SettingKeyCheckinRewardAmount:     "1",
		SettingKeyCheckinEligibilityMode:  CheckinEligibilityModeRules,
		SettingKeyCheckinEligibilityRules: `[{"id":"r1","enabled":true,"conditions":[{"type":"paid_recharge_amount","value":10}]}]`,
	})
	repo.metrics.PaidRechargeAmount = 9.99
	status, err := svc.Status(context.Background(), 7, "UTC", "")
	require.NoError(t, err)
	require.False(t, status.Eligible)
	require.NotNil(t, status.Eligibility)
	require.Equal(t, checkinEligibilitySourceIneligible, status.Eligibility.Source)
	require.Len(t, status.Eligibility.RuleGroups, 1)
	require.False(t, status.Eligibility.RuleGroups[0].Matched)

	_, err = svc.Claim(context.Background(), 7, "UTC")
	require.ErrorIs(t, err, ErrCheckinNotEligible)
	require.Empty(t, repo.records)
}

func TestCheckinService_AutoRuleEligibility(t *testing.T) {
	svc, repo, _ := newCheckinTestService(map[string]string{
		SettingKeyCheckinEnabled:          "true",
		SettingKeyCheckinRewardAmount:     "1",
		SettingKeyCheckinEligibilityMode:  CheckinEligibilityModeRules,
		SettingKeyCheckinEligibilityRules: `[{"id":"r1","name":"recharge","enabled":true,"conditions":[{"type":"paid_recharge_amount","value":10}]},{"id":"r2","enabled":true,"conditions":[{"type":"effective_consumption_usd","value":5},{"type":"account_age_hours","value":24}]}]`,
	})
	repo.metrics.PaidRechargeAmount = 10
	status, err := svc.Status(context.Background(), 7, "UTC", "")
	require.NoError(t, err)
	require.True(t, status.Eligible)
	require.Equal(t, checkinEligibilitySourceRule, status.Eligibility.Source)
	require.True(t, status.Eligibility.RuleGroups[0].Matched)
	require.False(t, status.Eligibility.RuleGroups[1].Matched)
	claimed, err := svc.Claim(context.Background(), 7, "UTC")
	require.NoError(t, err)
	require.True(t, claimed.CheckedInToday)
}

func TestCheckinService_ManualOverrides(t *testing.T) {
	t.Run("manual allow bypasses rules", func(t *testing.T) {
		svc, repo, _ := newCheckinTestService(map[string]string{
			SettingKeyCheckinEnabled:      "true",
			SettingKeyCheckinRewardAmount: "1",
		})
		repo.snapshot.CheckinOverride = CheckinOverrideAllow
		status, err := svc.Status(context.Background(), 7, "UTC", "")
		require.NoError(t, err)
		require.True(t, status.Eligible)
		require.Equal(t, checkinEligibilitySourceManualAllow, status.Eligibility.Source)
	})
	t.Run("manual deny overrides all mode", func(t *testing.T) {
		svc, repo, _ := newCheckinTestService(map[string]string{
			SettingKeyCheckinEnabled:         "true",
			SettingKeyCheckinRewardAmount:    "1",
			SettingKeyCheckinEligibilityMode: CheckinEligibilityModeAll,
		})
		repo.snapshot.CheckinOverride = CheckinOverrideDeny
		status, err := svc.Status(context.Background(), 7, "UTC", "")
		require.NoError(t, err)
		require.False(t, status.Eligible)
		require.Equal(t, checkinEligibilitySourceManualDeny, status.Eligibility.Source)
		_, err = svc.Claim(context.Background(), 7, "UTC")
		require.ErrorIs(t, err, ErrCheckinNotEligible)
	})
	t.Run("disabled account is ineligible", func(t *testing.T) {
		svc, repo, _ := newCheckinTestService(map[string]string{
			SettingKeyCheckinEnabled:         "true",
			SettingKeyCheckinRewardAmount:    "1",
			SettingKeyCheckinEligibilityMode: CheckinEligibilityModeAll,
		})
		repo.snapshot.Status = StatusDisabled
		repo.snapshot.CheckinOverride = CheckinOverrideAllow
		status, err := svc.Status(context.Background(), 7, "UTC", "")
		require.NoError(t, err)
		require.False(t, status.Eligible)
		require.Equal(t, checkinEligibilitySourceDisabled, status.Eligibility.Source)
	})
}

func TestAdminService_BatchSetCheckinOverrideChunksLargeSelection(t *testing.T) {
	repo := newCheckinTestRepo()
	svc := &adminServiceImpl{checkinRepo: repo}
	ids := make([]int64, 0, 1200)
	for i := 1; i <= 1200; i++ {
		ids = append(ids, int64(i))
	}
	affected, err := svc.BatchSetCheckinOverride(context.Background(), ids, "allow")
	require.NoError(t, err)
	require.Equal(t, 1200, affected)
	require.Len(t, repo.batchSetCalls, 3)
	require.Len(t, repo.batchSetCalls[0], 500)
	require.Len(t, repo.batchSetCalls[1], 500)
	require.Len(t, repo.batchSetCalls[2], 200)
	require.Equal(t, "allow", repo.batchSetOverride)
}

func TestAdminService_ResetUserCheckinBalanceAlwaysInvalidatesAuthCache(t *testing.T) {
	repo := newCheckinTestRepo()
	repo.snapshot.CheckinBalance = 0
	invalidator := &checkinTestAuthInvalidator{}
	svc := &adminServiceImpl{
		checkinRepo:          repo,
		authCacheInvalidator: invalidator,
		userRepo: &userRepoStubForListUsers{
			userRepoStub: userRepoStub{user: &User{ID: 7}},
			users:        []User{{ID: 7}},
		},
	}
	user, err := svc.ResetUserCheckinBalance(context.Background(), 7)
	require.NoError(t, err)
	require.Equal(t, int64(7), user.ID)
	require.Equal(t, []int64{7}, invalidator.userIDs)
}

func TestAdminService_ListUserIDsForBatchCheckinSkipsSubscriptions(t *testing.T) {
	userRepo := &userRepoStubForListUsers{
		users: []User{{ID: 3}, {ID: 9}},
	}
	svc := &adminServiceImpl{userRepo: userRepo}
	ids, err := svc.ListUserIDsForBatchCheckin(context.Background())
	require.NoError(t, err)
	require.Equal(t, []int64{3, 9}, ids)
	require.Equal(t, 1, userRepo.listWithFiltersParams.Page)
	require.Equal(t, 1000, userRepo.listWithFiltersParams.PageSize)
}
