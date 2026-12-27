-- Migration: Check-in dedicated balance, eligibility rules, group whitelist and ledger.
-- All new spending/eligibility features are disabled by default at group level.

ALTER TABLE users
	ADD COLUMN IF NOT EXISTS checkin_balance NUMERIC(20,8) NOT NULL DEFAULT 0;

ALTER TABLE users
	ADD COLUMN IF NOT EXISTS checkin_override VARCHAR(16) NOT NULL DEFAULT 'inherit';

COMMENT ON COLUMN users.checkin_balance IS 'Dedicated daily check-in balance (USD), non-withdrawable';
COMMENT ON COLUMN users.checkin_override IS 'Check-in eligibility override: inherit / allow / deny';

ALTER TABLE groups
	ADD COLUMN IF NOT EXISTS checkin_balance_mode VARCHAR(16) NOT NULL DEFAULT 'off';

COMMENT ON COLUMN groups.checkin_balance_mode IS 'Whether check-in balance can be spent in this group: off / whitelist / all';

ALTER TABLE batch_image_jobs
	ADD COLUMN IF NOT EXISTS checkin_balance_allowed BOOLEAN NOT NULL DEFAULT FALSE;

COMMENT ON COLUMN batch_image_jobs.checkin_balance_allowed IS 'Whether this batch job was submitted through a group allowed to spend check-in balance';

ALTER TABLE user_checkins
	ADD COLUMN IF NOT EXISTS checkin_balance_after NUMERIC(20,8) NOT NULL DEFAULT 0;

COMMENT ON COLUMN user_checkins.checkin_balance_after IS 'User dedicated check-in balance after reward grant';

CREATE TABLE IF NOT EXISTS group_checkin_balance_whitelist (
	group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
	user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	PRIMARY KEY (group_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_group_checkin_balance_whitelist_user
	ON group_checkin_balance_whitelist (user_id);

COMMENT ON TABLE group_checkin_balance_whitelist IS 'Per-group user whitelist allowed to spend dedicated check-in balance';

CREATE TABLE IF NOT EXISTS user_checkin_balance_ledger (
	id BIGSERIAL PRIMARY KEY,
	user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	type VARCHAR(24) NOT NULL,
	amount NUMERIC(20,8) NOT NULL,
	balance_after NUMERIC(20,8) NOT NULL,
	reference_type VARCHAR(32) NOT NULL DEFAULT '',
	reference_id VARCHAR(512) NOT NULL DEFAULT '',
	notes TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_user_checkin_balance_ledger_user_created
	ON user_checkin_balance_ledger (user_id, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_user_checkin_balance_ledger_reference
	ON user_checkin_balance_ledger (reference_type, reference_id);

COMMENT ON TABLE user_checkin_balance_ledger IS 'Append-only ledger for dedicated check-in balance grants/spends/resets';

CREATE TABLE IF NOT EXISTS batch_image_balance_holds (
	batch_id VARCHAR(64) NOT NULL,
	api_key_id BIGINT NOT NULL,
	user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	balance_amount NUMERIC(20,8) NOT NULL DEFAULT 0,
	checkin_balance_amount NUMERIC(20,8) NOT NULL DEFAULT 0,
	status VARCHAR(16) NOT NULL DEFAULT 'held',
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	PRIMARY KEY (batch_id, api_key_id)
);

CREATE INDEX IF NOT EXISTS idx_batch_image_balance_holds_user
	ON batch_image_balance_holds (user_id);

COMMENT ON TABLE batch_image_balance_holds IS 'Source split for batch image balance holds so capture/release can refund to the originating wallet';

INSERT INTO settings (key, value)
VALUES
	('checkin_eligibility_mode', 'rules'),
	('checkin_eligibility_rules', '[{"id":"rule-recharge","name":"","enabled":true,"conditions":[{"type":"paid_recharge_amount","value":10}]},{"id":"rule-consumption","name":"","enabled":true,"conditions":[{"type":"effective_consumption_usd","value":10},{"type":"account_age_hours","value":24}]}]')
ON CONFLICT (key) DO NOTHING;

ALTER TABLE users
	ADD CONSTRAINT chk_users_checkin_balance_nonnegative CHECK (checkin_balance >= 0),
	ADD CONSTRAINT chk_users_checkin_override_valid CHECK (checkin_override IN ('inherit', 'allow', 'deny'));

ALTER TABLE groups
	ADD CONSTRAINT chk_groups_checkin_balance_mode_valid CHECK (checkin_balance_mode IN ('off', 'whitelist', 'all'));

ALTER TABLE user_checkin_balance_ledger
	ADD CONSTRAINT chk_user_checkin_balance_ledger_type_valid CHECK (type IN ('grant', 'spend', 'refund', 'admin_reset')),
	ADD CONSTRAINT chk_user_checkin_balance_ledger_balance_nonnegative CHECK (balance_after >= 0);

ALTER TABLE batch_image_balance_holds
	ADD CONSTRAINT chk_batch_image_balance_holds_amounts_nonnegative CHECK (balance_amount >= 0 AND checkin_balance_amount >= 0),
	ADD CONSTRAINT chk_batch_image_balance_holds_status_valid CHECK (status IN ('held', 'captured', 'released'));
