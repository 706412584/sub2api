//go:build unit

package service

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type checkinBalanceCacheStub struct {
	*balanceEligibilityCacheStub
	checkinBalance        float64
	checkinSetCalls       atomic.Int64
	checkinDeductCalls    atomic.Int64
	checkinDeductTotal    atomic.Value // float64
	checkinInvalidateCall atomic.Int64
}

func (s *checkinBalanceCacheStub) GetUserCheckinBalance(context.Context, int64) (float64, error) {
	return s.checkinBalance, nil
}

func (s *checkinBalanceCacheStub) SetUserCheckinBalance(_ context.Context, _ int64, balance float64) error {
	s.checkinBalance = balance
	s.checkinSetCalls.Add(1)
	return nil
}

func (s *checkinBalanceCacheStub) DeductUserCheckinBalance(_ context.Context, _ int64, amount float64) error {
	s.checkinDeductCalls.Add(1)
	previous, _ := s.checkinDeductTotal.Load().(float64)
	s.checkinDeductTotal.Store(previous + amount)
	return nil
}

func (s *checkinBalanceCacheStub) InvalidateUserCheckinBalance(context.Context, int64) error {
	s.checkinInvalidateCall.Add(1)
	return nil
}

func TestCheckBillingEligibility_UsesCheckinBalanceOnlyWhenAllowed(t *testing.T) {
	base := &balanceEligibilityCacheStub{balance: 0}
	cache := &checkinBalanceCacheStub{balanceEligibilityCacheStub: base, checkinBalance: 1}
	cfg := &config.Config{}
	cfg.Billing.MinimumBalanceReserve = 0.01
	svc := NewBillingCacheService(cache, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(svc.Stop)

	err := svc.CheckBillingEligibility(context.Background(), &User{ID: 1, CheckinBalanceAllowed: true}, nil, nil, nil, "")
	require.NoError(t, err)

	err = svc.CheckBillingEligibility(context.Background(), &User{ID: 1, CheckinBalanceAllowed: false}, nil, nil, nil, "")
	require.ErrorIs(t, err, ErrInsufficientBalance)
}

func TestCheckBillingEligibility_CheckinOnlyIgnoresGeneralBalance(t *testing.T) {
	t.Run("general balance cannot satisfy checkin-only group", func(t *testing.T) {
		base := &balanceEligibilityCacheStub{balance: 100}
		cache := &checkinBalanceCacheStub{balanceEligibilityCacheStub: base, checkinBalance: 0}
		cfg := &config.Config{}
		cfg.Billing.MinimumBalanceReserve = 0.01
		svc := NewBillingCacheService(cache, nil, nil, nil, nil, nil, cfg, nil)
		t.Cleanup(svc.Stop)

		err := svc.CheckBillingEligibility(context.Background(), &User{
			ID:                    1,
			CheckinBalanceAllowed: true,
			CheckinBalanceOnly:    true,
		}, nil, nil, nil, "")
		require.ErrorIs(t, err, ErrInsufficientBalance)
	})

	t.Run("checkin balance alone satisfies checkin-only group", func(t *testing.T) {
		base := &balanceEligibilityCacheStub{balance: 0}
		cache := &checkinBalanceCacheStub{balanceEligibilityCacheStub: base, checkinBalance: 1}
		cfg := &config.Config{}
		cfg.Billing.MinimumBalanceReserve = 0.01
		svc := NewBillingCacheService(cache, nil, nil, nil, nil, nil, cfg, nil)
		t.Cleanup(svc.Stop)

		err := svc.CheckBillingEligibility(context.Background(), &User{
			ID:                    1,
			CheckinBalanceAllowed: true,
			CheckinBalanceOnly:    true,
		}, nil, nil, nil, "")
		require.NoError(t, err)
	})
}

func TestSyncBalanceCacheAfterDeduction_CheckinOnlyDoesNotDeductGeneralBalance(t *testing.T) {
	base := &balanceEligibilityCacheStub{balance: 1}
	cache := &checkinBalanceCacheStub{balanceEligibilityCacheStub: base, checkinBalance: 1}
	cfg := &config.Config{}
	cfg.Billing.MinimumBalanceReserve = 0.01
	svc := NewBillingCacheService(cache, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(svc.Stop)

	newBalance := 1.0
	newCheckin := 0.4
	syncBalanceCacheAfterDeduction(context.Background(), &postUsageBillingParams{
		Cost: &CostBreakdown{ActualCost: 0.6},
		User: &User{ID: 1, CheckinBalanceAllowed: true, CheckinBalanceOnly: true},
	}, &billingDeps{billingCacheService: svc}, &UsageBillingApplyResult{
		NewBalance:         &newBalance,
		NewCheckinBalance:  &newCheckin,
		CheckinBalanceUsed: 0.6,
	})

	require.Equal(t, int64(1), cache.checkinDeductCalls.Load())
	require.InDelta(t, 0.6, cache.checkinDeductTotal.Load().(float64), 1e-9)
	time.Sleep(30 * time.Millisecond)
	require.Equal(t, int64(0), base.deductCalls.Load())
	require.Equal(t, int64(0), cache.checkinSetCalls.Load())
}

func TestSyncBalanceCacheAfterDeduction_SplitsCheckinAndMainBalance(t *testing.T) {
	base := &balanceEligibilityCacheStub{balance: 1}
	cache := &checkinBalanceCacheStub{balanceEligibilityCacheStub: base, checkinBalance: 1}
	cfg := &config.Config{}
	cfg.Billing.MinimumBalanceReserve = 0.01
	svc := NewBillingCacheService(cache, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(svc.Stop)

	newBalance := 0.5
	newCheckin := 0.5
	syncBalanceCacheAfterDeduction(context.Background(), &postUsageBillingParams{
		Cost: &CostBreakdown{ActualCost: 1},
		User: &User{ID: 1},
	}, &billingDeps{billingCacheService: svc}, &UsageBillingApplyResult{
		NewBalance:         &newBalance,
		NewCheckinBalance:  &newCheckin,
		CheckinBalanceUsed: 0.5,
	})

	require.Eventually(t, func() bool {
		return cache.checkinDeductCalls.Load() == 1
	}, 2*time.Second, 10*time.Millisecond)
	require.InDelta(t, 0.5, cache.checkinDeductTotal.Load().(float64), 1e-9)
	require.Zero(t, cache.checkinSetCalls.Load(), "checkin cache must be updated by delta, not absolute set")
	require.Eventually(t, func() bool {
		return base.deductCalls.Load() == 1
	}, 2*time.Second, 10*time.Millisecond)
}

func TestSyncBalanceCacheAfterDeduction_OnlyCheckinUsedSkipsMainDeduct(t *testing.T) {
	base := &balanceEligibilityCacheStub{balance: 10}
	cache := &checkinBalanceCacheStub{balanceEligibilityCacheStub: base, checkinBalance: 1}
	cfg := &config.Config{}
	cfg.Billing.MinimumBalanceReserve = 0.01
	svc := NewBillingCacheService(cache, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(svc.Stop)

	newBalance := 10.0
	newCheckin := 0.0
	syncBalanceCacheAfterDeduction(context.Background(), &postUsageBillingParams{
		Cost: &CostBreakdown{ActualCost: 1},
		User: &User{ID: 1},
	}, &billingDeps{billingCacheService: svc}, &UsageBillingApplyResult{
		NewBalance:         &newBalance,
		NewCheckinBalance:  &newCheckin,
		CheckinBalanceUsed: 1,
	})

	require.Eventually(t, func() bool {
		return cache.checkinDeductCalls.Load() == 1
	}, 2*time.Second, 10*time.Millisecond)
	require.InDelta(t, 1.0, cache.checkinDeductTotal.Load().(float64), 1e-9)
	require.Zero(t, cache.checkinSetCalls.Load(), "checkin cache must be updated by delta, not absolute set")
	time.Sleep(50 * time.Millisecond)
	require.Equal(t, int64(0), base.deductCalls.Load())
}
