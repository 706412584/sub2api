package admin

import (
	"context"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

type KiroOAuthHandler struct {
	adminService               service.AdminService
	kiroBuilderIDDeviceService *service.KiroBuilderIDDeviceFlowService
	accountTestService         *service.AccountTestService
	kiroGatewayService         *service.KiroGatewayService
}

func NewKiroOAuthHandler(adminService service.AdminService, kiroBuilderIDDeviceService *service.KiroBuilderIDDeviceFlowService, accountTestService *service.AccountTestService, kiroGatewayService *service.KiroGatewayService) *KiroOAuthHandler {
	return &KiroOAuthHandler{
		adminService:               adminService,
		kiroBuilderIDDeviceService: kiroBuilderIDDeviceService,
		accountTestService:         accountTestService,
		kiroGatewayService:         kiroGatewayService,
	}
}

type KiroOAuthCreateRequest struct {
	Name                    string   `json:"name"`
	Notes                   *string  `json:"notes"`
	Data                    any      `json:"data"`
	ProxyID                 *int64   `json:"proxy_id"`
	Concurrency             *int     `json:"concurrency"`
	Priority                *int     `json:"priority"`
	RateMultiplier          *float64 `json:"rate_multiplier"`
	LoadFactor              *int     `json:"load_factor"`
	TurnLimitEnabled        *bool    `json:"turn_limit_enabled"`
	TurnLimitMaxTurns       *int     `json:"turn_limit_max_turns"`
	GroupIDs                []int64  `json:"group_ids"`
	ExpiresAt               *int64   `json:"expires_at"`
	AutoPauseOnExpired      *bool    `json:"auto_pause_on_expired"`
	SkipDefaultGroupBind    *bool    `json:"skip_default_group_bind"`
	ConfirmMixedChannelRisk *bool    `json:"confirm_mixed_channel_risk"`
}

type KiroAPIKeyCreateRequest struct {
	Name                    string   `json:"name" binding:"required"`
	Notes                   *string  `json:"notes"`
	KiroAPIKey              string   `json:"kiro_api_key" binding:"required"`
	Endpoint                string   `json:"endpoint"`
	AuthRegion              string   `json:"auth_region"`
	APIRegion               string   `json:"api_region"`
	ProxyID                 *int64   `json:"proxy_id"`
	Concurrency             *int     `json:"concurrency"`
	Priority                *int     `json:"priority"`
	RateMultiplier          *float64 `json:"rate_multiplier"`
	LoadFactor              *int     `json:"load_factor"`
	TurnLimitEnabled        *bool    `json:"turn_limit_enabled"`
	TurnLimitMaxTurns       *int     `json:"turn_limit_max_turns"`
	GroupIDs                []int64  `json:"group_ids"`
	SkipDefaultGroupBind    *bool    `json:"skip_default_group_bind"`
	ConfirmMixedChannelRisk *bool    `json:"confirm_mixed_channel_risk"`
}

type KiroOAuthCreateFromSessionRequest struct {
	SessionID               string   `json:"session_id" binding:"required"`
	Name                    string   `json:"name"`
	Notes                   *string  `json:"notes"`
	ProxyID                 *int64   `json:"proxy_id"`
	Concurrency             *int     `json:"concurrency"`
	Priority                *int     `json:"priority"`
	RateMultiplier          *float64 `json:"rate_multiplier"`
	LoadFactor              *int     `json:"load_factor"`
	TurnLimitEnabled        *bool    `json:"turn_limit_enabled"`
	TurnLimitMaxTurns       *int     `json:"turn_limit_max_turns"`
	GroupIDs                []int64  `json:"group_ids"`
	ExpiresAt               *int64   `json:"expires_at"`
	AutoPauseOnExpired      *bool    `json:"auto_pause_on_expired"`
	SkipDefaultGroupBind    *bool    `json:"skip_default_group_bind"`
	ConfirmMixedChannelRisk *bool    `json:"confirm_mixed_channel_risk"`
}

type KiroBuilderIDStartRequest struct {
	Region string `json:"region"`
}

type KiroBuilderIDPollRequest struct {
	SessionID string `json:"session_id" binding:"required"`
}

type KiroOAuthNormalizeRequest struct {
	Data any `json:"data" binding:"required"`
}

type KiroOAuthNormalizeResponse struct {
	Name        string         `json:"name"`
	Credentials map[string]any `json:"credentials"`
	Extra       map[string]any `json:"extra"`
}

// NormalizeCredentials converts a Kiro browser-login/export payload into account credentials.
// POST /api/v1/admin/kiro/oauth/normalize
func (h *KiroOAuthHandler) NormalizeCredentials(c *gin.Context) {
	var req KiroOAuthNormalizeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}

	accounts, err := parseKiroImportData(req.Data)
	if err != nil {
		response.BadRequest(c, "Failed to parse Kiro login data: "+err.Error())
		return
	}
	if len(accounts) == 0 {
		response.BadRequest(c, "No valid Kiro login data found")
		return
	}
	if len(accounts) > 1 {
		response.BadRequest(c, "Expected a single Kiro account payload")
		return
	}

	name, credentials, extra := buildKiroOAuthAccountPayload(accounts[0], "")
	redactedCredentials, _ := dto.RedactCredentials(credentials)
	response.Success(c, KiroOAuthNormalizeResponse{Name: name, Credentials: redactedCredentials, Extra: extra})
}

