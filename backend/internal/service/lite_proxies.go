package service

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyurl"
)

const LiteProxyChoiceKey = "lite_proxy_choice"
const LiteProxyDirect int64 = -1

var (
	ErrLiteProxyUnavailable  = infraerrors.BadRequest("LITE_PROXY_UNAVAILABLE", "代理节点不可用，请检查账号的出口设置")
	ErrLiteProxyAuthRequired = infraerrors.BadRequest("LITE_PROXY_AUTH_REQUIRED", "更改代理协议、主机或端口时，请重新填写用户名和密码或明确清除认证")
	ErrLiteProxyChanged      = infraerrors.Conflict("LITE_PROXY_CHANGED", "代理节点已改变，请刷新后重试")
	ErrLiteProxyName         = infraerrors.Conflict("LITE_PROXY_NAME", "代理名称已存在")
	ErrLiteProxyBound        = infraerrors.Conflict("LITE_PROXY_BOUND", "仍有账号使用此代理，请先修改账号的代理设置")
	ErrLiteProxyWSCapacity   = infraerrors.BadRequest("LITE_PROXY_WS_CAPACITY", "WS 连接上限须为 0 到 1000 的整数 / WS connection limit must be an integer from 0 to 1000")
)

// Keep credentials out of the response model, including create and update results.
type LiteProxyNode struct {
	ID               int64  `json:"id"`
	Name             string `json:"name"`
	Protocol         string `json:"protocol"`
	Host             string `json:"host"`
	Port             int    `json:"port"`
	Status           string `json:"status"`
	HasAuth          bool   `json:"has_auth"`
	AccountCount     int64  `json:"account_count"`
	Revision         int64  `json:"revision"`
	MaxWSConnections int    `json:"max_ws_connections"`
}

