package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type proxyCheckRoundTrip func(*http.Request) (*http.Response, error)

func (fn proxyCheckRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func TestLiteProxyReport(t *testing.T) {
	for _, tc := range []struct {
		name, body     string
		code           int
		exitIP, status string
	}{
		{"normal", `{"ip":"203.0.113.17"}`, 401, "203.0.113.17", "pass"},
		{"ipv6", `{"ip":"2001:db8::1"}`, 429, "2001:db8::1", "warn"},
		{"invalid echo", `{"ip":"not-a-real-ip"}`, 401, "", "pass"},
		{"oversize", `{"ip":"203.0.113.1"}` + strings.Repeat(" ", 1025), 500, "", "fail"},
		{"no leak", `{"ip":"::1"}`, 0, "", "fail"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			client := &http.Client{Transport: proxyCheckRoundTrip(func(req *http.Request) (*http.Response, error) {
				calls = append(calls, req.URL.String())
				require.Empty(t, req.Header.Get("Authorization"))
				require.Empty(t, req.Header.Get("Cookie"))
				require.Empty(t, req.Header.Get("Proxy-Authorization"))
				require.Equal(t, "GET", req.Method)
				if len(calls) == 1 {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
				}
				if tc.code == 0 {
					return nil, errors.New("sensitive proxy error")
				}
				return &http.Response{StatusCode: tc.code, Body: io.NopCloser(strings.NewReader("sensitive body"))}, nil
			})}
			result := liteProxyReport(t.Context(), client, 7, true)
			require.Equal(t, []string{"https://api64.ipify.org?format=json", "https://api.openai.com/v1/models"}, calls)
			require.Equal(t, tc.exitIP, result.ExitIP)
			require.Len(t, result.Items, 2)
			require.Equal(t, tc.status, result.Items[1].Status)
			if tc.exitIP == "" {
				require.Equal(t, "fail", result.Items[0].Status)
			} else {
				require.Equal(t, "pass", result.Items[0].Status)
			}
			b, err := json.Marshal(result)
			require.NoError(t, err)
			require.NotContains(t, string(b), "sensitive")
		})
	}
}

func TestLiteProxyCheckUsesOnlySelectedProxy(t *testing.T) {
	requests := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Method + " " + r.Host
		if r.Header.Get("Proxy-Authorization") == "" {
			t.Error("proxy auth missing")
		}
		if r.Header.Get("Authorization") != "" {
			t.Error("unexpected account auth")
		}
		http.Error(w, "sensitive: do not leak", http.StatusProxyAuthRequired)
	}))
	defer server.Close()
	host, rawPort, err := net.SplitHostPort(server.Listener.Addr().String())
	require.NoError(t, err)
	port, _ := strconv.Atoi(rawPort)
	node := &Proxy{ID: 1, Host: host, Port: port, Protocol: "http", Username: "test", Password: "sensitive", Status: StatusActive}
	report := RunLiteProxyCheck(t.Context(), node, false)
	require.NotNil(t, report)
	require.Equal(t, 1, report.FailedCount)
	require.Len(t, requests, 1)
	require.Equal(t, "CONNECT api64.ipify.org:443", <-requests)
	b, _ := json.Marshal(report)
	require.NotContains(t, string(b), "sensitive")
	node.Status = "inactive"
	require.Nil(t, RunLiteProxyCheck(t.Context(), node, false))
	node.Status = StatusActive
	node.Protocol = "invalid"
	require.Nil(t, RunLiteProxyCheck(t.Context(), node, true))
	node.Protocol = "http"
	node.Password = ""
	require.Nil(t, RunLiteProxyCheck(context.Background(), node, true))
	require.Empty(t, requests)
}