// StartBuilderIDDeviceFlow starts AWS OIDC Builder ID device authorization flow.
// POST /api/v1/admin/kiro/oauth/builder-id/start
func (h *KiroOAuthHandler) StartBuilderIDDeviceFlow(c *gin.Context) {
	var req KiroBuilderIDStartRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		req = KiroBuilderIDStartRequest{}
	}
	result, err := h.kiroBuilderIDDeviceService.Start(c.Request.Context(), req.Region)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

// PollBuilderIDDeviceFlow polls Builder ID device flow once.
// POST /api/v1/admin/kiro/oauth/builder-id/poll
func (h *KiroOAuthHandler) PollBuilderIDDeviceFlow(c *gin.Context) {
	var req KiroBuilderIDPollRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	result, err := h.kiroBuilderIDDeviceService.Poll(c.Request.Context(), req.SessionID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

func (h *KiroOAuthHandler) CreateAPIKeyAccount(c *gin.Context) {
	var req KiroAPIKeyCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	endpoint := strings.ToLower(strings.TrimSpace(req.Endpoint))
	if endpoint == "" {
		endpoint = "cli"
	}
	authRegion := strings.TrimSpace(req.AuthRegion)
	if authRegion == "" {
		authRegion = "us-east-1"
	}
	apiRegion := strings.TrimSpace(req.APIRegion)
	if apiRegion == "" {
		apiRegion = authRegion
	}
	credentials := map[string]any{
		"kiro_api_key": strings.TrimSpace(req.KiroAPIKey),
		"auth_method":  "api_key",
		"endpoint":     endpoint,
		"auth_region":  authRegion,
		"api_region":   apiRegion,
		"region":       apiRegion,
	}
	if err := service.ValidateKiroAccountCredentials(service.PlatformKiro, service.AccountTypeAPIKey, credentials); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	concurrency := 3
	if req.Concurrency != nil {
		concurrency = *req.Concurrency
	}
	if h.accountTestService == nil {
		response.InternalError(c, "Account test service is not configured")
		return
	}
	// Model sync is best-effort: a regional/config mismatch must not block account
	// creation. If it fails, the account is still created and models can be synced
	// later from the account detail page.
	if models, modelErr := h.accountTestService.FetchUpstreamSupportedModels(c.Request.Context(), &service.Account{
		Platform:    service.PlatformKiro,
		Type:        service.AccountTypeAPIKey,
		Credentials: credentials,
		ProxyID:     req.ProxyID,
		Concurrency: concurrency,
	}); modelErr == nil && len(models) > 0 {
		modelMapping := make(map[string]any, len(models))
		for _, model := range models {
			modelMapping[model] = model
		}
		credentials["model_mapping"] = modelMapping
	}
	extra := map[string]any{}
	tempAccount := &service.Account{
		Platform:    service.PlatformKiro,
		Type:        service.AccountTypeAPIKey,
		Credentials: credentials,
		ProxyID:     req.ProxyID,
		Concurrency: concurrency,
	}
	if h.kiroGatewayService != nil {
		if limits, usageErr := h.kiroGatewayService.FetchUsageLimits(c.Request.Context(), tempAccount); usageErr == nil {
			extra = service.SnapshotUsageToAccountExtra(extra, limits)
		}
	}
	priority := 50
	if req.Priority != nil {
		priority = *req.Priority
	}
	input := &service.CreateAccountInput{
		Name:                  strings.TrimSpace(req.Name),
		Notes:                 req.Notes,
		Platform:              service.PlatformKiro,
		Type:                  service.AccountTypeAPIKey,
		Credentials:           credentials,
		Extra:                 extra,
		ProxyID:               req.ProxyID,
		Concurrency:           concurrency,
		Priority:              priority,
		RateMultiplier:        req.RateMultiplier,
		LoadFactor:            req.LoadFactor,
		TurnLimitEnabled:      req.TurnLimitEnabled,
		TurnLimitMaxTurns:     req.TurnLimitMaxTurns,
		GroupIDs:              req.GroupIDs,
		SkipMixedChannelCheck: req.ConfirmMixedChannelRisk != nil && *req.ConfirmMixedChannelRisk,
	}
	if req.SkipDefaultGroupBind != nil {
		input.SkipDefaultGroupBind = *req.SkipDefaultGroupBind
	}
	account, err := h.adminService.CreateAccount(c.Request.Context(), input)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, dto.AccountFromService(account))
}

// CreateAccount creates one Kiro OAuth account from a browser-login/export payload.
// POST /api/v1/admin/kiro/oauth/create-account
func (h *KiroOAuthHandler) CreateAccount(c *gin.Context) {
	var req KiroOAuthCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	if req.Data == nil {
		response.BadRequest(c, "data field is required")
		return
	}

	accounts, err := parseKiroImportData(req.Data)
	if err != nil {
		response.BadRequest(c, "Failed to parse Kiro login data: "+err.Error())
		return
	}
	if len(accounts) == 0 {
		response.BadRequest(c, "No valid Kiro login data found")
		return
	}
	if len(accounts) > 1 {
		response.BadRequest(c, "Expected a single Kiro account payload; use Kiro import for batch data")
		return
	}

	account, err := h.createKiroOAuthAccount(c.Request.Context(), req, accounts[0])
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, dto.AccountFromService(account))
}

