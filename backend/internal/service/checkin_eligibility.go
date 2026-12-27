package service

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

const (
	CheckinEligibilityModeAll   = "all"
	CheckinEligibilityModeRules = "rules"

	CheckinOverrideInherit = "inherit"
	CheckinOverrideAllow   = "allow"
	CheckinOverrideDeny    = "deny"

	CheckinBalanceModeOff       = "off"
	CheckinBalanceModeWhitelist = "whitelist"
	CheckinBalanceModeAll       = "all"
	CheckinBalanceModeOnly      = "only"

	CheckinConditionAccountAgeHours         = "account_age_hours"
	CheckinConditionPaidRechargeAmount      = "paid_recharge_amount"
	CheckinConditionEffectiveConsumptionUSD = "effective_consumption_usd"

	checkinEligibilitySourceManualAllow = "manual_allow"
	checkinEligibilitySourceManualDeny  = "manual_deny"
	checkinEligibilitySourceAllUsers    = "all_users"
	checkinEligibilitySourceRule        = "rule"
	checkinEligibilitySourceIneligible  = "ineligible"
	checkinEligibilitySourceDisabled    = "disabled"

	checkinEligibilityMaxGroups         = 20
	checkinEligibilityMaxConditions     = 20
	checkinEligibilityMaxThresholdValue = 1e9
	checkinEligibilityEpsilon           = 1e-9
)

// CheckinEligibilityRuleCondition is one threshold inside a rule group.
// All conditions inside a group are ANDed; rule groups are ORed.
type CheckinEligibilityRuleCondition struct {
	Type  string  `json:"type"`
	Value float64 `json:"value"`
}

type CheckinEligibilityRuleGroup struct {
	ID         string                            `json:"id"`
	Name       string                            `json:"name,omitempty"`
	Enabled    bool                              `json:"enabled"`
	Conditions []CheckinEligibilityRuleCondition `json:"conditions"`
}

type CheckinEligibilityConditionProgress struct {
	Type     string  `json:"type"`
	Current  float64 `json:"current"`
	Required float64 `json:"required"`
	Unit     string  `json:"unit"`
	Met      bool    `json:"met"`
}

type CheckinEligibilityRuleProgress struct {
	ID         string                                `json:"id"`
	Name       string                                `json:"name,omitempty"`
	Matched    bool                                  `json:"matched"`
	Conditions []CheckinEligibilityConditionProgress `json:"conditions"`
}

type CheckinEligibilityResult struct {
	Eligible   bool                             `json:"eligible"`
	Source     string                           `json:"source"`
	Mode       string                           `json:"mode"`
	Override   string                           `json:"override"`
	RuleGroups []CheckinEligibilityRuleProgress `json:"rule_groups,omitempty"`
}

type CheckinEligibilityMetrics struct {
	PaidRechargeAmount      float64
	EffectiveConsumptionUSD float64
}

type CheckinEligibilityInput struct {
	Mode                    string
	Rules                   []CheckinEligibilityRuleGroup
	Override                string
	Active                  bool
	CreatedAt               time.Time
	Now                     time.Time
	PaidRechargeAmount      float64
	EffectiveConsumptionUSD float64
}

// DefaultCheckinEligibilityRules returns the recommended initial auto-unlock rules.
func DefaultCheckinEligibilityRules() []CheckinEligibilityRuleGroup {
	return []CheckinEligibilityRuleGroup{
		{
			ID:      "rule-recharge",
			Enabled: true,
			Conditions: []CheckinEligibilityRuleCondition{
				{Type: CheckinConditionPaidRechargeAmount, Value: 10},
			},
		},
		{
			ID:      "rule-consumption",
			Enabled: true,
			Conditions: []CheckinEligibilityRuleCondition{
				{Type: CheckinConditionEffectiveConsumptionUSD, Value: 10},
				{Type: CheckinConditionAccountAgeHours, Value: 24},
			},
		},
	}
}

func NormalizeCheckinEligibilityMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case CheckinEligibilityModeAll:
		return CheckinEligibilityModeAll
	default:
		return CheckinEligibilityModeRules
	}
}

