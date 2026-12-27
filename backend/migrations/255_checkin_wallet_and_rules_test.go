package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckinWalletAndRulesMigration(t *testing.T) {
	content, err := FS.ReadFile("255_checkin_wallet_and_rules.sql")
	require.NoError(t, err)
	sql := strings.Join(strings.Fields(string(content)), " ")

	for _, fragment := range []string{
		"ALTER TABLE users ADD COLUMN IF NOT EXISTS checkin_balance NUMERIC(20,8) NOT NULL DEFAULT 0",
		"ALTER TABLE users ADD COLUMN IF NOT EXISTS checkin_override VARCHAR(16) NOT NULL DEFAULT 'inherit'",
		"ALTER TABLE groups ADD COLUMN IF NOT EXISTS checkin_balance_mode VARCHAR(16) NOT NULL DEFAULT 'off'",
		"ALTER TABLE batch_image_jobs ADD COLUMN IF NOT EXISTS checkin_balance_allowed BOOLEAN NOT NULL DEFAULT FALSE",
		"ALTER TABLE user_checkins ADD COLUMN IF NOT EXISTS checkin_balance_after NUMERIC(20,8) NOT NULL DEFAULT 0",
		"CREATE TABLE IF NOT EXISTS group_checkin_balance_whitelist",
		"CREATE TABLE IF NOT EXISTS user_checkin_balance_ledger",
		"reference_id VARCHAR(512) NOT NULL DEFAULT ''",
		"CREATE TABLE IF NOT EXISTS batch_image_balance_holds",
		"checkin_balance_amount NUMERIC(20,8) NOT NULL DEFAULT 0",
		"chk_users_checkin_balance_nonnegative CHECK (checkin_balance >= 0)",
		"chk_users_checkin_override_valid CHECK (checkin_override IN ('inherit', 'allow', 'deny'))",
		"chk_groups_checkin_balance_mode_valid CHECK (checkin_balance_mode IN ('off', 'whitelist', 'all'))",
		"chk_user_checkin_balance_ledger_type_valid CHECK (type IN ('grant', 'spend', 'refund', 'admin_reset'))",
		"chk_user_checkin_balance_ledger_balance_nonnegative CHECK (balance_after >= 0)",
		"chk_batch_image_balance_holds_amounts_nonnegative CHECK (balance_amount >= 0 AND checkin_balance_amount >= 0)",
		"chk_batch_image_balance_holds_status_valid CHECK (status IN ('held', 'captured', 'released'))",
		"('checkin_eligibility_mode', 'rules')",
		"paid_recharge_amount",
		"effective_consumption_usd",
		"account_age_hours",
		"ON CONFLICT (key) DO NOTHING",
	} {
		require.Contains(t, sql, fragment)
	}
}
