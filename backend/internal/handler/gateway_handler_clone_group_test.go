//go:build unit

package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestCloneAPIKeyWithGroup_FailsClosedForCheckinBalanceOnGroupSwitch(t *testing.T) {
	originalGroupID := int64(10)
	apiKey := &service.APIKey{
		ID:      1,
		UserID:  2,
		GroupID: &originalGroupID,
		Group:   &service.Group{ID: originalGroupID},
		User:    &service.User{ID: 2, CheckinBalanceAllowed: true, CheckinBalanceOnly: true},
	}

	sameGroupClone := cloneAPIKeyWithGroup(apiKey, &service.Group{ID: originalGroupID})
	require.NotNil(t, sameGroupClone)
	require.True(t, sameGroupClone.User.CheckinBalanceAllowed)
	require.True(t, sameGroupClone.User.CheckinBalanceOnly)
	require.True(t, apiKey.User.CheckinBalanceAllowed)

	fallbackGroup := &service.Group{ID: 20}
	fallbackClone := cloneAPIKeyWithGroup(apiKey, fallbackGroup)
	require.NotNil(t, fallbackClone)
	require.Equal(t, int64(20), *fallbackClone.GroupID)
	require.False(t, fallbackClone.User.CheckinBalanceAllowed)
	require.False(t, fallbackClone.User.CheckinBalanceOnly)
	require.True(t, apiKey.User.CheckinBalanceAllowed, "original API key must not be mutated")
	require.True(t, apiKey.User.CheckinBalanceOnly, "original API key must not be mutated")
	require.NotSame(t, apiKey.User, fallbackClone.User)
}

func TestCloneAPIKeyWithGroup_NilGroupIDFailsClosed(t *testing.T) {
	apiKey := &service.APIKey{
		ID:     1,
		Group:  &service.Group{ID: 10},
		User:   &service.User{ID: 2, CheckinBalanceAllowed: true},
		UserID: 2,
	}
	cloned := cloneAPIKeyWithGroup(apiKey, &service.Group{ID: 10})
	require.NotNil(t, cloned)
	require.False(t, cloned.User.CheckinBalanceAllowed)
}
