package service

import (
	"context"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var ErrInvalidCheckinWhitelistUser = infraerrors.BadRequest(
	"INVALID_CHECKIN_WHITELIST_USER",
	"one or more whitelist users do not exist",
)

// GroupCheckinBalanceWhitelistRepository is implemented by the production group repository.
// It is kept separate from GroupRepository so unrelated test doubles do not need to implement it.
type GroupCheckinBalanceWhitelistRepository interface {
	IsCheckinBalanceWhitelisted(ctx context.Context, groupID, userID int64) (bool, error)
	ListCheckinBalanceWhitelist(ctx context.Context, groupID int64) ([]int64, error)
	ListCheckinBalanceWhitelistsBatch(ctx context.Context, groupIDs []int64) (map[int64][]int64, error)
	ValidateCheckinBalanceWhitelist(ctx context.Context, userIDs []int64) error
	ReplaceCheckinBalanceWhitelist(ctx context.Context, groupID int64, userIDs []int64) error
}
