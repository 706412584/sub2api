package repository

import (
	"context"
	"fmt"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.CheckinBalanceDeductRepository = (*userRepository)(nil)

// DeductBalanceWithCheckin is the legacy/degraded billing fallback. It mirrors
// the unified usage billing split: check-in balance first when allowed, then
// general balance with the existing overdraft semantics; check-in-only groups
// never touch the general balance.
func (r *userRepository) DeductBalanceWithCheckin(ctx context.Context, userID int64, amount float64, allowCheckin, checkinOnly bool, requestID string) (service.CheckinBalanceDeductResult, error) {
	if !validNonNegativeFiniteAmount(amount) {
		return service.CheckinBalanceDeductResult{}, fmt.Errorf("deduction amount must be a nonnegative finite number")
	}
	if amount == 0 {
		return service.CheckinBalanceDeductResult{Sufficient: true}, nil
	}
	rows, err := clientFromContext(ctx, r.client).QueryContext(ctx, `
		WITH target AS (
			SELECT id, balance, checkin_balance
			FROM users
			WHERE id = $2 AND deleted_at IS NULL
			FOR UPDATE
		),
		calc AS (
			SELECT id,
			       balance,
			       checkin_balance,
			       CASE WHEN $3 THEN LEAST(checkin_balance, $1::numeric) ELSE 0 END AS checkin_used
			FROM target
		),
		alloc AS (
			SELECT id,
			       balance,
			       checkin_balance,
			       checkin_used,
			       CASE WHEN $5 THEN 0::numeric ELSE $1::numeric - checkin_used END AS balance_used,
			       CASE WHEN $5 THEN checkin_used >= $1::numeric ELSE balance + checkin_used >= $1::numeric END AS sufficient
			FROM calc
		),
		updated AS (
			UPDATE users AS u
			SET checkin_balance = alloc.checkin_balance - alloc.checkin_used,
				balance = alloc.balance - alloc.balance_used,
				updated_at = NOW()
			FROM alloc
			WHERE u.id = alloc.id AND u.deleted_at IS NULL
			RETURNING u.balance, u.checkin_balance, alloc.checkin_used, alloc.sufficient
		),
		ledger AS (
			INSERT INTO user_checkin_balance_ledger
				(user_id, type, amount, balance_after, reference_type, reference_id, notes)
			SELECT $2, 'spend', -checkin_used, checkin_balance, 'usage_billing', $4, ''
			FROM updated
			WHERE checkin_used > 0
		)
		SELECT balance, checkin_balance, checkin_used, sufficient
		FROM updated
	`, amount, userID, allowCheckin, truncateCheckinLedgerReferenceID(requestID), checkinOnly)
	if err != nil {
		return service.CheckinBalanceDeductResult{}, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if rowsErr := rows.Err(); rowsErr != nil {
			return service.CheckinBalanceDeductResult{}, rowsErr
		}
		return service.CheckinBalanceDeductResult{}, service.ErrUserNotFound
	}
	var result service.CheckinBalanceDeductResult
	if err := rows.Scan(&result.NewBalance, &result.NewCheckinBalance, &result.CheckinUsed, &result.Sufficient); err != nil {
		return service.CheckinBalanceDeductResult{}, err
	}
	return result, rows.Err()
}