// CreateAccountFromBuilderIDDeviceFlow creates a Kiro OAuth account from a completed Builder ID device flow session.
// POST /api/v1/admin/kiro/oauth/builder-id/create-account
func (h *KiroOAuthHandler) CreateAccountFromBuilderIDDeviceFlow(c *gin.Context) {
	var req KiroOAuthCreateFromSessionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	credentials, err := h.kiroBuilderIDDeviceService.Credentials(req.SessionID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	accountData := kiroAccountData{
		AuthMethod:   "idc",
		Provider:     "BuilderId",
		Region:       credentials.Region,
		AccessToken:  credentials.AccessToken,
		RefreshToken: credentials.RefreshToken,
		ClientID:     credentials.ClientID,
		ClientSecret: credentials.ClientSecret,
		ProfileArn:   credentials.ProfileArn,
		ExpiresAt:    credentials.ExpiresAt,
		Scopes:       append([]string(nil), credentials.Scopes...),
		StartURL:     "https://view.awsapps.com/start",
	}
	account, err := h.createKiroOAuthAccount(c.Request.Context(), KiroOAuthCreateRequest{
		Name:                    req.Name,
		Notes:                   req.Notes,
		ProxyID:                 req.ProxyID,
		Concurrency:             req.Concurrency,
		Priority:                req.Priority,
		RateMultiplier:          req.RateMultiplier,
		LoadFactor:              req.LoadFactor,
		TurnLimitEnabled:        req.TurnLimitEnabled,
		TurnLimitMaxTurns:       req.TurnLimitMaxTurns,
		GroupIDs:                req.GroupIDs,
		ExpiresAt:               req.ExpiresAt,
		AutoPauseOnExpired:      req.AutoPauseOnExpired,
		SkipDefaultGroupBind:    req.SkipDefaultGroupBind,
		ConfirmMixedChannelRisk: req.ConfirmMixedChannelRisk,
	}, accountData)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, dto.AccountFromService(account))
}

func (h *KiroOAuthHandler) createKiroOAuthAccount(ctx context.Context, req KiroOAuthCreateRequest, account kiroAccountData) (*service.Account, error) {
	name, credentials, extra := buildKiroOAuthAccountPayload(account, req.Name)
	if req.Notes != nil && strings.TrimSpace(*req.Notes) != "" {
		extra["notes"] = strings.TrimSpace(*req.Notes)
	}

	concurrency := 3
	if req.Concurrency != nil {
		concurrency = *req.Concurrency
	}
	if h.accountTestService != nil && strings.TrimSpace(account.AccessToken) != "" {
		if models, modelErr := h.accountTestService.FetchUpstreamSupportedModels(ctx, &service.Account{
			Platform: service.PlatformKiro, Type: service.AccountTypeOAuth, Credentials: credentials,
			ProxyID: req.ProxyID, Concurrency: concurrency,
		}); modelErr == nil {
			modelMapping := make(map[string]any, len(models))
			for _, model := range models {
				modelMapping[model] = model
			}
			credentials["model_mapping"] = modelMapping
		}
	}
	if h.kiroGatewayService != nil && strings.TrimSpace(account.AccessToken) != "" {
		if limits, usageErr := h.kiroGatewayService.FetchUsageLimits(ctx, &service.Account{
			Platform: service.PlatformKiro, Type: service.AccountTypeOAuth, Credentials: credentials,
			ProxyID: req.ProxyID, Concurrency: concurrency,
		}); usageErr == nil {
			extra = service.SnapshotUsageToAccountExtra(extra, limits)
		}
	}
	priority := 50
	if req.Priority != nil {
		priority = *req.Priority
	}
	input := &service.CreateAccountInput{
		Name:                  name,
		Notes:                 req.Notes,
		Platform:              service.PlatformKiro,
		Type:                  service.AccountTypeOAuth,
		Credentials:           credentials,
		Extra:                 extra,
		ProxyID:               req.ProxyID,
		Concurrency:           concurrency,
		Priority:              priority,
		RateMultiplier:        req.RateMultiplier,
		LoadFactor:            req.LoadFactor,
		TurnLimitEnabled:      req.TurnLimitEnabled,
		TurnLimitMaxTurns:     req.TurnLimitMaxTurns,
		GroupIDs:              req.GroupIDs,
		ExpiresAt:             req.ExpiresAt,
		AutoPauseOnExpired:    req.AutoPauseOnExpired,
		SkipMixedChannelCheck: req.ConfirmMixedChannelRisk != nil && *req.ConfirmMixedChannelRisk,
	}
	if req.SkipDefaultGroupBind != nil {
		input.SkipDefaultGroupBind = *req.SkipDefaultGroupBind
	}
	return h.adminService.CreateAccount(ctx, input)
}

