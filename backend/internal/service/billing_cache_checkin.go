package service

import (
	"context"
	"fmt"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// checkinBalanceCache is an optional capability implemented by the Redis billing cache.
// Keeping it separate from BillingCache avoids breaking unrelated cache mocks.
type checkinBalanceCache interface {
	GetUserCheckinBalance(ctx context.Context, userID int64) (float64, error)
	SetUserCheckinBalance(ctx context.Context, userID int64, balance float64) error
	DeductUserCheckinBalance(ctx context.Context, userID int64, amount float64) error
	InvalidateUserCheckinBalance(ctx context.Context, userID int64) error
}

func (s *BillingCacheService) checkinBalanceCache() checkinBalanceCache {
	if s == nil || s.cache == nil {
		return nil
	}
	cache, _ := s.cache.(checkinBalanceCache)
	return cache
}

// GetUserCheckinBalance reads the dedicated check-in balance with Redis cache and DB fallback.
func (s *BillingCacheService) GetUserCheckinBalance(ctx context.Context, userID int64) (float64, error) {
	cache := s.checkinBalanceCache()
	if cache == nil {
		return s.getUserCheckinBalanceFromDB(ctx, userID)
	}
	balance, err := cache.GetUserCheckinBalance(ctx, userID)
	if err == nil {
		return balance, nil
	}
	value, err, _ := s.checkinBalanceLoadSF.Do(strconv.FormatInt(userID, 10), func() (any, error) {
		loadCtx, cancel := context.WithTimeout(context.Background(), balanceLoadTimeout)
		defer cancel()
		balance, err := s.getUserCheckinBalanceFromDB(loadCtx, userID)
		if err != nil {
			return nil, err
		}
		if setErr := cache.SetUserCheckinBalance(loadCtx, userID, balance); setErr != nil {
			logger.LegacyPrintf("service.billing_cache", "Warning: set checkin balance cache failed for user %d: %v", userID, setErr)
		}
		return balance, nil
	})
	if err != nil {
		return 0, err
	}
	balance, ok := value.(float64)
	if !ok {
		return 0, fmt.Errorf("unexpected checkin balance type: %T", value)
	}
	return balance, nil
}

func (s *BillingCacheService) getUserCheckinBalanceFromDB(ctx context.Context, userID int64) (float64, error) {
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("get user checkin balance: %w", err)
	}
	return user.CheckinBalance, nil
}

func (s *BillingCacheService) SetUserCheckinBalanceCache(ctx context.Context, userID int64, balance float64) error {
	cache := s.checkinBalanceCache()
	if cache == nil {
		return nil
	}
	if err := cache.SetUserCheckinBalance(ctx, userID, balance); err != nil {
		logger.LegacyPrintf("service.billing_cache", "Warning: set checkin balance cache failed for user %d: %v", userID, err)
		return err
	}
	return nil
}

// DeductCheckinBalanceCache atomically decrements the cached dedicated check-in
// balance (when present), mirroring the general balance delta path so concurrent
// settlements cannot regress the cache with an older absolute value.
func (s *BillingCacheService) DeductCheckinBalanceCache(ctx context.Context, userID int64, amount float64) error {
	cache := s.checkinBalanceCache()
	if cache == nil || amount <= 0 {
		return nil
	}
	return cache.DeductUserCheckinBalance(ctx, userID, amount)
}

// InvalidateUserCheckinBalance removes the cached dedicated check-in balance.
func (s *BillingCacheService) InvalidateUserCheckinBalance(ctx context.Context, userID int64) error {
	cache := s.checkinBalanceCache()
	if cache == nil {
		return nil
	}
	if err := cache.InvalidateUserCheckinBalance(ctx, userID); err != nil {
		logger.LegacyPrintf("service.billing_cache", "Warning: invalidate checkin balance cache failed for user %d: %v", userID, err)
		return err
	}
	return nil
}

// availableBalance returns the total spendable balance for this request's group.
// In check-in-only mode the general balance is neither included nor readable.
func (s *BillingCacheService) availableBalance(ctx context.Context, userID int64, allowCheckinBalance, checkinBalanceOnly bool) (float64, error) {
	if checkinBalanceOnly {
		return s.GetUserCheckinBalance(ctx, userID)
	}
	balance, err := s.GetUserBalance(ctx, userID)
	if err != nil {
		return 0, err
	}
	if !allowCheckinBalance {
		return balance, nil
	}
	checkinBalance, err := s.GetUserCheckinBalance(ctx, userID)
	if err != nil {
		return 0, err
	}
	return balance + checkinBalance, nil
}
