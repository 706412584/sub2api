package service

import "context"

// invalidateBatchImageBillingCache clears cached balances after batch image
// funds move directly in PostgreSQL (reserve/capture/release). Batch image
// paths don't go through the usage billing cache sync, so stale positive cache
// entries could otherwise authorize requests during the TTL window.
func invalidateBatchImageBillingCache(ctx context.Context, billingCache *BillingCacheService, userID int64) {
	if billingCache == nil || userID <= 0 {
		return
	}
	_ = billingCache.InvalidateUserBalance(ctx, userID)
	_ = billingCache.InvalidateUserCheckinBalance(ctx, userID)
}
