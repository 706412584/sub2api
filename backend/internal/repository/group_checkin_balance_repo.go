package repository

import (
	"context"
	"errors"
	"fmt"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

var _ service.GroupCheckinBalanceWhitelistRepository = (*groupRepository)(nil)

func (r *groupRepository) IsCheckinBalanceWhitelisted(ctx context.Context, groupID, userID int64) (bool, error) {
	if r == nil || r.sql == nil || groupID <= 0 || userID <= 0 {
		return false, nil
	}
	var allowed bool
	if err := scanSingleRow(ctx, r.sql, `
		SELECT EXISTS (
			SELECT 1
			FROM group_checkin_balance_whitelist
			WHERE group_id = $1 AND user_id = $2
		)
	`, []any{groupID, userID}, &allowed); err != nil {
		return false, err
	}
	return allowed, nil
}

func (r *groupRepository) ListCheckinBalanceWhitelist(ctx context.Context, groupID int64) ([]int64, error) {
	if r == nil || r.sql == nil || groupID <= 0 {
		return []int64{}, nil
	}
	rows, err := r.sql.QueryContext(ctx, `
		SELECT user_id
		FROM group_checkin_balance_whitelist
		WHERE group_id = $1
		ORDER BY user_id
	`, groupID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

func (r *groupRepository) ListCheckinBalanceWhitelistsBatch(ctx context.Context, groupIDs []int64) (map[int64][]int64, error) {
	out := make(map[int64][]int64, len(groupIDs))
	if r == nil || r.sql == nil || len(groupIDs) == 0 {
		return out, nil
	}
	rows, err := r.sql.QueryContext(ctx, `
		SELECT group_id, user_id
		FROM group_checkin_balance_whitelist
		WHERE group_id = ANY($1::bigint[])
		ORDER BY group_id, user_id
	`, pq.Array(groupIDs))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var groupID, userID int64
		if err := rows.Scan(&groupID, &userID); err != nil {
			return nil, err
		}
		out[groupID] = append(out[groupID], userID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *groupRepository) ValidateCheckinBalanceWhitelist(ctx context.Context, userIDs []int64) error {
	if r == nil || r.sql == nil {
		return nil
	}
	cleaned := uniquePositiveInt64s(userIDs)
	if len(cleaned) == 0 {
		return nil
	}
	if len(cleaned) > 2000 {
		return service.ErrInvalidCheckinWhitelistUser
	}
	return validateWhitelistUsers(ctx, r.sql, cleaned)
}

func validateWhitelistUsers(ctx context.Context, exec sqlExecutor, userIDs []int64) error {
	if len(userIDs) == 0 {
		return nil
	}
	var existing int
	if err := scanSingleRow(ctx, exec, `
		SELECT COUNT(*)
		FROM users
		WHERE id = ANY($1::bigint[]) AND deleted_at IS NULL
	`, []any{pq.Array(userIDs)}, &existing); err != nil {
		return err
	}
	if existing != len(userIDs) {
		return service.ErrInvalidCheckinWhitelistUser
	}
	return nil
}

func (r *groupRepository) ReplaceCheckinBalanceWhitelist(ctx context.Context, groupID int64, userIDs []int64) error {
	if r == nil || (r.client == nil && r.sql == nil) {
		return fmt.Errorf("group repository is not configured")
	}
	if groupID <= 0 {
		return service.ErrGroupNotFound
	}
	cleaned := uniquePositiveInt64s(userIDs)
	if len(cleaned) > 2000 {
		return service.ErrInvalidCheckinWhitelistUser
	}

	run := func(exec sqlExecutor) error {
		if err := validateWhitelistUsers(ctx, exec, cleaned); err != nil {
			return err
		}
		if _, err := exec.ExecContext(ctx, `
			DELETE FROM group_checkin_balance_whitelist
			WHERE group_id = $1
		`, groupID); err != nil {
			return err
		}
		if len(cleaned) == 0 {
			return nil
		}
		_, err := exec.ExecContext(ctx, `
			INSERT INTO group_checkin_balance_whitelist (group_id, user_id)
			SELECT $1, unnest($2::bigint[])
			ON CONFLICT (group_id, user_id) DO NOTHING
		`, groupID, pq.Array(cleaned))
		return err
	}

	if tx := dbent.TxFromContext(ctx); tx != nil {
		exec := sqlExecutorFromEntClient(tx.Client())
		if exec == nil {
			return fmt.Errorf("group whitelist sql executor is not configured")
		}
		return run(exec)
	}
	if r.client != nil {
		tx, err := r.client.Tx(ctx)
		if err != nil {
			if errors.Is(err, dbent.ErrTxStarted) {
				exec := txAwareSQLExecutor(ctx, r.sql, r.client)
				if exec == nil {
					return fmt.Errorf("group whitelist sql executor is not configured")
				}
				return run(exec)
			}
			return err
		}
		defer func() { _ = tx.Rollback() }()
		exec := sqlExecutorFromEntClient(tx.Client())
		if exec == nil {
			return fmt.Errorf("group whitelist sql executor is not configured")
		}
		if err := run(exec); err != nil {
			return err
		}
		return tx.Commit()
	}
	return run(r.sql)
}
