package middleware

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

// BlockInAgentSiteModeForNonRoot enforces server-side tenant boundary isolation
// on partner-hosted sub-sites (AGENT_SITE_MODE=true). Sub-site administrators
// (RoleAdminUser) cannot inspect or mutate upstream channels or host-level
// infrastructure, while platform automated maintenance (RoleRootUser) retains access.
func BlockInAgentSiteModeForNonRoot() gin.HandlerFunc {
	return func(c *gin.Context) {
		if system_setting.IsAgentSiteMode() && c.GetInt("role") < common.RoleRootUser {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"success": false,
				"code":    "AGENT_SITE_RESTRICTED",
				"message": "当前站点为托管合作模式，上游通道与底层基础设施由平台统一维护",
			})
			return
		}
		c.Next()
	}
}

// BlockInAgentSiteMode disables main-site-only partner recruitment and
// withdrawal endpoints when the binary runs as a partner sub-site.
func BlockInAgentSiteMode() gin.HandlerFunc {
	return func(c *gin.Context) {
		if system_setting.IsAgentSiteMode() {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"success": false,
				"code":    "AGENT_SITE_DISABLED_ENDPOINT",
				"message": "合作子站不开放平台级代理招募与提现接口",
			})
			return
		}
		c.Next()
	}
}

// OptionRouteAuth requires RootAuth on standard deployments, and allows
// AdminAuth in AGENT_SITE_MODE so sub-site owners can manage an explicit
// allowlist of branding and retail group-ratio options enforced by controller/option.go.
func OptionRouteAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if system_setting.IsAgentSiteMode() {
			authHelper(c, common.RoleAdminUser)
			return
		}
		authHelper(c, common.RoleRootUser)
	}
}