func buildKiroOAuthAccountPayload(account kiroAccountData, requestedName string) (string, map[string]any, map[string]any) {
	credentials := map[string]any{}
	putString := func(key, value string) {
		if strings.TrimSpace(value) != "" {
			credentials[key] = strings.TrimSpace(value)
		}
	}
	putString("refresh_token", account.RefreshToken)
	putString("access_token", account.AccessToken)
	putString("client_id", account.ClientID)
	putString("client_secret", account.ClientSecret)
	putString("auth_method", account.AuthMethod)
	putString("provider", account.Provider)
	putString("region", account.Region)
	putString("profile_arn", account.ProfileArn)
	putString("token_endpoint", account.TokenEndpoint)
	putString("issuer_url", account.IssuerURL)
	putString("start_url", account.StartURL)
	putString("machine_id", account.MachineID)
	putString("endpoint", account.Endpoint)
	putString("auth_region", account.AuthRegion)
	putString("api_region", account.APIRegion)
	if len(account.Scopes) > 0 {
		credentials["scopes"] = account.Scopes
		credentials["scope"] = strings.Join(account.Scopes, " ")
	}
	if account.ExpiresAt > 0 {
		credentials["expires_at"] = account.ExpiresAt
	}
	if account.ExternalIDP != nil {
		credentials["external_idp"] = account.ExternalIDP
	}

	extra := map[string]any{"kiro_import_format": "browser-login"}
	if strings.TrimSpace(account.Email) != "" {
		extra["email"] = strings.TrimSpace(account.Email)
	}
	if account.SubscriptionType != "" || account.SubscriptionTitle != "" || account.SubscriptionRawType != "" {
		extra["kiro_subscription"] = map[string]any{
			"type":               account.SubscriptionType,
			"title":              account.SubscriptionTitle,
			"raw_type":           account.SubscriptionRawType,
			"days_remaining":     account.SubscriptionDaysRemaining,
			"expires_at":         account.SubscriptionExpiresAt,
			"overage_capability": account.SubscriptionOverageCapability,
		}
	}
	if account.UsageLimit > 0 || account.UsageCurrent > 0 || account.UsageOverageCap > 0 {
		extra["kiro_usage"] = map[string]any{
			"current":         account.UsageCurrent,
			"limit":           account.UsageLimit,
			"percent_used":    account.UsagePercentUsed,
			"base_limit":      account.UsageBaseLimit,
			"next_reset_date": account.UsageNextResetDate,
			"overage_enabled": account.UsageOverageEnabled,
			"overage_cap":     account.UsageOverageCap,
			"overage_rate":    account.UsageOverageRate,
		}
	}

	name := strings.TrimSpace(requestedName)
	if name == "" {
		name = inferKiroOAuthAccountName(account)
	}
	return name, credentials, extra
}

func inferKiroOAuthAccountName(account kiroAccountData) string {
	if strings.TrimSpace(account.Name) != "" {
		return strings.TrimSpace(account.Name)
	}
	if strings.TrimSpace(account.Email) != "" {
		return strings.TrimSpace(account.Email)
	}
	if strings.TrimSpace(account.ProfileArn) != "" {
		parts := strings.Split(account.ProfileArn, "/")
		if len(parts) > 0 && strings.TrimSpace(parts[len(parts)-1]) != "" {
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	if strings.TrimSpace(account.ClientID) != "" {
		clientID := strings.TrimSpace(account.ClientID)
		if len(clientID) > 8 {
			clientID = clientID[:8]
		}
		return fmt.Sprintf("kiro-%s", clientID)
	}
	return "kiro-account"
}
