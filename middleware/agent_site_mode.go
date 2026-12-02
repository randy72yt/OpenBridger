package middleware

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

const virtualAgentSiteContextKey = "virtual_agent_site"

// ResolveVirtualAgentSite detects requests arriving on a partner subdomain or
// verified custom domain (zero-server cloud sub-site mode) and attaches the
// resolved *model.AgentSite to the Gin context.
func ResolveVirtualAgentSite() gin.HandlerFunc {
	return func(c *gin.Context) {
		if site := model.ResolveActiveAgentSiteByHost(c.Request.Host); site != nil {
			c.Set(virtualAgentSiteContextKey, site)
		}
		c.Next()
	}
}

func GetVirtualAgentSite(c *gin.Context) *model.AgentSite {
	if c == nil {
		return nil
	}
	val, exists := c.Get(virtualAgentSiteContextKey)
	if !exists || val == nil {
		return nil
	}
	site, _ := val.(*model.AgentSite)
	return site
}

func GetVirtualAgentSiteID(c *gin.Context) int64 {
	if site := GetVirtualAgentSite(c); site != nil {
		return site.ID
	}
	return 0
}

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

func BlockInAgentSiteMode() gin.HandlerFunc {
	return func(c *gin.Context) {
		if system_setting.IsAgentSiteMode() || GetVirtualAgentSite(c) != nil {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"success": false,
				"code":    "AGENT_SITE_DISABLED_ENDPOINT",
				"message": "合作分站不开放平台级代理招募接口",
			})
			return
		}
		c.Next()
	}
}

func OptionRouteAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if system_setting.IsAgentSiteMode() {
			authHelper(c, common.RoleAdminUser)
			return
		}
		authHelper(c, common.RoleRootUser)
	}
}
