package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSiteConsoleOwnerSession(t *testing.T) {
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/user/self" || r.Header.Get("Cookie") != "" {
			t.Errorf("unexpected identity request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Header.Get("Authorization") {
		case "Bearer sample.owner.token":
			_, _ = w.Write([]byte(`{"success":true,"data":{"id":1,"role":100,"status":1}}`))
		case "Bearer sample.member.token":
			_, _ = w.Write([]byte(`{"success":true,"data":{"id":2,"role":1,"status":1}}`))
		case "Bearer sample.disabled.token":
			_, _ = w.Write([]byte(`{"success":true,"data":{"id":1,"role":100,"status":2}}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer identity.Close()
	t.Setenv("LITE_LOCAL_PEER", "172.19.0.1")
	t.Setenv("LITE_NEW_API_URL", identity.URL)
	t.Setenv("LITE_CONSOLE_HOST", "console.example.test")
	router := gin.New()
	panel := router.Group("/api/v1", SiteConsole())
	panel.Match([]string{"GET", "POST", "DELETE"}, "/console-session", func(c *gin.Context) {
		t.Fatal("session request reached the workspace")
	})
	const accounts = "/api/v1/admin/accounts"
	panel.GET("/admin/accounts", func(c *gin.Context) {
		require.True(t, IsSiteOwner(c))
		require.Empty(t, c.GetHeader("Authorization"))
		require.Empty(t, c.GetHeader("Cookie"))
		c.Status(http.StatusOK)
	})
	request := func(method, path, token string) *http.Request {
		r := httptest.NewRequest(method, "https://console.example.test"+path, nil)
		r.RemoteAddr = "172.19.0.1:5000"
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		if method != "GET" {
			r.Header.Set("Origin", "https://console.example.test")
		}
		if method == "POST" {
			r.Header.Set("Authorization", "Bearer "+token)
		} else if token != "" {
			r.AddCookie(&http.Cookie{Name: consoleCookie, Value: token})
		}
		return r
	}
	check := func(r *http.Request, status int) []*http.Cookie {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		require.Equal(t, status, w.Code)
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		return w.Result().Cookies()
	}

	check(request("GET", accounts, ""), 401)
	for _, token := range []string{"sample.member.token", "sample.disabled.token"} {
		require.Empty(t, check(request("POST", ownerPath, token), 403))
	}
	cookies := check(request("POST", ownerPath, "sample.owner.token"), 204)
	require.Len(t, cookies, 1)
	cookie := cookies[0]
	require.Equal(t, "/sub/", cookie.Path)
	require.Equal(t, consoleCookie, cookie.Name)
	require.True(t, cookie.Secure && cookie.HttpOnly)
	require.Equal(t, http.SameSiteStrictMode, cookie.SameSite)
	check(request("GET", ownerPath, cookie.Value), 204)
	accountList := request("GET", accounts, cookie.Value)
	accountList.Header.Set("Authorization", "Bearer unrelated")
	check(accountList, 200)
	check(request("GET", accounts, "sample.expired.token"), 401)
	crossSite := request("POST", ownerPath, cookie.Value)
	crossSite.Header.Set("Origin", "https://external.example.test")
	check(crossSite, 403)
	otherPeer := request("GET", accounts, cookie.Value)
	otherPeer.RemoteAddr = "172.19.0.2:5000"
	check(otherPeer, 403)
	deleted := check(request("DELETE", ownerPath, cookie.Value), 204)
	require.Len(t, deleted, 1)
	require.Negative(t, deleted[0].MaxAge)
	require.Equal(t, cookie.Path, deleted[0].Path)
}

func TestSiteConsoleConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name, host, origin string
		status             int
	}{
		{"standalone loopback", "", "", 200},
		{"incomplete site", "console.example.test", "", 503},
		{"missing host", "", "http://new-api:3000", 503},
		{"configured site requires owner authentication", "console.example.test", "http://new-api:3000", 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LITE_CONSOLE_HOST", tc.host)
			t.Setenv("LITE_NEW_API_URL", tc.origin)
			router := gin.New()
			router.GET("/api/v1/access", SiteConsole(), func(c *gin.Context) { c.Status(200) })
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "http://127.0.0.1/api/v1/access", nil)
			r.RemoteAddr = "127.0.0.1:55000"
			router.ServeHTTP(w, r)
			require.Equal(t, tc.status, w.Code)
		})
	}
}
