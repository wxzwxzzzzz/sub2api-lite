package middleware

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	consoleCookie    = "__Secure-GutsLite"
	consolePath      = "/sub/"
	ownerPath        = "/api/v1/console-session"
	siteOwnerContext = "lite.site_owner"
)

var dashboardJWT = regexp.MustCompile("^[A-Za-z0-9_-]+[.][A-Za-z0-9_-]+[.][A-Za-z0-9_-]+$")

var identityHTTP = &http.Client{
	Transport:     &http.Transport{MaxIdleConnsPerHost: 16, IdleConnTimeout: 45 * time.Second},
	Timeout:       4 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// New API owns authentication, revocation, MFA and roles. No dashboard
// credentials are forwarded to account handlers or the model upstream.
func verifyConsoleOwner(ctx context.Context, identityURL, token string) int {
	if len(token) > 3900 || !dashboardJWT.MatchString(token) {
		return http.StatusUnauthorized
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, identityURL, nil)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := identityHTTP.Do(req)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return resp.StatusCode
	}
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		return http.StatusServiceUnavailable
	}
	var body struct {
		Success bool
		Data    struct {
			ID     int
			Role   int
			Status int
		}
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 128<<10)).Decode(&body) != nil || !body.Success {
		return http.StatusUnauthorized
	}
	if body.Data.ID != 1 || body.Data.Role != 100 || body.Data.Status != 1 {
		return http.StatusForbidden
	}
	return http.StatusOK
}

func allowSiteRequest(r *http.Request, host string, peer netip.Addr) bool {
	source, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !peer.IsPrivate() || source.Addr().Unmap() != peer.Unmap() {
		return false
	}
	if r.Host != host || r.Header.Get("X-Forwarded-Proto") != "https" {
		return false
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	if len(r.Header.Values("Origin")) > 1 {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		return origin == "https://"+host
	}
	return r.Method == http.MethodGet && r.Header.Get("Upgrade") == "" && r.Header.Get("Sec-Fetch-Site") == "same-origin"
}

func consoleFailure(c *gin.Context, status int) {
	c.AbortWithStatusJSON(status, gin.H{"code": status, "message": http.StatusText(status), "reason": "OWNER_AUTH"})
}

// IsSiteOwner is set only after both the proxy and New API accepted the request.
func IsSiteOwner(c *gin.Context) bool {
	return c.GetBool(siteOwnerContext)
}

func setConsoleCookie(c *gin.Context, access string, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: consoleCookie, Value: access, Path: consolePath, MaxAge: maxAge,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

// SiteConsole keeps the standalone build local. A site deployment must provide
// both its public Host and a trusted New API origin on the private network.
func SiteConsole() gin.HandlerFunc {
	host := strings.TrimSpace(os.Getenv("LITE_CONSOLE_HOST"))
	origin := strings.TrimRight(strings.TrimSpace(os.Getenv("LITE_NEW_API_URL")), "/")
	if host == "" && origin == "" {
		return LocalConsole()
	}
	u, err := url.Parse(origin)
	if host == "" || err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return func(c *gin.Context) { consoleFailure(c, http.StatusServiceUnavailable) }
	}
	identityURL := origin + "/api/user/self"
	peer, _ := netip.ParseAddr(os.Getenv("LITE_LOCAL_PEER"))
	return func(c *gin.Context) {
		r := c.Request
		c.Header("Cache-Control", "private, no-store")
		if !allowSiteRequest(r, host, peer) {
			consoleFailure(c, http.StatusForbidden)
			return
		}
		sessionRoute := c.FullPath() == ownerPath
		if sessionRoute && r.Method == http.MethodDelete {
			setConsoleCookie(c, "", -1)
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		var access string
		if sessionRoute && r.Method == http.MethodPost {
			var ok bool
			access, ok = strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok {
				consoleFailure(c, http.StatusUnauthorized)
				return
			}
		} else {
			cookie, err := r.Cookie(consoleCookie)
			if err != nil {
				consoleFailure(c, http.StatusUnauthorized)
				return
			}
			access = cookie.Value
		}
		if status := verifyConsoleOwner(r.Context(), identityURL, access); status != http.StatusOK {
			consoleFailure(c, status)
			return
		}
		if sessionRoute {
			if r.Method == http.MethodPost {
				setConsoleCookie(c, access, 0)
			}
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		r.Header.Del("Authorization")
		r.Header.Del("Cookie")
		c.Set(siteOwnerContext, true)
		c.Next()
	}
}
