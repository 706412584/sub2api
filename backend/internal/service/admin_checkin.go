package service

import (
	"context"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
)

const maxBatchCheckinOverrideUsers = 500

// enrichUsersWithCheckinEligibility fills admin-only computed check-in fields.
func (s *adminServiceImpl) enrichUsersWithCheckinEligibility(ctx context.Context, users []User) {
	if s == nil || s.checkinRepo == nil || len(users) == 0 {
		return
	}
	ids := make([]int64, 0, len(users))
	for i := range users {
		if users[i].ID > 0 {
			ids = append(ids, users[i].ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	metrics, err := s.checkinRepo.GetEligibilityMetricsBatch(ctx, ids)
	if err != nil {
		logger.LegacyPrintf("service.admin", "failed to load checkin eligibility metrics: err=%v", err)
		metrics = map[int64]CheckinEligibilityMetrics{}
	}
	settings := &CheckinSettings{
		EligibilityMode:  CheckinEligibilityModeRules,
		EligibilityRules: DefaultCheckinEligibilityRules(),
	}
	if s.settingService != nil {
		loaded, loadErr := s.settingService.GetCheckinSettings(ctx)
		if loadErr != nil {
			logger.LegacyPrintf("service.admin", "failed to load checkin settings: err=%v", loadErr)
		} else if loaded != nil {
			settings = loaded
		}
	}
	now := time.Now()
	for i := range users {
		user := &users[i]
		metric := metrics[user.ID]
		result := EvaluateCheckinEligibility(CheckinEligibilityInput{
			Mode:                    settings.EligibilityMode,
			Rules:                   settings.EligibilityRules,
			Override:                user.CheckinOverride,
			Active:                  user.Status == StatusActive,
			CreatedAt:               user.CreatedAt,
			Now:                     now,
			PaidRechargeAmount:      metric.PaidRechargeAmount,
			EffectiveConsumptionUSD: metric.EffectiveConsumptionUSD,
		})
		user.CheckinEligible = result.Eligible
		user.CheckinEligibilitySource = result.Source
		user.PaidRechargeTotal = metric.PaidRechargeAmount
		user.EffectiveConsumptionTotal = metric.EffectiveConsumptionUSD
	}
}

func (s *adminServiceImpl) BatchSetCheckinOverride(ctx context.Context, userIDs []int64, override string) (int, error) {
	normalized, err := ValidateCheckinOverride(override)
	if err != nil {
		return 0, err
	}
	cleaned := cleanPositiveUserIDs(userIDs)
	if len(cleaned) == 0 {
		return 0, nil
	}
	if s == nil || s.checkinRepo == nil {
		return 0, ErrServiceUnavailable
	}
	total := 0
	for start := 0; start < len(cleaned); start += maxBatchCheckinOverrideUsers {
		end := start + maxBatchCheckinOverrideUsers
		if end > len(cleaned) {
			end = len(cleaned)
		}
		affected, err := s.checkinRepo.BatchSetCheckinOverride(ctx, cleaned[start:end], normalized)
		if err != nil {
			return total, err
		}
		total += int(affected)
	}
	logger.LegacyPrintf("service.admin", "audit: batch checkin override requested=%d affected=%d override=%s", len(cleaned), total, normalized)
	return total, nil
}

// ListUserIDsForBatchCheckin returns all non-deleted user IDs for bulk
// check-in override updates without loading subscriptions or computed fields.
func (s *adminServiceImpl) ListUserIDsForBatchCheckin(ctx context.Context) ([]int64, error) {
	if s == nil || s.userRepo == nil {
		return nil, ErrServiceUnavailable
	}
	const pageSize = 1000
	includeSubscriptions := false
	filters := UserListFilters{IncludeSubscriptions: &includeSubscriptions}
	ids := make([]int64, 0)
	for page := 1; ; page++ {
		users, result, err := s.userRepo.ListWithFilters(ctx, pagination.PaginationParams{
			Page:      page,
			PageSize:  pageSize,
			SortBy:    "id",
			SortOrder: pagination.SortOrderAsc,
		}, filters)
		if err != nil {
			return nil, err
		}
		for i := range users {
			if users[i].ID > 0 {
				ids = append(ids, users[i].ID)
			}
		}
		if len(users) < pageSize || (result != nil && int64(len(ids)) >= result.Total) {
			break
		}
	}
	return ids, nil
}

func cleanPositiveUserIDs(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func (s *adminServiceImpl) ResetUserCheckinBalance(ctx context.Context, userID int64) (*User, error) {
	if userID <= 0 {
		return nil, ErrUserNotFound
	}
	if s == nil || s.checkinRepo == nil {
		return nil, ErrServiceUnavailable
	}
	if _, err := s.checkinRepo.ResetUserCheckinBalance(ctx, userID); err != nil {
		return nil, err
	}
	// Always invalidate: reset may also forfeit held batch-image check-in funds
	// even when the visible check-in balance was already zero.
	if s.authCacheInvalidator != nil {
		s.authCacheInvalidator.InvalidateAuthCacheByUserID(context.WithoutCancel(ctx), userID)
	}
	if s.billingCacheService != nil {
		cacheCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = s.billingCacheService.InvalidateUserCheckinBalance(cacheCtx, userID)
		cancel()
	}
	return s.GetUser(ctx, userID)
}

func (s *adminServiceImpl) listCheckinLedgerHistory(ctx context.Context, userID int64, params pagination.PaginationParams) ([]RedeemCode, int64, error) {
	if s == nil || s.checkinRepo == nil {
		return []RedeemCode{}, 0, nil
	}
	page := params.Page
	if page < 1 {
		page = 1
	}
	pageSize := params.PageSize
	if pageSize < 1 {
		pageSize = 20
	}
	entries, total, err := s.checkinRepo.ListLedgerPaginated(ctx, userID, page, pageSize)
	if err != nil {
		return nil, 0, err
	}
	codes := make([]RedeemCode, 0, len(entries))
	for _, entry := range entries {
		codes = append(codes, checkinLedgerEntryToRedeemCode(entry, userID))
	}
	return codes, total, nil
}

func (s *adminServiceImpl) listCheckinLedgerForMerge(ctx context.Context, userID int64, needed int) ([]RedeemCode, int64, error) {
	if needed <= 0 || s == nil || s.checkinRepo == nil {
		return nil, 0, nil
	}
	entries, total, err := s.checkinRepo.ListLedgerPaginated(ctx, userID, 1, needed)
	if err != nil {
		return nil, 0, err
	}
	codes := make([]RedeemCode, 0, len(entries))
	for _, entry := range entries {
		codes = append(codes, checkinLedgerEntryToRedeemCode(entry, userID))
	}
	return codes, total, nil
}

func checkinLedgerEntryToRedeemCode(entry CheckinBalanceLedgerEntry, userID int64) RedeemCode {
	entryType := "checkin_" + entry.Type
	if entry.Type == "" {
		entryType = RedeemTypeCheckinBalance
	}
	usedAt := entry.CreatedAt
	usedBy := userID
	return RedeemCode{
		ID:        -(1_000_000_000_000 + entry.ID),
		Code:      fmt.Sprintf("CHECKIN-%d", entry.ID),
		Type:      entryType,
		Value:     entry.Amount,
		Status:    StatusUsed,
		UsedBy:    &usedBy,
		UsedAt:    &usedAt,
		Notes:     entry.Notes,
		CreatedAt: entry.CreatedAt,
	}
}
