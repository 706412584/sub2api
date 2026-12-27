package admin

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func setupCheckinUserRouter(stub *stubAdminService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	h := NewUserHandler(stub, nil, nil, nil, nil, nil, nil)
	r := gin.New()
	r.POST("/api/v1/admin/users/batch-checkin-override", h.BatchSetCheckinOverride)
	r.POST("/api/v1/admin/users/:id/checkin-balance/reset", h.ResetCheckinBalance)
	return r
}

func TestBatchSetCheckinOverride_ForwardsSelectedUsers(t *testing.T) {
	stub := newStubAdminService()
	router := setupCheckinUserRouter(stub)
	body := `{"user_ids":[3,7],"override":"allow"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users/batch-checkin-override", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var response struct {
		Code int `json:"code"`
		Data struct {
			Affected int `json:"affected"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
	require.Equal(t, 0, response.Code)
	require.Equal(t, 2, response.Data.Affected)
	require.Equal(t, []int64{3, 7}, stub.checkinOverrideUserIDs)
	require.Equal(t, "allow", stub.checkinOverrideValue)
	require.Equal(t, 1, stub.checkinOverrideCalls)
}

func TestBatchSetCheckinOverride_RejectsEmptySelection(t *testing.T) {
	stub := newStubAdminService()
	router := setupCheckinUserRouter(stub)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users/batch-checkin-override", bytes.NewBufferString(`{"user_ids":[],"override":"allow"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Zero(t, stub.checkinOverrideCalls)
}

func TestBatchSetCheckinOverride_AllUsesLightweightUserIDLister(t *testing.T) {
	stub := newStubAdminService()
	stub.users = []service.User{{ID: 11}, {ID: 12}, {ID: 13}}
	router := setupCheckinUserRouter(stub)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users/batch-checkin-override", bytes.NewBufferString(`{"all":true,"override":"deny"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, []int64{11, 12, 13}, stub.checkinOverrideUserIDs)
	require.Equal(t, "deny", stub.checkinOverrideValue)
	require.Zero(t, stub.lastListUsers.calls, "all=true should not call ListUsers when lightweight lister is available")
}

func TestResetCheckinBalance_CallsService(t *testing.T) {
	stub := newStubAdminService()
	stub.users = []service.User{{ID: 7, Email: "u@example.com"}}
	router := setupCheckinUserRouter(stub)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users/7/checkin-balance/reset", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, int64(7), stub.resetCheckinBalanceUserID)
}
