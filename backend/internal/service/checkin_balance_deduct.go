package service

import "context"

// CheckinBalanceDeductResult describes an atomic legacy-path deduction split.
type CheckinBalanceDeductResult struct {
	NewBalance        float64
	NewCheckinBalance float64
	CheckinUsed       float64
	Sufficient        bool
}

// CheckinBalanceDeductRepository is an optional capability implemented by the production user repository.
type CheckinBalanceDeductRepository interface {
	DeductBalanceWithCheckin(ctx context.Context, userID int64, amount float64, allowCheckin, checkinOnly bool, requestID string) (CheckinBalanceDeductResult, error)
}
