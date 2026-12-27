package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type checkinRepository struct {
	db *sql.DB
}

func NewCheckinRepository(_ *dbent.Client, sqlDB *sql.DB) service.CheckinRepository {
	return &checkinRepository{db: sqlDB}
}

func (r *checkinRepository) GetByUserAndDate(ctx context.Context, userID int64, checkinDate string) (*service.UserCheckin, error) {
	if r == nil || r.db == nil {
		return nil, nil
	}
	var record service.UserCheckin
	err := r.db.QueryRowContext(ctx, `
		SELECT id, user_id, checkin_date::text, reward_amount, balance_after, checkin_balance_after, source, created_at
		FROM user_checkins
		WHERE user_id = $1 AND checkin_date = $2::date
	`, userID, checkinDate).Scan(
		&record.ID,
		&record.UserID,
		&record.CheckinDate,
		&record.RewardAmount,
		&record.BalanceAfter,
		&record.CheckinBalanceAfter,
		&record.Source,
		&record.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &record, nil
}

func (r *checkinRepository) ListByUserAndDateRange(ctx context.Context, userID int64, startDate string, endDate string) ([]*service.UserCheckin, error) {
	if r == nil || r.db == nil {
		return []*service.UserCheckin{}, nil
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, user_id, checkin_date::text, reward_amount, balance_after, checkin_balance_after, source, created_at
		FROM user_checkins
		WHERE user_id = $1
		  AND checkin_date >= $2::date
		  AND checkin_date <= $3::date
		ORDER BY checkin_date DESC, id DESC
	`, userID, startDate, endDate)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	records := make([]*service.UserCheckin, 0)
	for rows.Next() {
		var record service.UserCheckin
		if err := rows.Scan(
			&record.ID,
			&record.UserID,
			&record.CheckinDate,
			&record.RewardAmount,
			&record.BalanceAfter,
			&record.CheckinBalanceAfter,
			&record.Source,
			&record.CreatedAt,
		); err != nil {
			return nil, err
		}
		records = append(records, &record)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return records, nil
}

func (r *checkinRepository) CountAndSumByUser(ctx context.Context, userID int64) (int64, float64, error) {
	if r == nil || r.db == nil {
		return 0, 0, nil
	}
	var totalCheckins int64
	var totalReward float64
	err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(reward_amount), 0)
		FROM user_checkins
		WHERE user_id = $1
	`, userID).Scan(&totalCheckins, &totalReward)
	if err != nil {
		return 0, 0, err
	}
	return totalCheckins, totalReward, nil
}

func (r *checkinRepository) CountCurrentStreak(ctx context.Context, userID int64, startDate string) (int, error) {
	if r == nil || r.db == nil {
		return 0, nil
	}
	var streak int
	err := r.db.QueryRowContext(ctx, `
		WITH ordered AS (
			SELECT checkin_date,
			       ROW_NUMBER() OVER (ORDER BY checkin_date DESC) AS rn
			FROM user_checkins
			WHERE user_id = $1
			  AND checkin_date <= $2::date
		)
		SELECT COUNT(*)
		FROM ordered
		WHERE checkin_date = ($2::date - ((rn - 1) * INTERVAL '1 day'))::date
	`, userID, startDate).Scan(&streak)
	if err != nil {
		return 0, err
	}
	return streak, nil
}

func (r *checkinRepository) Claim(ctx context.Context, userID int64, checkinDate string, rewardAmount float64) (*service.UserCheckin, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("checkin repository is not configured")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	// Re-check account status and manual deny inside the transaction so an
	// admin disabling/denying the user cannot race with a claim that already
	// passed the pre-transaction eligibility check.
	var userStatus, checkinOverride string
	err = tx.QueryRowContext(ctx, `
		SELECT status, checkin_override
		FROM users
		WHERE id = $1 AND deleted_at IS NULL
		FOR UPDATE
	`, userID).Scan(&userStatus, &checkinOverride)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	if userStatus != service.StatusActive || service.NormalizeCheckinOverride(checkinOverride) == service.CheckinOverrideDeny {
		return nil, service.ErrCheckinNotEligible
	}

	var id int64
	var createdAt time.Time
	err = tx.QueryRowContext(ctx, `
		INSERT INTO user_checkins (user_id, checkin_date, reward_amount, balance_after, checkin_balance_after, source)
		VALUES ($1, $2::date, $3, 0, 0, 'daily_checkin')
		ON CONFLICT (user_id, checkin_date) DO NOTHING
		RETURNING id, created_at
	`, userID, checkinDate, rewardAmount).Scan(&id, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrCheckinAlreadyClaimed
	}
	if err != nil {
		return nil, err
	}

	var mainBalanceAfter, checkinBalanceAfter float64
	err = tx.QueryRowContext(ctx, `
		UPDATE users
		SET checkin_balance = checkin_balance + $1, updated_at = NOW()
		WHERE id = $2 AND deleted_at IS NULL
		RETURNING balance, checkin_balance
	`, rewardAmount, userID).Scan(&mainBalanceAfter, &checkinBalanceAfter)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE user_checkins
		SET balance_after = $1, checkin_balance_after = $2
		WHERE id = $3
	`, mainBalanceAfter, checkinBalanceAfter, id); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO user_checkin_balance_ledger
			(user_id, type, amount, balance_after, reference_type, reference_id, notes)
		VALUES ($1, 'grant', $2, $3, 'checkin', $4, '')
	`, userID, rewardAmount, checkinBalanceAfter, strconv.FormatInt(id, 10)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return &service.UserCheckin{
		ID:                  id,
		UserID:              userID,
		CheckinDate:         checkinDate,
		RewardAmount:        rewardAmount,
		BalanceAfter:        mainBalanceAfter,
		CheckinBalanceAfter: checkinBalanceAfter,
		Source:              "daily_checkin",
		CreatedAt:           createdAt,
	}, nil
}

func (r *checkinRepository) GetUserSnapshot(ctx context.Context, userID int64) (*service.CheckinUserSnapshot, error) {
	if r == nil || r.db == nil {
		return nil, nil
	}
	var snapshot service.CheckinUserSnapshot
	err := r.db.QueryRowContext(ctx, `
		SELECT balance, checkin_balance, status, checkin_override, created_at
		FROM users
		WHERE id = $1 AND deleted_at IS NULL
	`, userID).Scan(
		&snapshot.Balance,
		&snapshot.CheckinBalance,
		&snapshot.Status,
		&snapshot.CheckinOverride,
		&snapshot.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	snapshot.CheckinOverride = service.NormalizeCheckinOverride(snapshot.CheckinOverride)
	return &snapshot, nil
}

func (r *checkinRepository) GetEligibilityMetrics(ctx context.Context, userID int64) (service.CheckinEligibilityMetrics, error) {
	batch, err := r.GetEligibilityMetricsBatch(ctx, []int64{userID})
	if err != nil {
		return service.CheckinEligibilityMetrics{}, err
	}
	return batch[userID], nil
}

func (r *checkinRepository) GetEligibilityMetricsBatch(ctx context.Context, userIDs []int64) (map[int64]service.CheckinEligibilityMetrics, error) {
	out := make(map[int64]service.CheckinEligibilityMetrics, len(userIDs))
	if r == nil || r.db == nil || len(userIDs) == 0 {
		return out, nil
	}
	cleaned := uniquePositiveInt64s(userIDs)
	if len(cleaned) == 0 {
		return out, nil
	}

	paidRecharge, err := queryPaidRechargeTotals(ctx, r.db, cleaned)
	if err != nil {
		return nil, err
	}
	rawConsumption, err := queryRawConsumptionTotals(ctx, r.db, cleaned)
	if err != nil {
		return nil, err
	}
	ledgerNet, err := queryCheckinLedgerNetTotals(ctx, r.db, cleaned)
	if err != nil {
		return nil, err
	}
	for _, userID := range cleaned {
		netCheckinSpent := -ledgerNet[userID]
		if netCheckinSpent < 0 {
			netCheckinSpent = 0
		}
		effective := rawConsumption[userID] - netCheckinSpent
		if effective < 0 {
			effective = 0
		}
		out[userID] = service.CheckinEligibilityMetrics{
			PaidRechargeAmount:      paidRecharge[userID],
			EffectiveConsumptionUSD: effective,
		}
	}
	return out, nil
}

type queryContextExecutor interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func queryPaidRechargeTotals(ctx context.Context, q queryContextExecutor, userIDs []int64) (map[int64]float64, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT user_id,
		       COALESCE(SUM(GREATEST(
		           amount
		           - COALESCE(bonus_amount, 0)
		           - CASE
		               WHEN status IN ('PARTIALLY_REFUNDED', 'REFUNDED', 'REFUND_REQUESTED', 'REFUND_PENDING', 'REFUNDING')
		                   THEN COALESCE(refund_amount, 0)
		               ELSE 0
		             END,
		           0
		       )), 0)
		FROM payment_orders
		WHERE user_id = ANY($1::bigint[])
		  AND order_type = 'balance'
		  AND paid_at IS NOT NULL
		  AND completed_at IS NOT NULL
		GROUP BY user_id
	`, pq.Array(userIDs))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[int64]float64, len(userIDs))
	for rows.Next() {
		var userID int64
		var total float64
		if err := rows.Scan(&userID, &total); err != nil {
			return nil, err
		}
		out[userID] = total
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func queryRawConsumptionTotals(ctx context.Context, q queryContextExecutor, userIDs []int64) (map[int64]float64, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT user_id, COALESCE(SUM(actual_cost), 0)
		FROM usage_logs
		WHERE user_id = ANY($1::bigint[])
		  AND billing_type = 0
		  AND actual_cost > 0
		GROUP BY user_id
	`, pq.Array(userIDs))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[int64]float64, len(userIDs))
	for rows.Next() {
		var userID int64
		var total float64
		if err := rows.Scan(&userID, &total); err != nil {
			return nil, err
		}
		out[userID] = total
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func queryCheckinLedgerNetTotals(ctx context.Context, q queryContextExecutor, userIDs []int64) (map[int64]float64, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT user_id, COALESCE(SUM(amount), 0)
		FROM user_checkin_balance_ledger
		WHERE user_id = ANY($1::bigint[])
		  AND type IN ('spend', 'refund')
		GROUP BY user_id
	`, pq.Array(userIDs))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[int64]float64, len(userIDs))
	for rows.Next() {
		var userID int64
		var total float64
		if err := rows.Scan(&userID, &total); err != nil {
			return nil, err
		}
		out[userID] = total
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *checkinRepository) ListLedgerPaginated(ctx context.Context, userID int64, page, pageSize int) ([]service.CheckinBalanceLedgerEntry, int64, error) {
	if r == nil || r.db == nil {
		return []service.CheckinBalanceLedgerEntry{}, 0, nil
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	var total int64
	if err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM user_checkin_balance_ledger
		WHERE user_id = $1
	`, userID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, user_id, type, amount, balance_after, reference_type, reference_id, notes, created_at
		FROM user_checkin_balance_ledger
		WHERE user_id = $1
		ORDER BY created_at DESC, id DESC
		OFFSET $2
		LIMIT $3
	`, userID, (page-1)*pageSize, pageSize)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	entries := make([]service.CheckinBalanceLedgerEntry, 0)
	for rows.Next() {
		var entry service.CheckinBalanceLedgerEntry
		if err := rows.Scan(
			&entry.ID,
			&entry.UserID,
			&entry.Type,
			&entry.Amount,
			&entry.BalanceAfter,
			&entry.ReferenceType,
			&entry.ReferenceID,
			&entry.Notes,
			&entry.CreatedAt,
		); err != nil {
			return nil, 0, err
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return entries, total, nil
}

func (r *checkinRepository) BatchSetCheckinOverride(ctx context.Context, userIDs []int64, override string) (int64, error) {
	if r == nil || r.db == nil {
		return 0, nil
	}
	normalized, err := service.ValidateCheckinOverride(override)
	if err != nil {
		return 0, err
	}
	cleaned := uniquePositiveInt64s(userIDs)
	if len(cleaned) == 0 {
		return 0, nil
	}
	res, err := r.db.ExecContext(ctx, `
		UPDATE users
		SET checkin_override = $1, updated_at = NOW()
		WHERE id = ANY($2::bigint[]) AND deleted_at IS NULL
	`, normalized, pq.Array(cleaned))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (r *checkinRepository) ResetUserCheckinBalance(ctx context.Context, userID int64) (service.BalanceChange, error) {
	if r == nil || r.db == nil {
		return service.BalanceChange{}, fmt.Errorf("checkin repository is not configured")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return service.BalanceChange{}, err
	}
	defer func() { _ = tx.Rollback() }()

	// Forfeit any check-in funds currently held by in-flight batch image jobs so
	// later capture/release cannot refund the reset balance back to the user.
	// Lock order is holds -> users, matching batch image capture/release
	// (hold row FOR UPDATE then users UPDATE) to avoid deadlocks.
	var forfeitedHold float64
	if err := tx.QueryRowContext(ctx, `
		WITH held AS (
			SELECT batch_id, api_key_id, checkin_balance_amount
			FROM batch_image_balance_holds
			WHERE user_id = $1
			  AND status = 'held'
			  AND checkin_balance_amount > 0
			FOR UPDATE
		),
		cleared AS (
			UPDATE batch_image_balance_holds AS h
			SET checkin_balance_amount = 0
			FROM held
			WHERE h.batch_id = held.batch_id AND h.api_key_id = held.api_key_id
		)
		SELECT COALESCE(SUM(checkin_balance_amount), 0)
		FROM held
	`, userID).Scan(&forfeitedHold); err != nil {
		return service.BalanceChange{}, err
	}

	var oldBalance float64
	err = tx.QueryRowContext(ctx, `
		SELECT checkin_balance
		FROM users
		WHERE id = $1 AND deleted_at IS NULL
		FOR UPDATE
	`, userID).Scan(&oldBalance)
	if errors.Is(err, sql.ErrNoRows) {
		return service.BalanceChange{}, service.ErrUserNotFound
	}
	if err != nil {
		return service.BalanceChange{}, err
	}

	if oldBalance < 0 {
		oldBalance = 0
	}
	if forfeitedHold < 0 {
		forfeitedHold = 0
	}
	totalCleared := oldBalance + forfeitedHold
	if totalCleared <= 0 {
		return service.BalanceChange{Old: oldBalance, New: oldBalance}, nil
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE users
		SET checkin_balance = 0, updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
	`, userID); err != nil {
		return service.BalanceChange{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO user_checkin_balance_ledger
			(user_id, type, amount, balance_after, reference_type, reference_id, notes)
		VALUES ($1, 'admin_reset', $2, 0, 'admin_reset', '', '')
	`, userID, -totalCleared); err != nil {
		return service.BalanceChange{}, err
	}
	if err := tx.Commit(); err != nil {
		return service.BalanceChange{}, err
	}
	return service.BalanceChange{Old: oldBalance, New: 0}, nil
}
