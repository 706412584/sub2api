package service

import (
	"context"
	"math"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
)

var (
	ErrCheckinDisabled       = infraerrors.Forbidden("CHECKIN_DISABLED", "daily check-in is disabled")
	ErrCheckinAlreadyClaimed = infraerrors.Conflict("CHECKIN_ALREADY_CLAIMED", "daily check-in already claimed")
	ErrCheckinNotEligible    = infraerrors.Forbidden("CHECKIN_NOT_ELIGIBLE", "check-in eligibility requirements are not met")
	ErrCheckinRewardDisabled = infraerrors.Forbidden("CHECKIN_REWARD_DISABLED", "daily check-in reward is not configured")
)

const (
	CheckinMaxRewardAmount = 100000.0
)

type UserCheckin struct {
	ID                  int64     `json:"id"`
	UserID              int64     `json:"user_id"`
	CheckinDate         string    `json:"checkin_date"`
	RewardAmount        float64   `json:"reward_amount"`
	BalanceAfter        float64   `json:"balance_after"`
	CheckinBalanceAfter float64   `json:"checkin_balance_after"`
	Source              string    `json:"source"`
	CreatedAt           time.Time `json:"created_at"`
}

type CheckinUserSnapshot struct {
	Balance         float64
	CheckinBalance  float64
	Status          string
	CheckinOverride string
	CreatedAt       time.Time
}

type CheckinBalanceLedgerEntry struct {
	ID            int64     `json:"id"`
	UserID        int64     `json:"user_id"`
	Type          string    `json:"type"`
	Amount        float64   `json:"amount"`
	BalanceAfter  float64   `json:"balance_after"`
	ReferenceType string    `json:"reference_type"`
	ReferenceID   string    `json:"reference_id"`
	Notes         string    `json:"notes"`
	CreatedAt     time.Time `json:"created_at"`
}

type CheckinRecord struct {
	CheckinDate  string  `json:"checkin_date"`
	QuotaAwarded float64 `json:"quota_awarded"`
	RewardAmount float64 `json:"reward_amount"`
}

type CheckinStats struct {
	TotalQuota     float64          `json:"total_quota"`
	TotalCheckins  int64            `json:"total_checkins"`
	CheckinCount   int              `json:"checkin_count"`
	CheckedInToday bool             `json:"checked_in_today"`
	Records        []*CheckinRecord `json:"records"`
}

type CheckinStatus struct {
	Enabled                  bool                      `json:"enabled"`
	RewardMode               string                    `json:"reward_mode"`
	RewardAmount             float64                   `json:"reward_amount"`
	RewardMinAmount          float64                   `json:"reward_min_amount"`
	RewardMaxAmount          float64                   `json:"reward_max_amount"`
	RewardIncrementAmount    float64                   `json:"reward_increment_amount"`
	RewardIncrementMaxAmount float64                   `json:"reward_increment_max_amount"`
	RewardPreviewAmount      *float64                  `json:"reward_preview_amount,omitempty"`
	CheckedIn                bool                      `json:"checked_in"`
	CheckedInToday           bool                      `json:"checked_in_today"`
	CheckinDate              string                    `json:"checkin_date"`
	NextAvailableAt          time.Time                 `json:"next_available_at"`
	NextCheckinAt            time.Time                 `json:"next_checkin_at"`
	LastCheckinAt            *time.Time                `json:"last_checkin_at,omitempty"`
	StreakDays               int                       `json:"streak_days"`
	Eligible                 bool                      `json:"eligible"`
	Eligibility              *CheckinEligibilityResult `json:"eligibility,omitempty"`
	Balance                  *float64                  `json:"balance,omitempty"`
	CheckinBalance           *float64                  `json:"checkin_balance,omitempty"`
	Message                  string                    `json:"message,omitempty"`
	AwardedAmount            *float64                  `json:"awarded_amount,omitempty"`
	NewBalance               *float64                  `json:"new_balance,omitempty"`
	NewCheckinBalance        *float64                  `json:"new_checkin_balance,omitempty"`
	Record                   *UserCheckin              `json:"record,omitempty"`
	Stats                    *CheckinStats             `json:"stats,omitempty"`
}

type CheckinRepository interface {
	GetByUserAndDate(ctx context.Context, userID int64, checkinDate string) (*UserCheckin, error)
	ListByUserAndDateRange(ctx context.Context, userID int64, startDate string, endDate string) ([]*UserCheckin, error)
	CountAndSumByUser(ctx context.Context, userID int64) (int64, float64, error)
	CountCurrentStreak(ctx context.Context, userID int64, startDate string) (int, error)
	Claim(ctx context.Context, userID int64, checkinDate string, rewardAmount float64) (*UserCheckin, error)
	GetUserSnapshot(ctx context.Context, userID int64) (*CheckinUserSnapshot, error)
	GetEligibilityMetrics(ctx context.Context, userID int64) (CheckinEligibilityMetrics, error)
	GetEligibilityMetricsBatch(ctx context.Context, userIDs []int64) (map[int64]CheckinEligibilityMetrics, error)
	ListLedgerPaginated(ctx context.Context, userID int64, page, pageSize int) ([]CheckinBalanceLedgerEntry, int64, error)
	BatchSetCheckinOverride(ctx context.Context, userIDs []int64, override string) (int64, error)
	ResetUserCheckinBalance(ctx context.Context, userID int64) (BalanceChange, error)
}

