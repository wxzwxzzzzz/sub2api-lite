package service

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

const testLiteWSProxyTarget = "ws://local-test-upstream.invalid/responses"

func liteWSActive(id int64) int {
	processLiteProxyWS.mu.Lock()
	defer processLiteProxyWS.mu.Unlock()
	if node := processLiteProxyWS.nodes[id]; node != nil {
		return node.active
	}
	return 0
}

func liteWSProxyTestRoute(t *testing.T, id int64, endpoint string, limit int) openAIWSProxyRoute {
	t.Helper()
	t.Cleanup(func() { require.Zero(t, liteWSActive(id)) })
	return openAIWSProxyRoute{id: id, url: endpoint, limit: limit}
}

func acceptingLiteWSProxy(t *testing.T) (string, *atomic.Int64) {
	t.Helper()
	var handshakes atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "local-test-upstream.invalid" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		handshakes.Add(1)
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			kind, data, err := conn.Read(r.Context())
			if err != nil || conn.Write(r.Context(), kind, data) != nil {
				return
			}
		}
	}))
	t.Cleanup(proxy.Close)
	return proxy.URL, &handshakes
}

func closeLiteWS(t *testing.T, conn openAIWSClientConn) {
	t.Helper()
	require.NoError(t, conn.(openAIWSForceCloser).CloseNow())
}

func TestLiteProxyWSCapacitySharesPoolPrewarmAndPassthrough(t *testing.T) {
	proxy, handshakes := acceptingLiteWSProxy(t)
	route := liteWSProxyTestRoute(t, 89001, proxy, 2)
	resolve := func(context.Context) (openAIWSProxyRoute, error) { return route, nil }
	cfg := &config.Config{}
	cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 3
	cfg.Gateway.OpenAIWS.MinIdlePerAccount = 3
	cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 3
	pool := newOpenAIWSConnPool(cfg)
	t.Cleanup(pool.Close)
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 3}
	req := openAIWSAcquireRequest{Account: account, ResolveProxy: resolve, WSURL: testLiteWSProxyTarget}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	lease, err := pool.Acquire(ctx, req)
	require.NoError(t, err)
	t.Cleanup(lease.Release)
	lease.Release()
	require.Eventually(t, func() bool {
		_, _, count := pool.AccountPoolLoad(account.ID)
		return count == 2 && handshakes.Load() == 2
	}, 2*time.Second, 10*time.Millisecond)
	require.Equal(t, 2, liteWSActive(route.id), "idle and prewarmed physical sockets keep their slots")

	req.PreferredConnID = lease.ConnID()
	req.ForcePreferredConn = true
	again, err := pool.Acquire(ctx, req)
	require.NoError(t, err)
	require.True(t, again.Reused())
	require.Equal(t, lease.ConnID(), again.ConnID())
	require.EqualValues(t, 2, handshakes.Load(), "reusing a leased socket does not dial")
	again.Release()

	other := openAIWSAcquireRequest{Account: &Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}, ResolveProxy: resolve, WSURL: testLiteWSProxyTarget}
	_, err = pool.Acquire(ctx, other)
	require.ErrorIs(t, err, errLiteProxyWSAtCapacity)
	passthrough := newDefaultOpenAIWSClientDialer()
	_, _, _, err = dialOpenAIWSViaProxy(ctx, passthrough, testLiteWSProxyTarget, nil, route, resolve)
	require.ErrorIs(t, err, errLiteProxyWSAtCapacity)
	require.EqualValues(t, 2, handshakes.Load(), "saturation never dials the proxy or a direct target")

	pool.ClearAccount(account.ID)
	require.Zero(t, liteWSActive(route.id))
	conn, _, _, err := dialOpenAIWSViaProxy(ctx, passthrough, testLiteWSProxyTarget, nil, route, resolve)
	require.NoError(t, err)
	t.Cleanup(func() { closeLiteWS(t, conn) })
	require.Equal(t, 1, liteWSActive(route.id))
}

