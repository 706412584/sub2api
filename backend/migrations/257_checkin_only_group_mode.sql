-- Migration: Add check-in-only group mode and persist its batch-image snapshot flag.

ALTER TABLE groups DROP CONSTRAINT IF EXISTS chk_groups_checkin_balance_mode_valid;
ALTER TABLE groups
	ADD CONSTRAINT chk_groups_checkin_balance_mode_valid
	CHECK (checkin_balance_mode IN ('off', 'whitelist', 'all', 'only'));

ALTER TABLE batch_image_jobs
	ADD COLUMN IF NOT EXISTS checkin_balance_only BOOLEAN NOT NULL DEFAULT FALSE;

COMMENT ON COLUMN batch_image_jobs.checkin_balance_only IS 'Whether this batch job was submitted through a check-in-only group';
