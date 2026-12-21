package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyurl"
	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyutil"
)

// This resource belongs to the single-owner Lite workspace. The HTTP surface
// accepts a saved node ID and revision, never a URL, raw credentials or account key.
type LiteProxyDiagnostics interface {
	LiteProxyForCheck(ctx context.Context, id, revision int64) (*Proxy, error)
	LiteProxyBindings(ctx context.Context, id, revision int64) ([]LiteProxyBinding, error)
}

type LiteProxyBinding struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// RunLiteProxyCheck uses a new transport per check. Never send model credentials,
// follow a redirect, reuse a connection from another node or fall back to a direct connection.
func RunLiteProxyCheck(ctx context.Context, p *Proxy, quality bool) *ProxyQualityCheckResult {
	if !ValidLiteProxy(p) || !ValidLiteProxyHost(p.Host) {
		return nil
	}
	_, u, err := proxyurl.Parse(p.URL())
	if err != nil || u == nil || u.Hostname() != p.Host {
		return nil
	}
	transport := &http.Transport{TLSHandshakeTimeout: 6 * time.Second, ResponseHeaderTimeout: 7 * time.Second,
		MaxResponseHeaderBytes: 32 << 10, DisableCompression: true, DisableKeepAlives: true}
	if err := proxyutil.ConfigureTransportProxy(transport, u); err != nil {
		return nil
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 9 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return liteProxyReport(ctx, client, p.ID, quality)
}

func liteProxyReport(ctx context.Context, client *http.Client, id int64, quality bool) *ProxyQualityCheckResult {
	result := &ProxyQualityCheckResult{ProxyID: id, CheckedAt: time.Now().Unix()}
	base := ProxyQualityCheckItem{Target: "base_connectivity", Status: "fail"}
	start := time.Now()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api64.ipify.org?format=json", nil)
	resp, err := client.Do(req)
	if err == nil {
		base.HTTPStatus = resp.StatusCode
		var echo struct {
			IP string `json:"ip"`
		}
		const maxBody = 1024
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK && readErr == nil && len(data) <= maxBody && json.Unmarshal(data, &echo) == nil {
			if ip, parseErr := netip.ParseAddr(echo.IP); parseErr == nil && ip.Zone() == "" && ip.IsGlobalUnicast() && !ip.IsPrivate() {
				base.Status = "pass"
				result.ExitIP = ip.Unmap().String()
			}
		}
	}
	base.LatencyMs = time.Since(start).Milliseconds()
	result.BaseLatencyMs = base.LatencyMs
	result.Items = append(result.Items, base)
	// An API-only node may block the IP lookup. Report both results separately.
	if quality && ctx.Err() == nil {
		for _, target := range proxyQualityTargets {
			item := runProxyQualityTarget(ctx, client, target)
			// Never return raw transport errors or text originating from a proxy.
			item.Message, item.CFRay = "", ""
			result.Items = append(result.Items, item)
		}
	}
	for _, item := range result.Items {
		switch item.Status {
		case "pass":
			result.PassedCount++
		case "warn":
			result.WarnCount++
		case "challenge":
			result.ChallengeCount++
		default:
			result.FailedCount++
		}
	}
	finalizeProxyQualityResult(result)
	if result.PassedCount == 0 && result.FailedCount == len(result.Items) {
		result.Grade, result.Score = "F", 0
	}
	return result
}
