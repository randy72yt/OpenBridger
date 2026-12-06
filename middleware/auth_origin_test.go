package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func runOriginGuardRequest(t *testing.T, origin, referer string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/api/user/auth/refresh", SessionCookieOriginGuard(), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodPost, "https://panel.example.com/api/user/auth/refresh", nil)
	request.Host = "panel.example.com"
	request.Header.Set("Origin", origin)
	if origin == "" {
		request.Header.Del("Origin")
	}
	if referer != "" {
		request.Header.Set("Referer", referer)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestSessionCookieOriginGuard(t *testing.T) {
	previousSecure := common.SessionCookieSecure
	previousTrustedURLs := common.SessionCookieTrustedURLs
	common.SessionCookieSecure = true
	common.SessionCookieTrustedURLs = []string{"https://trusted.example.com"}
	t.Cleanup(func() {
		common.SessionCookieSecure = previousSecure
		common.SessionCookieTrustedURLs = previousTrustedURLs
	})

	tests := []struct {
		name     string
		origin   string
		referer  string
		expected int
	}{
		{name: "same origin", origin: "https://panel.example.com", expected: http.StatusNoContent},
		{name: "trusted exact origin", origin: "https://trusted.example.com", expected: http.StatusNoContent},
		{name: "referer fallback", referer: "https://panel.example.com/profile", expected: http.StatusNoContent},
		{name: "missing both", expected: http.StatusForbidden},
		{name: "null origin", origin: "null", expected: http.StatusForbidden},
		{name: "suffix attack", origin: "https://trusted.example.com.evil.test", expected: http.StatusForbidden},
		{name: "scheme mismatch", origin: "http://panel.example.com", expected: http.StatusForbidden},
		{name: "path in origin", origin: "https://panel.example.com/profile", expected: http.StatusForbidden},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := runOriginGuardRequest(t, test.origin, test.referer)
			assert.Equal(t, test.expected, response.Code)
			assert.Empty(t, response.Header().Get("Access-Control-Allow-Origin"))
		})
	}
}

func TestSessionCookieOriginGuardDevelopmentCompatibility(t *testing.T) {
	previousSecure := common.SessionCookieSecure
	previousTrustedURLs := common.SessionCookieTrustedURLs
	t.Cleanup(func() {
		common.SessionCookieSecure = previousSecure
		common.SessionCookieTrustedURLs = previousTrustedURLs
	})
	common.SessionCookieTrustedURLs = nil

	tests := []struct {
		name     string
		secure   bool
		origin   string
		expected int
	}{
		{name: "insecure mode allows mismatched development origins", origin: "http://localhost:3001", expected: http.StatusNoContent},
		{name: "insecure mode allows missing origin", expected: http.StatusNoContent},
		{name: "secure mode rejects mismatched development origins", secure: true, origin: "http://localhost:3001", expected: http.StatusForbidden},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			common.SessionCookieSecure = test.secure

			gin.SetMode(gin.TestMode)
			router := gin.New()
			router.POST("/api/user/auth/refresh", SessionCookieOriginGuard(), func(c *gin.Context) {
				c.Status(http.StatusNoContent)
			})
			request := httptest.NewRequest(http.MethodPost, "http://localhost:3000/api/user/auth/refresh", nil)
			request.Host = "localhost:3000"
			if test.origin != "" {
				request.Header.Set("Origin", test.origin)
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)

			assert.Equal(t, test.expected, response.Code)
			assert.Empty(t, response.Header().Get("Access-Control-Allow-Origin"))
		})
	}
}

func TestSessionCookieOriginGuardDoesNotTrustForwardedProtoFromClient(t *testing.T) {
	previousSecure := common.SessionCookieSecure
	previousTrustedURLs := common.SessionCookieTrustedURLs
	common.SessionCookieSecure = true
	common.SessionCookieTrustedURLs = nil
	t.Cleanup(func() {
		common.SessionCookieSecure = previousSecure
		common.SessionCookieTrustedURLs = previousTrustedURLs
	})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/api/user/auth/refresh", SessionCookieOriginGuard(), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodPost, "http://panel.example.com/api/user/auth/refresh", nil)
	request.Host = "panel.example.com"
	request.Header.Set("Origin", "https://panel.example.com")
	request.Header.Set("X-Forwarded-Proto", "https")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	assert.Equal(t, http.StatusForbidden, response.Code)
}

