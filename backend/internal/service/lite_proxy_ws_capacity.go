package service

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
)

var errLiteProxyWSAtCapacity = errors.New("proxy WebSocket connection limit reached")

type openAIWSProxyRoute struct {
	id    int64
	url   string
	limit int
}

type openAIWSProxyResolver func(context.Context) (openAIWSProxyRoute, error)

func liteWSProxyResolver(repo any, account *Account) openAIWSProxyResolver {
	return func(ctx context.Context) (openAIWSProxyRoute, error) {
		proxy, err := resolveLiteAccountProxy(ctx, repo, account)
		if err != nil || proxy == nil {
			return openAIWSProxyRoute{}, err
		}
		if proxy.ID <= 0 || proxy.MaxWSConnections < 0 || proxy.MaxWSConnections > 1000 {
			return openAIWSProxyRoute{}, ErrLiteProxyUnavailable
		}
		return openAIWSProxyRoute{id: proxy.ID, url: proxy.URL(), limit: proxy.MaxWSConnections}, nil
	}
}

func (r openAIWSProxyRoute) sameEndpoint(other openAIWSProxyRoute) bool {
	return r.id == other.id && r.url == other.url
}

var processLiteProxyWS = liteProxyWSCapacity{nodes: make(map[int64]*liteProxyWSNode)}

type liteProxyWSCapacity struct {
	mu    sync.Mutex
	nodes map[int64]*liteProxyWSNode
}

type liteProxyWSNode struct {
	admission chan struct{}
	waiters   int
	active    int
}

// Admission serializes an authoritative limit read/reservation with a limit
// update's commit. It never spans a TCP dial or a WebSocket's lifetime.
func (c *liteProxyWSCapacity) enter(ctx context.Context, id int64) (*liteProxyWSNode, func(), error) {
	c.mu.Lock()
	node := c.nodes[id]
	if node == nil {
		node = &liteProxyWSNode{admission: make(chan struct{}, 1)}
		c.nodes[id] = node
	}
	node.waiters++
	c.mu.Unlock()

	drop := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		node.waiters--
		c.removeIdle(id, node)
	}
	select {
	case <-ctx.Done():
		drop()
		return nil, nil, ctx.Err()
	case node.admission <- struct{}{}:
	}
	exit := func() {
		<-node.admission
		drop()
	}
	if err := ctx.Err(); err != nil {
		exit()
		return nil, nil, err
	}
	return node, exit, nil
}

func (c *liteProxyWSCapacity) removeIdle(id int64, node *liteProxyWSNode) {
	if node.active == 0 && node.waiters == 0 {
		delete(c.nodes, id)
	}
}

// LockLiteProxyWSCapacityUpdate orders a limit edit against admissions in this
// process. Take it before opening the write transaction and release at commit.
func LockLiteProxyWSCapacityUpdate(ctx context.Context, id int64) (func(), error) {
	_, exit, err := processLiteProxyWS.enter(ctx, id)
	return exit, err
}

func (c *liteProxyWSCapacity) reserve(ctx context.Context, route openAIWSProxyRoute, resolve openAIWSProxyResolver) (func(), error) {
	node, exit, err := c.enter(ctx, route.id)
	if err != nil {
		return nil, err
	}
	defer exit()
	// Never trust a pool/prewarm snapshot for the mutable limit or endpoint.
	if resolve != nil {
		current, err := resolve(ctx)
		if err != nil {
			return nil, err
		}
		if !route.sameEndpoint(current) {
			return nil, ErrLiteProxyChanged
		}
		route.limit = current.limit
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if route.limit > 0 && node.active >= route.limit {
		return nil, errLiteProxyWSAtCapacity
	}
	node.active++
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		node.active--
		c.removeIdle(route.id, node)
	}, nil
}

type liteProxyWSAttemptKey struct{}

// net/http may continue a detached connection attempt after cancellation.
// Keep its sockets owned by the attempt until the WebSocket handshake succeeds.
type liteProxyWSAttempt struct {
	ctx     context.Context
	route   openAIWSProxyRoute
	resolve openAIWSProxyResolver

	mu       sync.Mutex
	finished bool
	sockets  []*liteProxyWSSocket
}