func TestLiteProxyWSCapacityIncludesCanceledPendingCONNECT(t *testing.T) {
	var connections atomic.Int64
	firstCONNECT := make(chan struct{})
	closed := make(chan struct{})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if connections.Add(1) != 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			close(firstCONNECT)
			close(closed)
			return
		}
		defer conn.Close()
		defer close(closed)
		close(firstCONNECT)
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var buffer [1]byte
		_, _ = conn.Read(buffer[:]) // Intentionally never respond to CONNECT.
	}))
	t.Cleanup(proxy.Close)
	route := liteWSProxyTestRoute(t, 89002, proxy.URL, 1)
	cancelCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := make(chan error, 1)
	go func() {
		_, _, _, err := dialOpenAIWSViaProxy(cancelCtx, newDefaultOpenAIWSClientDialer(), "wss://local-test-upstream.invalid/responses", nil, route, nil)
		first <- err
	}()
	select {
	case <-firstCONNECT:
	case <-time.After(3 * time.Second):
		t.Fatal("local proxy did not receive CONNECT")
	}
	require.Equal(t, 1, liteWSActive(route.id))
	_, _, _, err := dialOpenAIWSViaProxy(t.Context(), newDefaultOpenAIWSClientDialer(), "wss://local-test-upstream.invalid/responses", nil, route, nil)
	require.ErrorIs(t, err, errLiteProxyWSAtCapacity)
	require.EqualValues(t, 1, connections.Load())
	cancel()
	select {
	case err := <-first:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(3 * time.Second):
		t.Fatal("canceled handshake did not stop")
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("canceled CONNECT did not close the proxy socket")
	}
	require.Zero(t, liteWSActive(route.id))
	_, _, _, err = dialOpenAIWSViaProxy(t.Context(), newDefaultOpenAIWSClientDialer(), "wss://local-test-upstream.invalid/responses", nil, route, nil)
	require.Error(t, err) // Synthetic HTTP 502 on the second admitted CONNECT.
	require.NotErrorIs(t, err, errLiteProxyWSAtCapacity)
	require.EqualValues(t, 2, connections.Load())
	require.Zero(t, liteWSActive(route.id))
}

func TestLiteProxyWSCapacityRealWSSConnectAndHandshakeContext(t *testing.T) {
	var hits atomic.Int64
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		ws, err := coderws.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		kind, payload, err := ws.Read(r.Context())
		if err == nil {
			_ = ws.Write(r.Context(), kind, payload)
		}
		// Wait for the client to close so the slot still exists after the echo.
		_, _, _ = ws.Read(r.Context())
	}))
	t.Cleanup(upstream.Close)
	addr := upstream.Listener.Addr().String()
	var tunnels atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != addr {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		target, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer target.Close()
		client, buffered, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer client.Close()
		_, _ = buffered.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
		if buffered.Flush() != nil {
			return
		}
		tunnels.Add(1)
		var forward sync.WaitGroup
		forward.Go(func() {
			_, _ = io.Copy(target, buffered.Reader)
			_ = target.Close()
		})
		_, _ = io.Copy(client, target)
		_ = client.Close()
		forward.Wait()
	}))
	t.Cleanup(proxy.Close)
	route := liteWSProxyTestRoute(t, 89006, proxy.URL, 1)
	dialer := newDefaultOpenAIWSClientDialer().(*coderOpenAIWSClientDialer)
	cache, err := dialer.proxyHTTPClientForWS(route.url, true)
	require.NoError(t, err)
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	cache.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: roots}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	handshake, endHandshake := context.WithCancel(ctx)
	target := "wss://" + addr + "/test"
	conn, _, _, err := dialOpenAIWSViaProxy(handshake, dialer, target, nil, route, nil)
	endHandshake()
	require.NoError(t, err)
	defer closeLiteWS(t, conn)
	_, _, _, err = dialOpenAIWSViaProxy(ctx, dialer, target, nil, route, nil)
	require.ErrorIs(t, err, errLiteProxyWSAtCapacity)
	require.NoError(t, conn.WriteJSON(ctx, "upgraded socket survives cancellation of the handshake context"))
	_, err = conn.ReadMessage(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, tunnels.Load())
	require.EqualValues(t, 1, hits.Load(), "rejection does not bypass the proxy to the local TLS backend")
	require.Equal(t, 1, liteWSActive(route.id))
}