func TestSessionCookieOriginGuardAllowsActiveVirtualAgentSiteBehindReverseProxy(t *testing.T) {
	previousSecure := common.SessionCookieSecure
	previousTrustedURLs := common.SessionCookieTrustedURLs
	previousDB := model.DB
	previousType := common.MainDatabaseType()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.AgentSite{}))
	model.DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.SessionCookieSecure = true
	common.SessionCookieTrustedURLs = []string{"https://openbridger.com"}

	agentCfg := config.GlobalConfig.Get("agent")
	require.NotNil(t, agentCfg)
	config.UpdateConfigFromMap(agentCfg, map[string]string{"subdomain_base": "ailinkhub.win"})
	model.InvalidateAgentSiteHostCache()

	t.Cleanup(func() {
		common.SessionCookieSecure = previousSecure
		common.SessionCookieTrustedURLs = previousTrustedURLs
		model.DB = previousDB
		common.SetMainDatabaseType(previousType)
		config.UpdateConfigFromMap(agentCfg, map[string]string{"subdomain_base": "partner.openbridger.com"})
		model.InvalidateAgentSiteHostCache()
	})

	activeSite := &model.AgentSite{
		OwnerUserID:    101,
		PlanCode:       model.AgentPlanPro198,
		Status:         model.AgentSiteStatusActive,
		SiteName:       "Studio One",
		SubdomainSlug:  "studio01",
		CustomDomain:   "ai.partner.example",
		WholesaleRatio: 0.80,
		ExpireAt:       time.Now().Add(24 * time.Hour).Unix(),
	}
	require.NoError(t, db.Create(activeSite).Error)
	suspendedSite := &model.AgentSite{
		OwnerUserID:    102,
		PlanCode:       model.AgentPlanPilot98,
		Status:         model.AgentSiteStatusSuspended,
		SiteName:       "Frozen Site",
		SubdomainSlug:  "frozen01",
		WholesaleRatio: 0.85,
		ExpireAt:       time.Now().Add(24 * time.Hour).Unix(),
	}
	require.NoError(t, db.Create(suspendedSite).Error)
	model.InvalidateAgentSiteHostCache()

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/api/user/auth/refresh", SessionCookieOriginGuard(), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	tests := []struct {
		name     string
		host     string
		origin   string
		expected int
	}{
		{
			name:     "active partner subdomain over https behind reverse proxy",
			host:     "studio01.ailinkhub.win",
			origin:   "https://studio01.ailinkhub.win",
			expected: http.StatusNoContent,
		},
		{
			name:     "active custom domain over https behind reverse proxy",
			host:     "ai.partner.example",
			origin:   "https://ai.partner.example",
			expected: http.StatusNoContent,
		},
		{
			name:     "active partner subdomain rejects http downgrade",
			host:     "studio01.ailinkhub.win",
			origin:   "http://studio01.ailinkhub.win",
			expected: http.StatusForbidden,
		},
		{
			name:     "cross-subdomain csrf from sibling host is rejected",
			host:     "studio01.ailinkhub.win",
			origin:   "https://evil.ailinkhub.win",
			expected: http.StatusForbidden,
		},
		{
			name:     "suspended partner subdomain is rejected",
			host:     "frozen01.ailinkhub.win",
			origin:   "https://frozen01.ailinkhub.win",
			expected: http.StatusForbidden,
		},
		{
			name:     "unclaimed partner subdomain is rejected",
			host:     "unclaimed.ailinkhub.win",
			origin:   "https://unclaimed.ailinkhub.win",
			expected: http.StatusForbidden,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "http://"+tc.host+"/api/user/auth/refresh", nil)
			req.Host = tc.host
			req.Header.Set("Origin", tc.origin)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			assert.Equal(t, tc.expected, rec.Code)
		})
	}
}
