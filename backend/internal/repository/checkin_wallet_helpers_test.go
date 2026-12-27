//go:build unit

package repository

import (
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestTruncateCheckinLedgerReferenceID(t *testing.T) {
	short := "req-123"
	require.Equal(t, short, truncateCheckinLedgerReferenceID(short))

	long := strings.Repeat("x", 600)
	truncated := truncateCheckinLedgerReferenceID(long)
	require.Len(t, truncated, checkinLedgerReferenceIDMaxLen)
	require.Equal(t, 512, checkinLedgerReferenceIDMaxLen)
	require.Equal(t, long[:512], truncated)
}

func TestTruncateCheckinLedgerReferenceIDKeepsValidUTF8(t *testing.T) {
	value := strings.Repeat("你", 200)
	truncated := truncateCheckinLedgerReferenceID(value)
	require.LessOrEqual(t, len(truncated), checkinLedgerReferenceIDMaxLen)
	require.True(t, utf8.ValidString(truncated))
	require.Len(t, []rune(truncated), 170)
}

func TestValidNonNegativeFiniteAmount(t *testing.T) {
	require.True(t, validNonNegativeFiniteAmount(0))
	require.True(t, validNonNegativeFiniteAmount(1.25))
	require.False(t, validNonNegativeFiniteAmount(-0.01))
	require.False(t, validNonNegativeFiniteAmount(math.NaN()))
	require.False(t, validNonNegativeFiniteAmount(math.Inf(1)))
	require.False(t, validNonNegativeFiniteAmount(math.Inf(-1)))
}