func TestLiteProxyWSCapacityConcurrentOpenAndLower(t *testing.T) {
	proxy, handshakes := acceptingLiteWSProxy(t)
	route := liteWSProxyTestRoute(t, 89003, proxy, 0)
	var limit atomic.Int64
	resolve := func(context.Context) (openAIWSProxyRoute, error) {
		current := route
		current.limit = int(limit.Load())
		return current, nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dialer := newDefaultOpenAIWSClientDialer()
	dial := func() (openAIWSClientConn, error) {
		conn, _, _, err := dialOpenAIWSViaProxy(ctx, dialer, testLiteWSProxyTarget, nil, route, resolve)
		return conn, err
	}
	first, err := dial()
	require.NoError(t, err)
	defer first.Close()
	second, err := dial()
	require.NoError(t, err)
	defer second.Close()
	setLimit := func(value int64) {
		unlock, err := LockLiteProxyWSCapacityUpdate(ctx, route.id)
		require.NoError(t, err)
		limit.Store(value)
		unlock()
	}
	setLimit(1)
	_, err = dial()
	require.ErrorIs(t, err, errLiteProxyWSAtCapacity)
	require.Equal(t, 2, liteWSActive(route.id), "lowering never disconnects existing sockets")
	require.NoError(t, first.WriteJSON(ctx, "still connected"))
	_, err = first.ReadMessage(ctx)
	require.NoError(t, err)
	closeLiteWS(t, first)
	_, err = dial()
	require.ErrorIs(t, err, errLiteProxyWSAtCapacity, "new sockets remain blocked at the new limit")
	closeLiteWS(t, second)

	setLimit(4)
	var group sync.WaitGroup
	type result struct {
		conn openAIWSClientConn
		err  error
	}
	outcomes := make(chan result, 24)
	for range cap(outcomes) {
		group.Go(func() {
			conn, err := dial()
			outcomes <- result{conn, err}
		})
	}
	group.Wait()
	close(outcomes)
	var successes []openAIWSClientConn
	for result := range outcomes {
		if result.err != nil {
			require.ErrorIs(t, result.err, errLiteProxyWSAtCapacity)
			continue
		}
		successes = append(successes, result.conn)
		t.Cleanup(func() { closeLiteWS(t, result.conn) })
	}
	require.Len(t, successes, 4)
	require.EqualValues(t, 6, handshakes.Load())
	require.Equal(t, 4, liteWSActive(route.id))
}

func TestLiteProxyWSDialReleaseOnDialErrorAndPeerClose(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			http.Error(w, "synthetic failure", http.StatusBadGateway)
			return
		}
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = conn.Close(coderws.StatusNormalClosure, "")
	}))
	t.Cleanup(server.Close)
	route := liteWSProxyTestRoute(t, 89004, server.URL, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dialer := newDefaultOpenAIWSClientDialer()
	_, status, _, err := dialOpenAIWSViaProxy(ctx, dialer, testLiteWSProxyTarget, nil, route, nil)
	require.Error(t, err)
	require.Equal(t, http.StatusBadGateway, status)
	require.Zero(t, liteWSActive(route.id))
	conn, _, _, err := dialOpenAIWSViaProxy(ctx, dialer, testLiteWSProxyTarget, nil, route, nil)
	require.NoError(t, err)
	defer conn.Close()
	_, err = conn.ReadMessage(ctx)
	require.Equal(t, coderws.StatusNormalClosure, coderws.CloseStatus(err))
	require.Eventually(t, func() bool { return liteWSActive(route.id) == 0 }, time.Second, 10*time.Millisecond)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	unused := route
	unused.url = "http://" + listener.Addr().String()
	require.NoError(t, listener.Close())
	_, _, _, err = dialOpenAIWSViaProxy(ctx, dialer, testLiteWSProxyTarget, nil, unused, nil)
	require.Error(t, err)
	require.NotErrorIs(t, err, errLiteProxyWSAtCapacity)
	require.Zero(t, liteWSActive(route.id))
}

func TestLiteProxyWSResolverRetainsConfiguredRouteAndNodeIdentity(t *testing.T) {
	proxy, handshakes := acceptingLiteWSProxy(t)
	u, err := url.Parse(proxy)
	require.NoError(t, err)
	port, err := strconv.Atoi(u.Port())
	require.NoError(t, err)
	fixed := &Proxy{ID: 89005, Protocol: "http", Host: u.Hostname(), Port: port, Status: StatusActive, MaxWSConnections: 1}
	repo := &liteProxyResolverStub{node: fixed}
	account := &Account{ID: 17}
	dialer := newDefaultOpenAIWSClientDialer()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, _, _, err := dialLiteAccountWS(ctx, dialer, testLiteWSProxyTarget, nil, repo, account)
	require.NoError(t, err)
	defer closeLiteWS(t, conn)
	_, _, _, err = dialLiteAccountWS(ctx, dialer, testLiteWSProxyTarget, nil, repo, &Account{ID: 19})
	require.ErrorIs(t, err, errLiteProxyWSAtCapacity)
	route, err := liteWSProxyResolver(repo, account)(ctx)
	require.NoError(t, err)
	for _, next := range []openAIWSProxyRoute{{}, {id: route.id + 1, url: route.url}} {
		_, _, _, err := dialOpenAIWSViaProxy(ctx, dialer, testLiteWSProxyTarget, nil, route, func(context.Context) (openAIWSProxyRoute, error) {
			return next, nil
		})
		require.ErrorIs(t, err, ErrLiteProxyChanged)
	}
	require.EqualValues(t, 1, handshakes.Load())
	edited := route
	edited.url = route.url + "/updated"
	_, _, _, err = dialOpenAIWSViaProxy(ctx, dialer, testLiteWSProxyTarget, nil, edited, nil)
	require.ErrorIs(t, err, errLiteProxyWSAtCapacity, "changing the endpoint cannot shed an open slot owned by the same node")

	// A separately configured node at the same address retains its own budget.
	other := liteWSProxyTestRoute(t, route.id+1, route.url, 1)
	independent, _, _, err := dialOpenAIWSViaProxy(ctx, dialer, testLiteWSProxyTarget, nil, other, nil)
	require.NoError(t, err)
	defer closeLiteWS(t, independent)
	require.EqualValues(t, 2, handshakes.Load())
	require.Equal(t, 1, liteWSActive(route.id))
	require.Equal(t, 1, liteWSActive(other.id))
}
