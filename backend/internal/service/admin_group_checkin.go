package service

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

func (s *adminServiceImpl) checkinWhitelistRepo() (GroupCheckinBalanceWhitelistRepository, bool) {
	if s == nil || s.groupRepo == nil {
		return nil, false
	}
	repo, ok := s.groupRepo.(GroupCheckinBalanceWhitelistRepository)
	return repo, ok && repo != nil
}

func (s *adminServiceImpl) validateCheckinBalanceWhitelist(ctx context.Context, userIDs []int64) error {
	repo, ok := s.checkinWhitelistRepo()
	if !ok {
		if len(userIDs) == 0 {
			return nil
		}
		return ErrServiceUnavailable
	}
	return repo.ValidateCheckinBalanceWhitelist(ctx, userIDs)
}

func (s *adminServiceImpl) replaceCheckinBalanceWhitelist(ctx context.Context, groupID int64, userIDs []int64) error {
	repo, ok := s.checkinWhitelistRepo()
	if !ok {
		return ErrServiceUnavailable
	}
	return repo.ReplaceCheckinBalanceWhitelist(ctx, groupID, userIDs)
}

func (s *adminServiceImpl) loadGroupCheckinWhitelists(ctx context.Context, groups []Group) {
	if len(groups) == 0 {
		return
	}
	repo, ok := s.checkinWhitelistRepo()
	if !ok {
		return
	}
	ids := make([]int64, 0, len(groups))
	for i := range groups {
		if groups[i].ID > 0 {
			ids = append(ids, groups[i].ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	whitelists, err := repo.ListCheckinBalanceWhitelistsBatch(ctx, ids)
	if err != nil {
		logger.LegacyPrintf("service.admin", "failed to load group checkin balance whitelists: err=%v", err)
		return
	}
	for i := range groups {
		groups[i].CheckinBalanceWhitelistUserIDs = whitelists[groups[i].ID]
	}
}