type checkinBalanceCacheInvalidator interface {
	InvalidateUserBalance(ctx context.Context, userID int64) error
	InvalidateUserCheckinBalance(ctx context.Context, userID int64) error
}

type CheckinService struct {
	repo               CheckinRepository
	settingService     *SettingService
	authInvalidator    APIKeyAuthCacheInvalidator
	billingInvalidator checkinBalanceCacheInvalidator
}

func NewCheckinService(
	repo CheckinRepository,
	settingService *SettingService,
	authInvalidator APIKeyAuthCacheInvalidator,
	billingInvalidator *BillingCacheService,
) *CheckinService {
	var balanceInvalidator checkinBalanceCacheInvalidator
	if billingInvalidator != nil {
		balanceInvalidator = billingInvalidator
	}
	return &CheckinService{
		repo:               repo,
		settingService:     settingService,
		authInvalidator:    authInvalidator,
		billingInvalidator: balanceInvalidator,
	}
}

func (s *CheckinService) Status(ctx context.Context, userID int64, userTZ string, month string) (*CheckinStatus, error) {
	settings, err := s.settingService.GetCheckinSettings(ctx)
	if err != nil {
		return nil, err
	}
	checkinDate, nextAvailableAt := checkinDateWindow(userTZ)
	status := &CheckinStatus{
		Enabled:         settings.Enabled,
		CheckinDate:     checkinDate,
		NextAvailableAt: nextAvailableAt,
		NextCheckinAt:   nextAvailableAt,
	}
	applyCheckinRewardConfig(status, settings)
	if !settings.Enabled {
		return status, nil
	}
	snapshot, eligibility, err := s.resolveEligibility(ctx, userID, settings)
	if err != nil {
		return nil, err
	}
	status.Eligible = eligibility.Eligible
	status.Eligibility = eligibility
	status.Balance = &snapshot.Balance
	status.CheckinBalance = &snapshot.CheckinBalance
	record, err := s.repo.GetByUserAndDate(ctx, userID, checkinDate)
	if err != nil {
		return nil, err
	}
	if record != nil {
		status.CheckedIn = true
		status.CheckedInToday = true
		status.LastCheckinAt = &record.CreatedAt
		status.Record = record
	}
	streakStartDate := checkinDate
	if record == nil {
		streakStartDate = previousCheckinDate(checkinDate)
	}
	streak, err := s.repo.CountCurrentStreak(ctx, userID, streakStartDate)
	if err != nil {
		return nil, err
	}
	status.StreakDays = streak
	todayReward := 0.0
	if record != nil {
		todayReward = record.RewardAmount
	}
	status.RewardPreviewAmount = resolveCheckinRewardPreview(settings, status.StreakDays, record != nil, todayReward)
	stats, err := s.stats(ctx, userID, month, checkinDate, record != nil)
	if err != nil {
		return nil, err
	}
	status.Stats = stats
	return status, nil
}

func (s *CheckinService) Claim(ctx context.Context, userID int64, userTZ string) (*CheckinStatus, error) {
	settings, err := s.settingService.GetCheckinSettings(ctx)
	if err != nil {
		return nil, err
	}
	if !settings.Enabled {
		return nil, ErrCheckinDisabled
	}
	_, eligibility, err := s.resolveEligibility(ctx, userID, settings)
	if err != nil {
		return nil, err
	}
	if !eligibility.Eligible {
		return nil, ErrCheckinNotEligible
	}
	checkinDate, nextAvailableAt := checkinDateWindow(userTZ)
	previousStreak, err := s.repo.CountCurrentStreak(ctx, userID, previousCheckinDate(checkinDate))
	if err != nil {
		return nil, err
	}
	rewardAmount, err := resolveCheckinClaimReward(settings, previousStreak+1)
	if err != nil {
		return nil, err
	}
	if rewardAmount <= 0 {
		return nil, ErrCheckinRewardDisabled
	}
	record, err := s.repo.Claim(ctx, userID, checkinDate, rewardAmount)
	if err != nil {
		return nil, err
	}
	s.invalidateUserBalance(ctx, userID)
	streak, err := s.repo.CountCurrentStreak(ctx, userID, checkinDate)
	if err != nil {
		return nil, err
	}
	awarded := record.RewardAmount
	mainBalance := record.BalanceAfter
	newCheckinBalance := record.CheckinBalanceAfter
	status := &CheckinStatus{
		Enabled:             true,
		CheckedIn:           true,
		CheckedInToday:      true,
		CheckinDate:         checkinDate,
		NextAvailableAt:     nextAvailableAt,
		NextCheckinAt:       nextAvailableAt,
		LastCheckinAt:       &record.CreatedAt,
		StreakDays:          streak,
		Eligible:            true,
		Eligibility:         eligibility,
		Balance:             &mainBalance,
		CheckinBalance:      &newCheckinBalance,
		Message:             "签到成功",
		AwardedAmount:       &awarded,
		NewBalance:          &mainBalance,
		NewCheckinBalance:   &newCheckinBalance,
		RewardPreviewAmount: &awarded,
		Record:              record,
	}
	applyCheckinRewardConfig(status, settings)
	return status, nil
}

