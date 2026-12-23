package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Keep the expected wire contract independent of the production catalog.
var expectedProcurementSlugs = []string{
	"chatgpt-plus", "chatgpt-plus-recharge", "chatgpt-pro-5x", "chatgpt-pro-20x",
	"chatgpt-pro-5x-account", "chatgpt-pro-20x-account", "openai-phone-verification",
}

type offerTransport func(*http.Request) (*http.Response, error)

func (fn offerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestProcurementOffers(t *testing.T) {
	t.Setenv("LITE_PRICEAI_PROXY", "")
	h := NewWorkspaceHandler(nil, nil, nil, nil)
	calls := 0
	h.offers.client.Transport = offerTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		require.Equal(t, "https://priceai.cc", r.URL.Scheme+"://"+r.URL.Host)
		if r.URL.Path == "/api/products/openai-phone-verification/offers" {
			require.Equal(t, "limit=30&offset=0&collectors=third_party", r.URL.RawQuery)
			body := `{"offers":[{"id":"phone","sourceId":"s1","price":1}],"total":1}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		}
		require.Equal(t, "/api/products/chatgpt-plus/offers", r.URL.Path)
		require.Equal(t, "account_unverified", r.URL.Query().Get("tags"))
		require.Equal(t, "third_party", r.URL.Query().Get("collectors"))
		require.Equal(t, "30", r.URL.Query().Get("limit"))
		require.Contains(t, r.UserAgent(), "Sub2API-Lite")
		require.Empty(t, r.Header.Get("Authorization"))
		require.Empty(t, r.Header.Get("Cookie"))
		if r.URL.Query().Get("offset") == "30" {
			return &http.Response{StatusCode: 429, Body: http.NoBody, Header: http.Header{"Retry-After": {"120"}}}, nil
		}
		body := `{"offers":[{"id":"one","sourceId":"s1","price":3.8,"stockCount":null,"private":"unused"}],"total":70,"limited":true}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	get := func(query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/procurement/offers"+query, nil)
		c.Request.Header.Set("Authorization", "local-only")
		c.Request.Header.Set("Cookie", "session=local")
		h.ProcurementOffers(c)
		return w
	}
	for _, offset := range []string{"-30", "abc", "3"} {
		require.Equal(t, 400, get("?offset="+offset).Code)
	}
	page := get("?tags=other&collectors=all&limit=200")
	require.Equal(t, 200, page.Code)
	require.Contains(t, page.Body.String(), `"sourceId":"s1"`)
	require.Contains(t, page.Body.String(), `"stockCount":null`)
	require.NotContains(t, page.Body.String(), "unused")
	require.Equal(t, 400, get("?product=unknown").Code)
	phone := get("?product=openai-phone-verification&tags=account_unverified")
	require.Equal(t, 200, phone.Code)
	require.Contains(t, phone.Body.String(), `"id":"phone"`)
	require.Equal(t, page.Body.String(), get("?product=chatgpt-plus&offset=0").Body.String())
	require.Equal(t, phone.Body.String(), get("?product=openai-phone-verification").Body.String())
	require.Equal(t, 2, calls)
	require.Equal(t, 429, get("?offset=30").Code)
	require.Equal(t, 429, get("?offset=60").Code)
	require.Contains(t, get("").Body.String(), `"degraded":false`)
	h.offers.pages.Delete("chatgpt-plus:0")
	h.offers.pages.Delete("openai-phone-verification:0")
	fallback := get("")
	require.Equal(t, 200, fallback.Code)
	require.Contains(t, fallback.Body.String(), `"degraded":true`)
	require.Contains(t, fallback.Body.String(), `"id":"one"`)
	phoneFallback := get("?product=openai-phone-verification")
	require.Contains(t, phoneFallback.Body.String(), `"degraded":true`)
	require.Contains(t, phoneFallback.Body.String(), `"id":"phone"`)
	require.Equal(t, 3, calls)
}

type historyStub struct {
	merchantNamesStub
	since, until  time.Time
	product, link string
}

func (s *historyStub) MarketHistory(_ context.Context, product string, since, until time.Time) ([]service.MarketPoint, error) {
	s.product, s.link, s.since, s.until = product, "", since, until
	return []service.MarketPoint{}, nil
}

func (s *historyStub) PriceHistory(_ context.Context, product, link string, since, until time.Time) ([]service.PricePoint, error) {
	s.product, s.link, s.since, s.until = product, link, since, until
	return []service.PricePoint{}, nil
}

func TestProcurementHistoryRange(t *testing.T) {
	store := &historyStub{}
	h := NewWorkspaceHandler(nil, store, nil, nil)
	query := func(q string) int {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/procurement/history?product=chatgpt-plus&"+q, nil)
		h.ProcurementHistory(c)
		return w.Code
	}
	for _, q := range []string{"from=bad", "to=2026-10-31T16:00:00Z", "from=2026-10-31T16:00:00Z&to=2026-10-31T16:00:00Z", "from=2026-10-31T16:00:00Z&to=2026-09-30T16:00:00Z"} {
		require.Equal(t, http.StatusBadRequest, query(q))
	}
	for _, suffix := range []string{"", "&url=https://example.org/item"} {
		store.since, store.until = time.Time{}, time.Time{}
		require.Equal(t, http.StatusOK, query("from=2026-09-30T16:00:00.000Z&to=2026-10-31T16:00:00.000Z"+suffix))
		require.Equal(t, "2026-09-30T16:00:00Z", store.since.Format(time.RFC3339))
		require.Equal(t, "2026-10-31T16:00:00Z", store.until.Format(time.RFC3339))
	}
	require.Equal(t, "https://example.org/item", store.link)
	require.Equal(t, http.StatusOK, query("hours=6"))
	require.Equal(t, 6*time.Hour, store.until.Sub(store.since))
}

type quoteRecorder struct {
	service.ProcurementPrices
	saved  []string
	stocks []*int
}

func (r *quoteRecorder) RecordQuotes(ctx context.Context, product string, offset int, at time.Time, minutes int, quotes []service.PriceQuote) error {
	r.saved = append(r.saved, product+":"+quotes[0].URL)
	r.stocks = append(r.stocks, quotes[0].Stock)
	return nil
}

func TestProcurementSnapshots(t *testing.T) {
	t.Setenv("LITE_PRICEAI_PROXY", "")
	store := &quoteRecorder{}
	feed := newProcurementFeed(store)
	stock := "9"
	feed.client.Transport = offerTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"offers":[{"url":"https://example.com/1","price":3.5,"stockCount":` + stock + `}],"total":1}`))}, nil
	})
	ctx := context.Background()
	feed.refresh(ctx)
	require.Len(t, store.saved, len(expectedProcurementSlugs))
	for i, slug := range expectedProcurementSlugs {
		require.Equal(t, slug+":https://example.com/1", store.saved[i])
	}
	stock = "0"
	for _, force := range []bool{false, true} {
		_, err := feed.load(ctx, "chatgpt-plus", 0, force)
		require.NoError(t, err)
	}
	require.Len(t, store.saved, len(expectedProcurementSlugs)+1)
	require.Equal(t, 9, *store.stocks[0])
	require.Equal(t, 0, *store.stocks[len(expectedProcurementSlugs)])
	stock = "null"
	_, err := feed.load(ctx, "chatgpt-plus", 0, true)
	require.NoError(t, err)
	require.Len(t, store.saved, len(expectedProcurementSlugs)+2)
	require.Nil(t, store.stocks[len(expectedProcurementSlugs)+1])
}

func TestProcurementRetriesBeforeCacheFallback(t *testing.T) {
	t.Setenv("LITE_PRICEAI_PROXY", "")
	store := &quoteRecorder{}
	feed := newProcurementFeed(store)
	journal := &liteAuthJournalStub{}
	feed.journal = journal
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		feed.client.Transport = offerTransport(func(*http.Request) (*http.Response, error) {
			calls++
			switch calls {
			case 1:
				return nil, context.DeadlineExceeded
			case 2:
				body := `{"offers":[{"url":"https://example.com/1","price":3.5}],"total":1}`
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			default:
				return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
			}
		})
		ctx := context.Background()
		start := time.Now()
		page, err := feed.load(ctx, "chatgpt-plus", 0, true)
		require.NoError(t, err)
		require.False(t, page.Degraded)
		require.Equal(t, 2, calls)
		require.Equal(t, time.Second, time.Since(start))
		require.Len(t, store.saved, 1)
		require.Len(t, journal.events, 2)
		require.Equal(t, "timeout", journal.events[0].Reason)
		require.Equal(t, "retry", journal.events[0].Outcome)
		require.Equal(t, "ok", journal.events[1].Outcome)
		require.Equal(t, journal.events[0].Trace, journal.events[1].Trace)

		start = time.Now()
		fallback, err := feed.load(ctx, "chatgpt-plus", 0, true)
		require.NoError(t, err)
		require.True(t, fallback.Degraded)
		require.Equal(t, page.ObservedAt, fallback.ObservedAt)
		require.Equal(t, 6, calls)
		require.Equal(t, 3*time.Second, time.Since(start))
		require.Len(t, store.saved, 1)
		require.Len(t, journal.events, 6)
		for i, event := range journal.events[2:] {
			require.Equal(t, i+1, event.Info.Attempt)
			require.Equal(t, 503, event.Info.Status)
			require.Equal(t, []string{"retry", "retry", "retry", "failed"}[i], event.Outcome)
		}
	})
}

type merchantNamesStub struct {
	service.PersonalRepository
	quotes   []service.PriceQuote
	products []string
	ids      []string
	names    map[string]service.MerchantNameHistory
	err      error
}

func (s *merchantNamesStub) RecordQuotes(_ context.Context, product string, _ int, _ time.Time, _ int, quotes []service.PriceQuote) error {
	s.products = append(s.products, product)
	s.quotes = append(s.quotes, quotes...)
	return nil
}

func (s *merchantNamesStub) MerchantNames(_ context.Context, ids []string) (map[string]service.MerchantNameHistory, error) {
	s.ids = ids
	return s.names, s.err
}

func TestProcurementShopURL(t *testing.T) {
	offer := procurementOffer{SourceID: "ldxp-demo", URL: "https://example.org/1"}
	for _, link := range []string{"", "/shop/id", "http://example.org/shop/1", "javascript:alert(1)",
		"https://user@example.org/shop/1", "https://example.org/1?ref=shop", "https://example.org/goods/G2",
		"https://example.org/item/3", "https://example.org\\@other.example/shop/4", "https://example.org/" + strings.Repeat("x", 2048)} {
		offer.ShopURL = link
		require.Empty(t, procurementShopURL(offer), link)
	}
	offer.ShopURL = " https://pay.ldxp.cn/shop/demo "
	require.Equal(t, "https://pay.ldxp.cn/shop/demo", procurementShopURL(offer))
	offer.SourceID = ""
	require.Empty(t, procurementShopURL(offer))
}

func TestProcurementMerchantNames(t *testing.T) {
	t.Setenv("LITE_PRICEAI_PROXY", "")
	store := &merchantNamesStub{names: map[string]service.MerchantNameHistory{
		"shop": {Names: []string{"初名", "新名"}, Current: "新名"},
	}}
	h := NewWorkspaceHandler(nil, store, nil, nil)
	h.offers.client.Transport = offerTransport(func(*http.Request) (*http.Response, error) {
		body := `{"offers":[
			{"sourceId":" shop ","sourceStoreName":" 新名 ","sourceName":"login","url":"https://example.org/1","shopUrl":"https://example.org/shop/demo"},
			{"sourceId":"no-link","sourceStoreName":"无链接"},
			{"sourceStoreName":"无编号","url":"https://example.org/2","shopUrl":"https://example.org/shop/unknown"},
			{"sourceId":"no-name","sourceName":"login","url":"https://example.org/3"}
		],"total":4,"merchantNames":{"shop":{"names":["伪造"]}}}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	get := func() string {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/procurement/offers", nil)
		h.ProcurementOffers(c)
		require.Equal(t, http.StatusOK, w.Code)
		return w.Body.String()
	}
	body := get()
	require.Contains(t, body, `"shop":{"names":["初名","新名"],"current":"新名"}`)
	require.NotContains(t, body, "伪造")
	require.Equal(t, []string{"shop", "no-link", "no-name"}, store.ids)
	require.Len(t, store.quotes, 4)
	require.Equal(t, "shop", store.quotes[0].Merchant)
	require.Equal(t, "新名", store.quotes[0].StoreName)
	require.Equal(t, "https://example.org/shop/demo", store.quotes[0].ShopURL)
	require.Equal(t, "无链接", store.quotes[1].StoreName)
	require.Empty(t, store.quotes[2].StoreName)
	require.Empty(t, store.quotes[2].ShopURL)
	require.Empty(t, store.quotes[3].StoreName)

	// The listing is cached, but another product has since seen the original name again.
	store.names["shop"] = service.MerchantNameHistory{Names: []string{"初名", "新名"}, Current: "初名"}
	require.Contains(t, get(), `"current":"初名"`)
	store.names, store.err = nil, errors.New("read failed")
	body = get()
	require.Contains(t, body, `"namesFailed":true`)
	require.Contains(t, body, `"sourceId":"shop"`)
	require.NotContains(t, body, "伪造")
	require.Len(t, store.quotes, 4)
}

type procurementSettingsStub struct {
	service.PersonalRepository
	minutes int
}

func (s *procurementSettingsStub) ProcurementInterval(context.Context) (int, error) {
	return s.minutes, nil
}
func (s *procurementSettingsStub) SetProcurementInterval(_ context.Context, minutes int) error {
	s.minutes = minutes
	return nil
}

func TestProcurementIntervalSettings(t *testing.T) {
	t.Setenv("LITE_PRICEAI_PROXY", "")
	store := &procurementSettingsStub{minutes: 10}
	h := NewWorkspaceHandler(nil, store, nil, nil)
	require.Equal(t, 10*time.Minute, h.offers.interval())
	save := func(value string) int {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("PUT", "/procurement/settings", strings.NewReader(`{"interval_minutes":`+value+`}`))
		h.SetProcurementSettings(c)
		return w.Code
	}
	for _, invalid := range []string{"0", "-1", "1441", "1.5", "null"} {
		require.Equal(t, 400, save(invalid))
	}
	require.Equal(t, 10, store.minutes)
	require.Equal(t, 200, save("15"))
	require.Equal(t, 15*time.Minute, h.offers.interval())
	require.Len(t, h.offers.changed, 1)
	require.Equal(t, 200, save("1"))
	require.Equal(t, 1, store.minutes)
	require.Equal(t, time.Minute, h.offers.interval())
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/procurement/settings", nil)
	h.ProcurementSettings(c)
	require.Contains(t, w.Body.String(), `"interval_minutes":1`)
}

func TestProcurementSamplingLifecycle(t *testing.T) {
	t.Setenv("LITE_PRICEAI_PROXY", "")
	store := &procurementSettingsStub{minutes: 23}
	h := NewWorkspaceHandler(nil, store, nil, nil)
	synctest.Test(t, func(t *testing.T) {
		h.offers.changed = make(chan struct{}, 1)
		var calls atomic.Int32
		h.offers.client.Transport = offerTransport(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"offers":[],"total":0}`))}, nil
		})
		stop := h.StartProcurement()
		defer stop()
		synctest.Wait()
		require.Equal(t, 23*time.Minute, h.offers.interval())
		require.EqualValues(t, len(procurementCatalog), calls.Load())
		time.Sleep(23 * time.Minute)
		synctest.Wait()
		require.EqualValues(t, 2*len(procurementCatalog), calls.Load())

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("PUT", "/procurement/settings", strings.NewReader(`{"interval_minutes":1}`))
		h.SetProcurementSettings(c)
		require.Equal(t, 200, w.Code)
		synctest.Wait()
		time.Sleep(59 * time.Second)
		require.EqualValues(t, 2*len(procurementCatalog), calls.Load())
		time.Sleep(time.Second)
		synctest.Wait()
		require.EqualValues(t, 3*len(procurementCatalog), calls.Load())
	})
}

func TestProcurementCatalogAndPageIsolation(t *testing.T) {
	t.Setenv("LITE_PRICEAI_PROXY", "")
	store := &historyStub{}
	h := NewWorkspaceHandler(nil, store, nil, nil)
	journal := &liteAuthJournalStub{}
	h.offers.journal = journal
	var requests []string
	h.offers.client.Transport = offerTransport(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, http.MethodGet, req.Method)
		require.Equal(t, "https://priceai.cc", req.URL.Scheme+"://"+req.URL.Host)
		require.Empty(t, req.Header.Get("Authorization"))
		require.Empty(t, req.Header.Get("Cookie"))
		slug := strings.TrimSuffix(strings.TrimPrefix(req.URL.Path, "/api/products/"), "/offers")
		if slug == "gemini-pro-year" || slug == "gemini-ultra-5x" || slug == "gemini-ultra" {
			// This test verifies the seven legacy feeds. The mixed feeds get
			// separate filtering, refresh order and cursor assertions.
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"offers":[],"total":0}`))}, nil
		}
		require.Contains(t, expectedProcurementSlugs, slug)
		offset := req.URL.Query().Get("offset")
		tags := ""
		if slug == "chatgpt-plus" {
			tags = "&tags=account_unverified"
		}
		require.Equal(t, "/api/products/"+slug+"/offers?limit=30&offset="+offset+tags+"&collectors=third_party", req.URL.RequestURI())
		requests = append(requests, slug+":"+offset)
		body := fmt.Sprintf(`{"offers":[{"id":"%s:%s","price":9.5,"stockCount":4,
			"sourceId":"same-shop","sourceStoreName":"Demo","url":"https://example.invalid/item/1",
			"shopUrl":"https://example.invalid/shop/1"}],"total":301}`, slug, offset)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	router := gin.New()
	router.GET("/offers", h.ProcurementOffers)
	router.GET("/history", h.ProcurementHistory)
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "fixture")
		req.Header.Set("Cookie", "fixture")
		router.ServeHTTP(rec, req)
		return rec
	}
	for _, slug := range expectedProcurementSlugs {
		w := get("/offers?product=" + slug + "&tags=forged&collectors=all&limit=1")
		require.Equal(t, 200, w.Code)
		require.Contains(t, w.Body.String(), `"id":"`+slug+`:0"`)
		require.NotContains(t, w.Body.String(), `"nextOffset"`)
		for _, field := range []string{
			`"price":9.5`, `"stockCount":4`, `"sourceStoreName":"Demo"`,
			`"shopUrl":"https://example.invalid/shop/1"`, `"url":"https://example.invalid/item/1"`,
		} {
			require.Contains(t, w.Body.String(), field)
		}
		require.Equal(t, w.Body.String(), get("/offers?product="+slug).Body.String())
		require.Equal(t, 200, get("/history?hours=1&product="+slug).Code)
		require.Equal(t, slug, store.product)
		require.Empty(t, store.link)
		require.Equal(t, 200, get("/history?product="+slug+"&url=https://example.invalid/item/1").Code)
		require.Equal(t, slug, store.product)
		require.Equal(t, "https://example.invalid/item/1", store.link)
	}
	require.Len(t, requests, 7)
	require.Len(t, journal.events, 7)
	for i, slug := range expectedProcurementSlugs {
		require.Equal(t, slug, journal.events[i].Info.Source)
		require.Equal(t, "market_offers", journal.events[i].Step)
		require.Equal(t, "market", journal.events[i].Scope)
	}
	for _, bad := range []string{
		"", "phone", "account", "chatgpt-pro-20x%2Foffers", "chatgpt-plus%3Ftags%3Dother",
		"chatgpt-plus%3A0", "last%3Achatgpt-plus", "CHATGPT-PRO-5X",
	} {
		require.Equal(t, 400, get("/offers?product="+bad).Code)
		require.Equal(t, 400, get("/history?product="+bad).Code)
	}
	require.Equal(t, 400, get("/offers?product=chatgpt-pro-5x&offset=330").Code)
	require.Len(t, requests, 7)
	require.Len(t, journal.events, 7)

	// Only the two requested extension pages are eligible for the next sweep.
	require.Equal(t, 200, get("/offers?product=chatgpt-pro-20x&offset=300").Code)
	require.Equal(t, 200, get("/offers?product=chatgpt-plus-recharge&offset=30").Code)
	requests = nil
	h.offers.refresh(t.Context())
	var expected []string
	for _, slug := range expectedProcurementSlugs {
		expected = append(expected, slug+":0")
	}
	expected = append(expected, "chatgpt-plus-recharge:30", "chatgpt-pro-20x:300")
	require.Equal(t, expected, requests)
	eventsBeforeLimit := len(journal.events)
	h.offers.client.Transport = offerTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"120"}}, Body: http.NoBody}, nil
	})
	for _, key := range expected {
		slug, offset, _ := strings.Cut(key, ":")
		w := get("/offers?product=" + slug + "&offset=" + offset + "&refresh=1")
		require.Equal(t, 200, w.Code)
		require.Contains(t, w.Body.String(), `"id":"`+key+`"`)
		require.Contains(t, w.Body.String(), `"degraded":true`)
	}
	require.Equal(t, 429, get("/offers?product=chatgpt-pro-20x-account&offset=300").Code)
	require.Len(t, journal.events, eventsBeforeLimit+1)
	require.Equal(t, "throttled", journal.events[len(journal.events)-1].Reason)
}

func TestProcurementCoalescesSamePageAndStopsSweep(t *testing.T) {
	t.Setenv("LITE_PRICEAI_PROXY", "")
	feed := newProcurementFeed(nil)
	synctest.Test(t, func(t *testing.T) {
		hold := make(chan struct{})
		var calls atomic.Int32
		feed.client.Transport = offerTransport(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			<-hold
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"offers":[],"total":0}`))}, nil
		})
		errs := make(chan error, 8)
		for range 8 {
			go func() {
				_, err := feed.load(t.Context(), "chatgpt-pro-5x-account", 30, true)
				errs <- err
			}()
		}
		synctest.Wait()
		require.EqualValues(t, 1, calls.Load())
		close(hold)
		for range 8 {
			require.NoError(t, <-errs)
		}

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		calls.Store(0)
		feed.client.Transport = offerTransport(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			<-req.Context().Done()
			return nil, req.Context().Err()
		})
		done := make(chan struct{})
		go func() {
			defer close(done)
			feed.refresh(ctx)
		}()
		synctest.Wait()
		require.EqualValues(t, 1, calls.Load())
		cancel()
		<-done
		require.EqualValues(t, 1, calls.Load())
	})
}