type LiteProxyInput struct {
	Name      string `json:"name"`
	Protocol  string `json:"protocol"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Status    string `json:"status"`
	Username  string `json:"username"`
	Password  string `json:"password"`
	ClearAuth bool   `json:"clear_auth"`
	Revision  int64  `json:"revision"`
	// nil preserves the saved limit on an update. Zero is an explicit reset.
	MaxWSConnections *int `json:"max_ws_connections,omitempty"`
}

func (in *LiteProxyInput) UnmarshalJSON(data []byte) error {
	type input LiteProxyInput
	value := input(*in)
	wire := struct {
		*input
		Capacity json.RawMessage `json:"max_ws_connections"`
	}{input: &value}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if len(wire.Capacity) > 0 {
		var limit int
		if bytes.Equal(wire.Capacity, []byte("null")) || json.Unmarshal(wire.Capacity, &limit) != nil {
			return ErrLiteProxyWSCapacity
		}
		value.MaxWSConnections = &limit
	}
	*in = LiteProxyInput(value)
	return nil
}

type LiteProxyRepository interface {
	ListLiteProxies(context.Context) ([]LiteProxyNode, error)
	SaveLiteProxy(context.Context, int64, LiteProxyInput) (*LiteProxyNode, error)
	DeleteLiteProxy(context.Context, int64, int64) error
}

func ValidLiteProxyHost(host string) bool {
	if net.ParseIP(host) != nil {
		return true
	}
	if len(host) == 0 || len(host) > 253 || strings.Trim(host, "0123456789.") == "" {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}

func (in *LiteProxyInput) Normalize() error {
	if in.MaxWSConnections != nil && (*in.MaxWSConnections < 0 || *in.MaxWSConnections > 1000) {
		return ErrLiteProxyWSCapacity
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Host = strings.ToLower(strings.TrimSpace(in.Host))
	if ip := net.ParseIP(in.Host); ip != nil {
		in.Host = ip.String()
	}
	in.Protocol = strings.ToLower(strings.TrimSpace(in.Protocol))
	switch in.Protocol {
	case "http", "https", "socks5", "socks5h":
	default:
		return infraerrors.BadRequest("LITE_PROXY_PROTOCOL", "仅支持 HTTP、HTTPS、SOCKS5 或 SOCKS5H")
	}
	if in.Name == "" || strings.Contains(in.Name, "@") || utf8.RuneCountInString(in.Name) > 100 || strings.IndexFunc(in.Name, unicode.IsControl) >= 0 || !ValidLiteProxyHost(in.Host) || in.Port < 1 || in.Port > 65535 || (in.Status != "active" && in.Status != "inactive") {
		return infraerrors.BadRequest("LITE_PROXY_INPUT", "请检查名称、主机、端口及状态，主机仅填写 IP 或域名")
	}
	if (in.Username == "") != (in.Password == "") || in.ClearAuth && in.Username != "" || len(in.Username) > 100 || len(in.Password) > 100 || strings.IndexFunc(in.Username+in.Password, unicode.IsControl) >= 0 || strings.Contains(in.Username, ":") {
		return infraerrors.BadRequest("LITE_PROXY_AUTH", "代理用户名和密码需同时填写，长度最多各 100 字节，用户名不能含冒号")
	}
	return nil
}

// A real repository resolves the current endpoint in one indexed query, independent
// of the possibly stale scheduler account or a previously selected WS connection.
type LiteProxyResolver interface {
	ResolveLiteProxy(ctx context.Context, accountID, choice int64) (*Proxy, error)
}

func ValidLiteProxy(p *Proxy) bool {
	if p == nil || !p.IsActive() || p.IsExpired(time.Now()) || !ValidLiteProxyHost(p.Host) || p.Port < 1 || p.Port > 65535 || (p.Username == "") != (p.Password == "") {
		return false
	}
	_, parsed, err := proxyurl.Parse(p.URL())
	return err == nil && parsed != nil
}

func (s *OpenAIOAuthService) LiteProxy(ctx context.Context, choice *int64) (*Proxy, error) {
	var id int64
	if choice != nil {
		id = *choice
	}
	if id == LiteProxyDirect {
		return nil, nil
	}
	if id < 0 {
		return nil, ErrLiteProxyUnavailable
	}
	if resolver, ok := s.proxyRepo.(LiteProxyResolver); ok {
		return resolver.ResolveLiteProxy(ctx, 0, id)
	}
	if id == 0 {
		return nil, nil
	}
	if s.proxyRepo == nil {
		return nil, ErrLiteProxyUnavailable
	}
	p, err := s.proxyRepo.GetByID(ctx, id)
	if err != nil || !ValidLiteProxy(p) {
		return nil, ErrLiteProxyUnavailable
	}
	return p, nil
}

// An unresolved binding must never turn into an unproxied request.
func liteAccountProxyURL(ctx context.Context, repo any, a *Account) (string, error) {
	p, err := resolveLiteAccountProxy(ctx, repo, a)
	if err != nil || p == nil {
		return "", err
	}
	return p.URL(), nil
}

func resolveLiteAccountProxy(ctx context.Context, repo any, a *Account) (*Proxy, error) {
	if a == nil {
		return nil, ErrLiteProxyUnavailable
	}
	if resolver, ok := repo.(LiteProxyResolver); ok && a.ID > 0 {
		return resolver.ResolveLiteProxy(ctx, a.ID, 0)
	}
	if a.ProxyID == nil {
		if a.LiteProxyChoice() > 0 {
			return nil, ErrLiteProxyUnavailable
		}
		return nil, nil
	}
	p := a.Proxy
	if p == nil {
		if proxies, ok := repo.(ProxyRepository); ok {
			var err error
			p, err = proxies.GetByID(ctx, *a.ProxyID)
			if err != nil {
				return nil, ErrLiteProxyUnavailable
			}
		}
	}
	if !ValidLiteProxy(p) || p.ID != *a.ProxyID {
		return nil, ErrLiteProxyUnavailable
	}
	return p, nil
}

func (a *Account) LiteProxyChoice() int64 {
	switch id := a.Extra[LiteProxyChoiceKey].(type) {
	case float64:
		return int64(id)
	case int64:
		return id
	case int:
		return int64(id)
	}
	return 0
}

func (s *adminServiceImpl) validateLiteProxyChoice(ctx context.Context, choice *int64) error {
	if choice == nil || *choice == 0 || *choice == LiteProxyDirect {
		return nil
	}
	if *choice < 0 {
		return ErrLiteProxyUnavailable
	}
	if resolver, ok := s.accountRepo.(LiteProxyResolver); ok {
		_, err := resolver.ResolveLiteProxy(ctx, 0, *choice)
		return err
	}
	return nil
}
