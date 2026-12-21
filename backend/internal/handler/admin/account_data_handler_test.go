package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type dataResponse struct {
	Code int         `json:"code"`
	Data dataPayload `json:"data"`
}

type dataPayload struct {
	Type           string        `json:"type"`
	Version        int           `json:"version"`
	Proxies        []dataProxy   `json:"proxies"`
	Accounts       []dataAccount `json:"accounts"`
	SkippedShadows int           `json:"skipped_shadows"`
}

type dataProxy struct {
	ProxyKey string `json:"proxy_key"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	Status   string `json:"status"`
}

type dataAccount struct {
	Name        string         `json:"name"`
	Platform    string         `json:"platform"`
	Type        string         `json:"type"`
	Credentials map[string]any `json:"credentials"`
	Extra       map[string]any `json:"extra"`
	ProxyKey    *string        `json:"proxy_key"`
	Concurrency int            `json:"concurrency"`
	Priority    int            `json:"priority"`
}

func setupAccountDataRouter() (*gin.Engine, *stubAdminService) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	adminSvc := newStubAdminService()

	h := NewAccountHandler(
		adminSvc,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)

	router.GET("/api/v1/admin/accounts/data", h.ExportData)
	router.POST("/api/v1/admin/accounts/data", h.ImportData)
	return router, adminSvc
}

func TestExportDataIncludesSecrets(t *testing.T) {
	router, adminSvc := setupAccountDataRouter()

	proxyID := int64(11)
	adminSvc.proxies = []service.Proxy{
		{
			ID:       proxyID,
			Name:     "proxy",
			Protocol: "http",
			Host:     "127.0.0.1",
			Port:     8080,
			Username: "user",
			Password: "pass",
			Status:   service.StatusActive,
		},
		{
			ID:       12,
			Name:     "orphan",
			Protocol: "https",
			Host:     "10.0.0.1",
			Port:     443,
			Username: "o",
			Password: "p",
			Status:   service.StatusActive,
		},
	}
	adminSvc.accounts = []service.Account{
		{
			ID:          21,
			Name:        "account",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeOAuth,
			Credentials: map[string]any{"token": "secret"},
			Extra:       map[string]any{"note": "x"},
			ProxyID:     &proxyID,
			Concurrency: 3,
			Priority:    50,
			Status:      service.StatusDisabled,
		},
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/accounts/data", nil)
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var resp dataResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, 0, resp.Code)
	require.Empty(t, resp.Data.Type)
	require.Equal(t, 0, resp.Data.Version)
	require.Empty(t, resp.Data.Proxies)
	require.Len(t, resp.Data.Accounts, 1)
	require.Equal(t, "secret", resp.Data.Accounts[0].Credentials["token"])
}

func TestExportDataWithoutProxies(t *testing.T) {
	router, adminSvc := setupAccountDataRouter()

	proxyID := int64(11)
	adminSvc.proxies = []service.Proxy{
		{
			ID:       proxyID,
			Name:     "proxy",
			Protocol: "http",
			Host:     "127.0.0.1",
			Port:     8080,
			Username: "user",
			Password: "pass",
			Status:   service.StatusActive,
		},
	}
	adminSvc.accounts = []service.Account{
		{
			ID:          21,
			Name:        "account",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeOAuth,
			Credentials: map[string]any{"token": "secret"},
			ProxyID:     &proxyID,
			Concurrency: 3,
			Priority:    50,
			Status:      service.StatusDisabled,
		},
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/accounts/data?include_proxies=false", nil)
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var resp dataResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, 0, resp.Code)
	require.Len(t, resp.Data.Proxies, 0)
	require.Len(t, resp.Data.Accounts, 1)
	require.Nil(t, resp.Data.Accounts[0].ProxyKey)
}

// TestExportDataExcludesSparkShadow 验证外审第5轮 P1/P2:导出时排除 spark 影子账号
// (影子无凭据、导入侧强制 credentials 非空,混入会产出无法还原的坏备份),并透出跳过计数。
func TestExportDataExcludesSparkShadow(t *testing.T) {
	router, adminSvc := setupAccountDataRouter()

	parentID := int64(21)
	adminSvc.accounts = []service.Account{
		{
			ID:          parentID,
			Name:        "mother",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeOAuth,
			Credentials: map[string]any{"token": "secret"},
			Status:      service.StatusActive,
		},
		{
			ID:              22,
			Name:            "mother (Spark)",
			Platform:        service.PlatformOpenAI,
			Type:            service.AccountTypeOAuth,
			Credentials:     map[string]any{}, // 影子恒空凭据
			ParentAccountID: &parentID,        // 影子标记
			QuotaDimension:  service.QuotaDimensionSpark,
			Status:          service.StatusActive,
		},
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/accounts/data?include_proxies=false", nil)
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var resp dataResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, 0, resp.Code)
	require.Len(t, resp.Data.Accounts, 1, "影子应被排除,仅导出母账号")
	require.Equal(t, "mother", resp.Data.Accounts[0].Name)
	require.Equal(t, 1, resp.Data.SkippedShadows, "跳过的影子数量应透出")
}

func TestExportDataPassesAccountFiltersAndSort(t *testing.T) {
	router, adminSvc := setupAccountDataRouter()
	adminSvc.accounts = []service.Account{
		{ID: 1, Name: "acc-1", Status: service.StatusActive},
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/admin/accounts/data?platform=openai&type=oauth&status=active&group=12&privacy_mode=blocked&search=keyword&sort_by=priority&sort_order=desc",
		nil,
	)
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	require.Equal(t, 1, adminSvc.lastListAccounts.calls)
	require.Equal(t, "openai", adminSvc.lastListAccounts.platform)
	require.Equal(t, "oauth", adminSvc.lastListAccounts.accountType)
	require.Equal(t, "active", adminSvc.lastListAccounts.status)
	require.Equal(t, int64(12), adminSvc.lastListAccounts.groupID)
	require.Equal(t, "blocked", adminSvc.lastListAccounts.privacyMode)
	require.Equal(t, "keyword", adminSvc.lastListAccounts.search)
	require.Equal(t, "priority", adminSvc.lastListAccounts.sortBy)
	require.Equal(t, "desc", adminSvc.lastListAccounts.sortOrder)
}

func TestExportDataSelectedIDsOverrideFilters(t *testing.T) {
	router, adminSvc := setupAccountDataRouter()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/admin/accounts/data?ids=1,2&platform=openai&search=keyword&sort_by=priority&sort_order=desc",
		nil,
	)
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var resp dataResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, 0, resp.Code)
	require.Len(t, resp.Data.Accounts, 2)
	require.Equal(t, 0, adminSvc.lastListAccounts.calls)
}

func TestImportIgnoresProxyAndUsesPersonalGroup(t *testing.T) {
	router, adminSvc := setupAccountDataRouter()

	adminSvc.proxies = []service.Proxy{
		{
			ID:       1,
			Name:     "proxy",
			Protocol: "socks5",
			Host:     "1.2.3.4",
			Port:     1080,
			Username: "u",
			Password: "p",
			Status:   service.StatusActive,
		},
	}

	dataPayload := map[string]any{
		"data": map[string]any{
			"type":    dataType,
			"version": dataVersion,
			"proxies": []map[string]any{
				{
					"proxy_key": "socks5|1.2.3.4|1080|u|p",
					"name":      "proxy",
					"protocol":  "socks5",
					"host":      "1.2.3.4",
					"port":      1080,
					"username":  "u",
					"password":  "p",
					"status":    "active",
				},
			},
			"accounts": []map[string]any{
				{
					"name":        "acc",
					"platform":    service.PlatformOpenAI,
					"type":        service.AccountTypeOAuth,
					"credentials": map[string]any{"token": "x"},
					"proxy_key":   "socks5|1.2.3.4|1080|u|p",
					"concurrency": 3,
					"priority":    50,
				},
			},
		},
		"skip_default_group_bind": true,
	}

	body, _ := json.Marshal(dataPayload)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/accounts/data", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	require.Len(t, adminSvc.createdProxies, 0)
	require.Len(t, adminSvc.createdAccounts, 1)
	require.False(t, adminSvc.createdAccounts[0].SkipDefaultGroupBind)
}

func TestImportDataOverlappingExports(t *testing.T) {
	accounts := make([]DataAccount, 93)
	for i := range accounts {
		accounts[i] = DataAccount{Name: "same display name", Type: service.AccountTypeOAuth, Credentials: map[string]any{
			"chatgpt_account_id": fmt.Sprintf("workspace-%d", i),
			"chatgpt_user_id":    "member",
		}}
	}
	for _, separate := range []bool{true, false} {
		t.Run(fmt.Sprintf("separate=%t", separate), func(t *testing.T) {
			svc := newCodexImportMemoryAdminService(nil)
			h := &AccountHandler{adminService: svc}
			check := func(batch []DataAccount, created, skipped int) {
				t.Helper()
				result, err := h.importData(t.Context(), DataImportRequest{Data: DataPayload{Accounts: batch}})
				require.NoError(t, err)
				require.Equal(t, DataImportResult{AccountCreated: created, AccountSkipped: skipped}, result)
			}
			if separate {
				check(accounts[:50], 50, 0)
				check(accounts, 43, 50)
			} else {
				check(append(accounts[:50:50], accounts...), 93, 50)
			}
			check(accounts, 0, 93)
			require.Len(t, svc.accounts, 93)
			require.Empty(t, svc.updatedAccounts)
		})
	}
}

func TestImportDataChecksEveryPageAndDistinguishesTeamEmails(t *testing.T) {
	svc := newStubAdminService()
	svc.accounts = make([]service.Account, dataPageCap+1)
	svc.accounts[dataPageCap] = service.Account{
		ID: dataPageCap + 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
		Credentials: map[string]any{"chatgpt_account_id": "team", "email": "first@example.test"},
	}
	h := &AccountHandler{adminService: svc}
	batch := []DataAccount{
		{Name: "renamed", Type: service.AccountTypeOAuth, Credentials: map[string]any{"chatgpt_account_id": "team", "email": "FIRST@example.test"}},
		{Name: "new member", Type: service.AccountTypeOAuth, Credentials: map[string]any{"chatgpt_account_id": "team", "email": "second@example.test"}},
	}
	result, err := h.importData(t.Context(), DataImportRequest{Data: DataPayload{Accounts: batch}})
	require.NoError(t, err)
	require.Equal(t, DataImportResult{AccountCreated: 1, AccountSkipped: 1}, result)
	require.Equal(t, 2, svc.lastListAccounts.calls)
	require.Len(t, svc.createdAccounts, 1)
	require.Equal(t, "new member", svc.createdAccounts[0].Name)
}

func TestImportDataIdentitiesAndExistingState(t *testing.T) {
	parent := int64(1)
	existing := service.Account{
		ID: parent, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
		Name: "paused", Status: service.StatusError, Schedulable: false,
		Credentials: map[string]any{"chatgpt_account_id": "team", "chatgpt_user_id": "a", "refresh_token": "original"},
	}
	svc := newCodexImportMemoryAdminService([]service.Account{existing, {
		ID: 2, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
		ParentAccountID: &parent, Credentials: map[string]any{"chatgpt_account_id": "shadow-only"},
	}})
	h := &AccountHandler{adminService: svc}
	oauth := func(c map[string]any) DataAccount {
		return DataAccount{Name: "renamed", Type: service.AccountTypeOAuth, Credentials: c}
	}
	apiKey := func(base, key string) DataAccount {
		return DataAccount{Name: "same name", Type: service.AccountTypeAPIKey, Credentials: map[string]any{"base_url": base, "api_key": key}}
	}
	batch := []DataAccount{
		oauth(map[string]any{"chatgpt_account_id": "team", "chatgpt_user_id": "a", "refresh_token": "new"}),
		oauth(map[string]any{"chatgpt_account_id": "team", "chatgpt_user_id": "b"}),
		oauth(map[string]any{"chatgpt_account_id": "team", "chatgpt_user_id": "b"}),
		oauth(map[string]any{"chatgpt_account_id": "shadow-only"}),
		oauth(map[string]any{"access_token": buildCodexAccessToken(t, "team", "a", time.Now().Add(-time.Hour))}),
		oauth(map[string]any{"email": " User@example.test "}),
		oauth(map[string]any{"email": "user@example.test"}),
		oauth(map[string]any{"refresh_token": "legacy"}),
		oauth(map[string]any{"refresh_token": "legacy"}),
		oauth(map[string]any{"access_token": "opaque"}),
		oauth(map[string]any{"access_token": "opaque"}),
		apiKey("", "first"),
		apiKey("https://api.openai.com/v1/", "first"),
		apiKey("https://other.example.test", "first"),
		apiKey("", "second"),
		oauth(nil),
	}
	result, err := h.importData(t.Context(), DataImportRequest{Data: DataPayload{Accounts: batch}})
	require.NoError(t, err)
	require.Equal(t, 8, result.AccountCreated)
	require.Equal(t, 7, result.AccountSkipped)
	require.Equal(t, 1, result.AccountFailed)
	require.Len(t, result.Errors, 1)
	require.Empty(t, svc.updatedAccounts)
	require.Equal(t, existing, svc.accounts[0])
	require.Equal(t, "original", svc.accounts[0].Credentials["refresh_token"])
	require.Equal(t, "b", svc.accounts[2].Credentials["chatgpt_user_id"])
}

type dataImportFailOnce struct{ *stubAdminService }

func (s *dataImportFailOnce) CreateAccount(ctx context.Context, in *service.CreateAccountInput) (*service.Account, error) {
	if in.Name == "fails" {
		return nil, errors.New("creation failed")
	}
	return s.stubAdminService.CreateAccount(ctx, in)
}

func TestImportDataFailedCreateDoesNotReserveIdentity(t *testing.T) {
	h := &AccountHandler{adminService: &dataImportFailOnce{newStubAdminService()}}
	item := DataAccount{Name: "fails", Type: service.AccountTypeOAuth, Credentials: map[string]any{"chatgpt_account_id": "one"}}
	batch := []DataAccount{item, item, item}
	batch[1].Name, batch[2].Name = "retry", "duplicate"
	result, err := h.importData(t.Context(), DataImportRequest{Data: DataPayload{Accounts: batch}})
	require.NoError(t, err)
	require.Equal(t, 1, result.AccountCreated)
	require.Equal(t, 1, result.AccountSkipped)
	require.Equal(t, 1, result.AccountFailed)
}
