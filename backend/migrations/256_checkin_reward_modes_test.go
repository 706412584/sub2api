package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckinRewardModesMigration(t *testing.T) {
	content, err := FS.ReadFile("256_checkin_reward_modes.sql")
	require.NoError(t, err)
	sql := strings.Join(strings.Fields(string(content)), " ")

	for _, fragment := range []string{
		"('checkin_reward_mode', 'fixed')",
		"('checkin_reward_min_amount', '0.10000000')",
		"('checkin_reward_max_amount', '0.50000000')",
		"('checkin_reward_increment_amount', '0.10000000')",
		"('checkin_reward_increment_max_amount', '5.00000000')",
		"ON CONFLICT (key) DO NOTHING",
	} {
		require.Contains(t, sql, fragment)
	}
}
