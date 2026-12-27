package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckinOnlyGroupModeMigration(t *testing.T) {
	content, err := FS.ReadFile("257_checkin_only_group_mode.sql")
	require.NoError(t, err)
	sql := strings.Join(strings.Fields(string(content)), " ")

	for _, fragment := range []string{
		"ALTER TABLE groups DROP CONSTRAINT IF EXISTS chk_groups_checkin_balance_mode_valid",
		"CHECK (checkin_balance_mode IN ('off', 'whitelist', 'all', 'only'))",
		"ALTER TABLE batch_image_jobs ADD COLUMN IF NOT EXISTS checkin_balance_only BOOLEAN NOT NULL DEFAULT FALSE",
	} {
		require.Contains(t, sql, fragment)
	}
}