func ValidateCheckinEligibilityMode(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode != CheckinEligibilityModeAll && mode != CheckinEligibilityModeRules {
		return "", fmt.Errorf("checkin_eligibility_mode must be %q or %q", CheckinEligibilityModeAll, CheckinEligibilityModeRules)
	}
	return mode, nil
}

func NormalizeCheckinOverride(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case CheckinOverrideAllow:
		return CheckinOverrideAllow
	case CheckinOverrideDeny:
		return CheckinOverrideDeny
	default:
		return CheckinOverrideInherit
	}
}

func ValidateCheckinOverride(raw string) (string, error) {
	override := strings.ToLower(strings.TrimSpace(raw))
	switch override {
	case CheckinOverrideInherit, CheckinOverrideAllow, CheckinOverrideDeny:
		return override, nil
	default:
		return "", fmt.Errorf("checkin_override must be inherit, allow or deny")
	}
}

func NormalizeCheckinBalanceMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case CheckinBalanceModeWhitelist:
		return CheckinBalanceModeWhitelist
	case CheckinBalanceModeAll:
		return CheckinBalanceModeAll
	case CheckinBalanceModeOnly:
		return CheckinBalanceModeOnly
	default:
		return CheckinBalanceModeOff
	}
}

func ValidateCheckinBalanceMode(raw string) (string, error) {
	mode := NormalizeCheckinBalanceMode(raw)
	if strings.TrimSpace(raw) == "" {
		return mode, nil
	}
	if strings.ToLower(strings.TrimSpace(raw)) != mode {
		return "", fmt.Errorf("checkin_balance_mode must be off, whitelist, all or only")
	}
	return mode, nil
}

// ValidateCheckinEligibilityRules validates and normalizes a rule-group list.
func ValidateCheckinEligibilityRules(groups []CheckinEligibilityRuleGroup) ([]CheckinEligibilityRuleGroup, error) {
	if len(groups) > checkinEligibilityMaxGroups {
		return nil, fmt.Errorf("too many checkin eligibility rule groups (max %d)", checkinEligibilityMaxGroups)
	}
	out := make([]CheckinEligibilityRuleGroup, 0, len(groups))
	seenIDs := make(map[string]int, len(groups))
	for i, rawGroup := range groups {
		group := CheckinEligibilityRuleGroup{
			ID:         strings.TrimSpace(rawGroup.ID),
			Name:       strings.TrimSpace(rawGroup.Name),
			Enabled:    rawGroup.Enabled,
			Conditions: make([]CheckinEligibilityRuleCondition, 0, len(rawGroup.Conditions)),
		}
		if len([]rune(group.Name)) > 100 {
			return nil, fmt.Errorf("rule group name is too long (max 100 characters)")
		}
		if len(rawGroup.Conditions) > checkinEligibilityMaxConditions {
			return nil, fmt.Errorf("too many conditions in rule group %q (max %d)", group.ID, checkinEligibilityMaxConditions)
		}
		if len(rawGroup.Conditions) == 0 {
			if !group.Enabled {
				// A disabled empty draft group is dropped instead of blocking save.
				continue
			}
			return nil, fmt.Errorf("rule group %q requires at least one condition", group.ID)
		}
		seenTypes := make(map[string]struct{}, len(rawGroup.Conditions))
		for _, rawCondition := range rawGroup.Conditions {
			conditionType := strings.ToLower(strings.TrimSpace(rawCondition.Type))
			switch conditionType {
			case CheckinConditionAccountAgeHours, CheckinConditionPaidRechargeAmount, CheckinConditionEffectiveConsumptionUSD:
			default:
				return nil, fmt.Errorf("unsupported checkin eligibility condition type %q", rawCondition.Type)
			}
			if _, dup := seenTypes[conditionType]; dup {
				return nil, fmt.Errorf("duplicate condition type %q in rule group %q", conditionType, group.ID)
			}
			seenTypes[conditionType] = struct{}{}
			value := rawCondition.Value
			if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > checkinEligibilityMaxThresholdValue {
				return nil, fmt.Errorf("condition %q value must be a finite number between 0 and %.0f", conditionType, float64(checkinEligibilityMaxThresholdValue))
			}
			group.Conditions = append(group.Conditions, CheckinEligibilityRuleCondition{
				Type:  conditionType,
				Value: math.Round(value*1e4) / 1e4,
			})
		}
		if group.ID == "" {
			group.ID = fmt.Sprintf("rule-%d", i+1)
		}
		if count := seenIDs[group.ID]; count > 0 {
			seenIDs[group.ID] = count + 1
			group.ID = fmt.Sprintf("%s-%d", group.ID, count+1)
		} else {
			seenIDs[group.ID] = 1
		}
		out = append(out, group)
	}
	return out, nil
}

