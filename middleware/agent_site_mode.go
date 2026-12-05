package middleware

import (
	"errors"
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

// ResolveAgentSiteForFinancialAction checks the request host and the buyer's
// registered site. A main-site host must not bypass a bound site's suspension
// (legacy order settlement can attribute a hostless order via the buyer).
func ResolveAgentSiteForFinancialAction(c *gin.Context) (site *model.AgentSite, matchedHost bool, err error) {
	site, err = model.FindAgentSiteByHost(c.Request.Host)
	if err != nil {
		return nil, false, err
	}
	now := common.GetTimestamp()
	if site != nil {
		if !site.IsActiveAt(now) {
			return nil, false, model.ErrAgentSiteSuspended
		}
		return site, true, nil
	}
	if userID := c.GetInt("id"); userID > 0 {
		user, err := model.GetUserById(userID, false)
		if err != nil {
			return nil, false, err
		}
		if user.SiteId > 0 {
			boundSite, err := model.GetAgentSiteByID(user.SiteId)
			if err != nil {
				return nil, false, err
			}
			if !boundSite.IsActiveAt(now) {
				return nil, false, model.ErrAgentSiteSuspended
			}
			return boundSite, false, nil
		}
	}
	return nil, false, nil
}

// RequireActiveAgentSite protects new financial actions without applying the
// suspension gate to payment callbacks or main-site requests.
func RequireActiveAgentSite() gin.HandlerFunc {
	return func(c *gin.Context) {
		site, matchedHost, err := ResolveAgentSiteForFinancialAction(c)
		if errors.Is(err, model.ErrAgentSiteSuspended) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": model.ErrAgentSiteSuspended.Error()})
			return
		}
		if err != nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "暂时无法读取站点支付配置，请稍后重试"})
			return
		}
		if matchedHost {
			c.Set(virtualAgentSiteContextKey, site)
		}
		c.Next()
	}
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