func (a *liteProxyWSAttempt) attach(socket *liteProxyWSSocket) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.finished || a.ctx.Err() != nil {
		return false
	}
	a.sockets = append(a.sockets, socket)
	return true
}

func (a *liteProxyWSAttempt) finish(upgraded bool) {
	a.mu.Lock()
	a.finished = true
	sockets := a.sockets
	a.sockets = nil
	a.mu.Unlock()
	if !upgraded {
		for _, socket := range sockets {
			_ = socket.Close()
		}
	}
}

func dialOpenAIWSViaProxy(
	ctx context.Context, dialer openAIWSClientDialer, target string, headers http.Header,
	route openAIWSProxyRoute, resolve openAIWSProxyResolver,
) (openAIWSClientConn, int, http.Header, error) {
	_, tracked := dialer.(*coderOpenAIWSClientDialer)
	if route.id == 0 || !tracked {
		if resolve != nil {
			current, err := resolve(ctx)
			if err != nil {
				return nil, 0, nil, err
			}
			if !route.sameEndpoint(current) {
				return nil, 0, nil, ErrLiteProxyChanged
			}
			route = current
		}
		if route.limit > 0 {
			return nil, 0, nil, ErrLiteProxyUnavailable
		}
		return dialer.Dial(ctx, target, headers, route.url)
	}
	if route.url == "" {
		return nil, 0, nil, ErrLiteProxyUnavailable
	}
	attempt := &liteProxyWSAttempt{ctx: ctx, route: route, resolve: resolve}
	upgraded := false
	defer func() { attempt.finish(upgraded) }()
	conn, status, response, err := dialer.Dial(context.WithValue(ctx, liteProxyWSAttemptKey{}, attempt),
		target, headers, route.url)
	if err == nil && conn != nil {
		if err := ctx.Err(); err != nil {
			if force, ok := conn.(openAIWSForceCloser); ok {
				_ = force.CloseNow()
			}
			return nil, 0, nil, err
		}
		upgraded = true
	}
	return conn, status, response, err
}

func liteProxyWSCapacityClose(c *gin.Context, err error) error {
	MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalPolicyDenied)
	return NewOpenAIWSClientCloseError(coderws.StatusTryAgainLater, errLiteProxyWSAtCapacity.Error(), err)
}

func dialLiteAccountWS(ctx context.Context, dialer openAIWSClientDialer, target string, headers http.Header,
	repo any, account *Account,
) (openAIWSClientConn, int, http.Header, error) {
	resolve := liteWSProxyResolver(repo, account)
	route, err := resolve(ctx)
	if err != nil {
		return nil, 0, nil, err
	}
	return dialOpenAIWSViaProxy(ctx, dialer, target, headers, route, resolve)
}

func dialLiteProxyWSSocket(ctx context.Context, network, address string) (net.Conn, error) {
	attempt, _ := ctx.Value(liteProxyWSAttemptKey{}).(*liteProxyWSAttempt)
	if attempt == nil {
		return nil, ErrLiteProxyUnavailable
	}
	dialCtx, cancel := context.WithCancel(attempt.ctx)
	stop := context.AfterFunc(ctx, cancel)
	defer func() {
		stop()
		cancel()
	}()
	release, err := processLiteProxyWS.reserve(dialCtx, attempt.route, attempt.resolve)
	if err != nil {
		return nil, err
	}
	// IPv4/IPv6 fallback must not open two simultaneous sockets for one slot.
	dialer := net.Dialer{FallbackDelay: -1}
	conn, err := dialer.DialContext(dialCtx, network, address)
	if err != nil {
		release()
		return nil, err
	}
	socket := &liteProxyWSSocket{Conn: conn, release: release}
	if !attempt.attach(socket) {
		_ = socket.Close()
		return nil, context.Canceled
	}
	return socket, nil
}

type liteProxyWSSocket struct {
	net.Conn
	once    sync.Once
	err     error
	release func()
}

func (c *liteProxyWSSocket) Close() error {
	c.once.Do(func() {
		c.err = c.Conn.Close()
		c.release()
	})
	return c.err
}
