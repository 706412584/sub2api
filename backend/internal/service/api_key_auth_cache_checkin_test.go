package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

type checkinWhitelistGroupRepoStub struct {
	GroupRepository
	allowed bool
	called  bool
}

func (r *checkinWhitelistGroupRepoStub) IsCheckinBalanceWhitelisted(_ context.Context, groupID, userID int64) (bool, error) {
	r.called = true
	return r.allowed, nil
}

func (r *checkinWhitelistGroupRepoStub) ListCheckinBalanceWhitelist(context.Context, int64) ([]int64, error) {
	return nil, nil
}

func (r *checkinWhitelistGroupRepoStub) ListCheckinBalanceWhitelistsBatch(context.Context, []int64) (map[int64][]int64, error) {
	return nil, nil
}

func (r *checkinWhitelistGroupRepoStub) ValidateCheckinBalanceWhitelist(context.Context, []int64) error {
	return nil
}

func (r *checkinWhitelistGroupRepoStub) ReplaceCheckinBalanceWhitelist(context.Context, int64, []int64) error {
	return nil
}

func checkinAuthTestAPIKey(mode string) *APIKey {
	groupID := int64(55)
	return &APIKey{
		ID:      8,
		UserID:  21,
		GroupID: &groupID,
		Name:    "checkin-auth",
		Status:  StatusActive,
		User: &User{
			ID:     21,
			Email:  "checkin@test.local",
			Status: StatusActive,
		},
		Group: &Group{
			ID:                 groupID,
			Name:               "Whitelist Group",
			Platform:           PlatformAnthropic,
			Status:             StatusActive,
			SubscriptionType:   SubscriptionTypeStandard,
			CheckinBalanceMode: mode,
			RateMultiplier:     1,
		},
	}
}

func TestAPIKeyAuthSnapshotCheckinBalanceAllowed(t *testing.T) {
	t.Run("whitelist group allowed", func(t *testing.T) {
		repo := &checkinWhitelistGroupRepoStub{allowed: true}
		svc := &APIKeyService{groupRepo: repo}
		snapshot := svc.snapshotFromAPIKey(context.Background(), checkinAuthTestAPIKey(CheckinBalanceModeWhitelist))
		require.NotNil(t, snapshot)
		require.True(t, repo.called)
		require.True(t, snapshot.User.CheckinBalanceAllowed)
		require.Equal(t, CheckinBalanceModeWhitelist, snapshot.Group.CheckinBalanceMode)

		payload, err := json.Marshal(snapshot)
		require.NoError(t, err)
		var restored APIKeyAuthSnapshot
		require.NoError(t, json.Unmarshal(payload, &restored))
		apiKey := svc.snapshotToAPIKey("sk-test", &restored)
		require.True(t, apiKey.User.CheckinBalanceAllowed)
		require.Equal(t, CheckinBalanceModeWhitelist, apiKey.Group.CheckinBalanceMode)
	})

	t.Run("whitelist group denied", func(t *testing.T) {
		repo := &checkinWhitelistGroupRepoStub{allowed: false}
		svc := &APIKeyService{groupRepo: repo}
		snapshot := svc.snapshotFromAPIKey(context.Background(), checkinAuthTestAPIKey(CheckinBalanceModeWhitelist))
		require.NotNil(t, snapshot)
		require.False(t, snapshot.User.CheckinBalanceAllowed)
	})

	t.Run("all mode does not require whitelist lookup", func(t *testing.T) {
		repo := &checkinWhitelistGroupRepoStub{allowed: false}
		svc := &APIKeyService{groupRepo: repo}
		snapshot := svc.snapshotFromAPIKey(context.Background(), checkinAuthTestAPIKey(CheckinBalanceModeAll))
		require.True(t, snapshot.User.CheckinBalanceAllowed)
		require.False(t, snapshot.User.CheckinBalanceOnly)
		require.False(t, repo.called)
	})

	t.Run("only mode allows checkin balance and blocks general balance", func(t *testing.T) {
		repo := &checkinWhitelistGroupRepoStub{allowed: false}
		svc := &APIKeyService{groupRepo: repo}
		snapshot := svc.snapshotFromAPIKey(context.Background(), checkinAuthTestAPIKey(CheckinBalanceModeOnly))
		require.True(t, snapshot.User.CheckinBalanceAllowed)
		require.True(t, snapshot.User.CheckinBalanceOnly)
		require.Equal(t, CheckinBalanceModeOnly, snapshot.Group.CheckinBalanceMode)
		require.False(t, repo.called)

		payload, err := json.Marshal(snapshot)
		require.NoError(t, err)
		var restored APIKeyAuthSnapshot
		require.NoError(t, json.Unmarshal(payload, &restored))
		apiKey := svc.snapshotToAPIKey("sk-only", &restored)
		require.True(t, apiKey.User.CheckinBalanceAllowed)
		require.True(t, apiKey.User.CheckinBalanceOnly)
		require.Equal(t, CheckinBalanceModeOnly, apiKey.Group.CheckinBalanceMode)
	})

	t.Run("off mode denies", func(t *testing.T) {
		repo := &checkinWhitelistGroupRepoStub{allowed: true}
		svc := &APIKeyService{groupRepo: repo}
		snapshot := svc.snapshotFromAPIKey(context.Background(), checkinAuthTestAPIKey(CheckinBalanceModeOff))
		require.False(t, snapshot.User.CheckinBalanceAllowed)
		require.False(t, repo.called)
	})
}