func (s *CheckinService) resolveEligibility(ctx context.Context, userID int64, settings *CheckinSettings) (*CheckinUserSnapshot, *CheckinEligibilityResult, error) {
	snapshot, err := s.repo.GetUserSnapshot(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	if snapshot == nil {
		return nil, nil, ErrUserNotFound
	}
	metrics, err := s.repo.GetEligibilityMetrics(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	result := EvaluateCheckinEligibility(CheckinEligibilityInput{
		Mode:                    settings.EligibilityMode,
		Rules:                   settings.EligibilityRules,
		Override:                snapshot.CheckinOverride,
		Active:                  snapshot.Status == StatusActive,
		CreatedAt:               snapshot.CreatedAt,
		Now:                     time.Now(),
		PaidRechargeAmount:      metrics.PaidRechargeAmount,
		EffectiveConsumptionUSD: metrics.EffectiveConsumptionUSD,
	})
	return snapshot, &result, nil
}

func resolveCheckinRewardAmount(amount float64) float64 {
	return roundCheckinCurrencyAmount(amount)
}

func roundCheckinCurrencyAmount(amount float64) float64 {
	if math.IsNaN(amount) || math.IsInf(amount, 0) || amount <= 0 {
		return 0
	}
	if amount > CheckinMaxRewardAmount {
		amount = CheckinMaxRewardAmount
	}
	return math.Round(amount*100) / 100
}

func (s *CheckinService) stats(ctx context.Context, userID int64, month string, currentCheckinDate string, checkedInToday bool) (*CheckinStats, error) {
	if month == "" {
		month = currentCheckinDate[:7]
	}
	startDate, endDate, err := checkinMonthRange(month)
	if err != nil {
		return nil, err
	}
	records, err := s.repo.ListByUserAndDateRange(ctx, userID, startDate, endDate)
	if err != nil {
		return nil, err
	}
	checkinRecords := make([]*CheckinRecord, 0, len(records))
	for _, record := range records {
		checkinRecords = append(checkinRecords, &CheckinRecord{
			CheckinDate:  record.CheckinDate,
			QuotaAwarded: record.RewardAmount,
			RewardAmount: record.RewardAmount,
		})
	}
	totalCheckins, totalReward, err := s.repo.CountAndSumByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &CheckinStats{
		TotalQuota:     totalReward,
		TotalCheckins:  totalCheckins,
		CheckinCount:   len(checkinRecords),
		CheckedInToday: checkedInToday,
		Records:        checkinRecords,
	}, nil
}

func (s *CheckinService) invalidateUserBalance(ctx context.Context, userID int64) {
	if s.authInvalidator != nil {
		s.authInvalidator.InvalidateAuthCacheByUserID(ctx, userID)
	}
	if s.billingInvalidator == nil {
		return
	}
	go func() {
		cacheCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.billingInvalidator.InvalidateUserBalance(cacheCtx, userID)
		_ = s.billingInvalidator.InvalidateUserCheckinBalance(cacheCtx, userID)
	}()
}

func checkinDateWindow(userTZ string) (string, time.Time) {
	now := timezone.NowInUserLocation(userTZ)
	checkinDate := now.Format("2006-01-02")
	next := timezone.StartOfDayInUserLocation(now.AddDate(0, 0, 1), userTZ)
	return checkinDate, next
}

func previousCheckinDate(checkinDate string) string {
	t, err := time.Parse("2006-01-02", checkinDate)
	if err != nil {
		return checkinDate
	}
	return t.AddDate(0, 0, -1).Format("2006-01-02")
}

func checkinMonthRange(month string) (string, string, error) {
	t, err := time.Parse("2006-01", month)
	if err != nil {
		return "", "", infraerrors.BadRequest("INVALID_CHECKIN_MONTH", "invalid check-in month")
	}
	start := t.Format("2006-01-02")
	end := t.AddDate(0, 1, -1).Format("2006-01-02")
	return start, end, nil
}