func ParseCheckinEligibilityRules(raw string) ([]CheckinEligibilityRuleGroup, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []CheckinEligibilityRuleGroup{}, nil
	}
	var groups []CheckinEligibilityRuleGroup
	if err := json.Unmarshal([]byte(raw), &groups); err != nil {
		return nil, fmt.Errorf("invalid checkin_eligibility_rules JSON: %w", err)
	}
	return ValidateCheckinEligibilityRules(groups)
}

func MarshalCheckinEligibilityRules(groups []CheckinEligibilityRuleGroup) (string, error) {
	normalized, err := ValidateCheckinEligibilityRules(groups)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// EvaluateCheckinEligibility resolves manual overrides, global mode and rule groups.
// Priority: disabled account > manual deny > manual allow > mode all > rule groups.
func EvaluateCheckinEligibility(input CheckinEligibilityInput) CheckinEligibilityResult {
	mode := NormalizeCheckinEligibilityMode(input.Mode)
	override := NormalizeCheckinOverride(input.Override)
	result := CheckinEligibilityResult{
		Mode:     mode,
		Override: override,
	}
	if input.Now.IsZero() {
		input.Now = time.Now()
	}
	ageHours := 0.0
	if !input.CreatedAt.IsZero() {
		if hours := input.Now.Sub(input.CreatedAt).Hours(); hours > 0 {
			ageHours = hours
		}
	}
	ruleProgress, matched := buildCheckinRuleProgress(input.Rules, ageHours, input.PaidRechargeAmount, input.EffectiveConsumptionUSD)
	if mode == CheckinEligibilityModeRules {
		result.RuleGroups = ruleProgress
	}

	if !input.Active {
		result.Source = checkinEligibilitySourceDisabled
		return result
	}
	switch override {
	case CheckinOverrideDeny:
		result.Source = checkinEligibilitySourceManualDeny
		return result
	case CheckinOverrideAllow:
		result.Eligible = true
		result.Source = checkinEligibilitySourceManualAllow
		return result
	}
	if mode == CheckinEligibilityModeAll {
		result.Eligible = true
		result.Source = checkinEligibilitySourceAllUsers
		return result
	}
	if matched {
		result.Eligible = true
		result.Source = checkinEligibilitySourceRule
		return result
	}
	result.Source = checkinEligibilitySourceIneligible
	return result
}

func buildCheckinRuleProgress(rules []CheckinEligibilityRuleGroup, ageHours, paidRecharge, consumption float64) ([]CheckinEligibilityRuleProgress, bool) {
	progress := make([]CheckinEligibilityRuleProgress, 0, len(rules))
	anyMatched := false
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		item := CheckinEligibilityRuleProgress{
			ID:         rule.ID,
			Name:       rule.Name,
			Matched:    len(rule.Conditions) > 0,
			Conditions: make([]CheckinEligibilityConditionProgress, 0, len(rule.Conditions)),
		}
		for _, condition := range rule.Conditions {
			current := 0.0
			unit := "usd"
			switch condition.Type {
			case CheckinConditionAccountAgeHours:
				current = ageHours
				unit = "hours"
			case CheckinConditionPaidRechargeAmount:
				current = paidRecharge
			case CheckinConditionEffectiveConsumptionUSD:
				current = consumption
			default:
				item.Matched = false
				continue
			}
			met := current+checkinEligibilityEpsilon >= condition.Value
			if !met {
				item.Matched = false
			}
			item.Conditions = append(item.Conditions, CheckinEligibilityConditionProgress{
				Type:     condition.Type,
				Current:  math.Round(current*100) / 100,
				Required: condition.Value,
				Unit:     unit,
				Met:      met,
			})
		}
		if item.Matched {
			anyMatched = true
		}
		progress = append(progress, item)
	}
	return progress, anyMatched
}
