package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httpclient"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	cache "github.com/patrickmn/go-cache"
	"golang.org/x/sync/singleflight"
)

const (
	procurementPageSize       = 30
	procurementMaxOffset      = 300
	procurementMaxRetries     = 3
	procurementRetryDelay     = time.Second
	defaultProcurementMinutes = 10
)

type procurementProduct struct {
	slug         string // Stable Lite product for queries, cache, activity and history.
	tag          string
	geminiSource string // Mixed PriceAI product. Only filtered account offers may leave the decoder.
}

// The first product is the original default. The same ordered catalog gates
// offer requests, history lookups, activity sources and background sampling.
var procurementCatalog = [...]procurementProduct{
	{slug: "chatgpt-plus", tag: "account_unverified"},
	{slug: "chatgpt-plus-recharge"},
	{slug: "chatgpt-pro-5x"},
	{slug: "chatgpt-pro-20x"},
	{slug: "chatgpt-pro-5x-account"},
	{slug: "chatgpt-pro-20x-account"},
	{slug: "gemini-pro-account", geminiSource: geminiPro},
	{slug: "gemini-ultra-5x-account", geminiSource: geminiUltra5X},
	{slug: "gemini-ultra-20x-account", geminiSource: geminiUltra20X},
	{slug: "openai-phone-verification"},
}

func procurementProductBySlug(slug string) (procurementProduct, bool) {
	for _, product := range procurementCatalog {
		if product.slug == slug {
			return product, true
		}
	}
	return procurementProduct{}, false
}

func (p procurementProduct) endpoint(offset int) string {
	const format = "https://priceai.cc/api/products/%s/offers?limit=%d&offset=%d"
	if p.geminiSource != "" {
		endpoint := fmt.Sprintf(format, p.geminiSource, procurementPageSize, offset)
		return endpoint + "&q=" + url.QueryEscape("成品") + "&collector=third_party"
	}
	endpoint := fmt.Sprintf(format, p.slug, procurementPageSize, offset)
	if p.tag != "" {
		endpoint += "&tags=" + url.QueryEscape(p.tag)
	}
	return endpoint + "&collectors=third_party"
}

type procurementOffer struct {
	ID                string   `json:"id"`
	SourceID          string   `json:"sourceId"`
	SourceStoreName   string   `json:"sourceStoreName"`
	SourceName        string   `json:"sourceName"`
	SourceTitle       string   `json:"sourceTitle"`
	Price             *float64 `json:"price"`
	Currency          string   `json:"currency"`
	StockCount        *int     `json:"stockCount"`
	Status            string   `json:"status"`
	EffectiveStatus   string   `json:"effectiveStatus"`
	URL               string   `json:"url"`
	ShopURL           string   `json:"shopUrl"`
	SourceUpdatedAt   string   `json:"sourceUpdatedAt"`
	CapturedAt        string   `json:"capturedAt"`
	MinOrderQuantity  *int     `json:"minOrderQuantity"`
	PlatformSalesText string   `json:"platformSalesText"`
}

type procurementPage struct {
	nextOffset      *int               // Only set by the filtered Gemini decoder.
	IntervalMinutes int                `json:"intervalMinutes"`
	ObservedAt      time.Time          `json:"observedAt"`
	HistoryFailed   bool               `json:"historyFailed,omitempty"`
	Offers          []procurementOffer `json:"offers"`
	Total           int                `json:"total"`
	GeneratedAt     string             `json:"generatedAt"`
	Degraded        bool               `json:"degraded"`
}

// Keep local history out of the upstream decoder and the shared page cache.
// Another product or page may have recorded a new name since this page loaded.
type procurementOffersResponse struct {
	procurementPage
	*GeminiPageCursor
	MerchantNames map[string]service.MerchantNameHistory `json:"merchantNames,omitempty"`
	NamesFailed   bool                                   `json:"namesFailed,omitempty"`
}

type procurementFeed struct {
	minutes  atomic.Int64
	changed  chan struct{}
	history  service.ProcurementPrices
	journal  service.LiteActivityWriter
	client   *http.Client
	pages    *cache.Cache
	requests singleflight.Group
}

func newProcurementFeed(history service.ProcurementPrices) *procurementFeed {
	client, err := httpclient.GetClient(httpclient.Options{
		ProxyURL: os.Getenv("LITE_PRICEAI_PROXY"),
		Timeout:  12 * time.Second,
	})
	if err != nil {
		// A bad optional proxy should only affect the procurement page.
		return nil
	}
	feed := &procurementFeed{
		client: &http.Client{
			Transport: client.Transport, Timeout: client.Timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		history: history,
		pages:   cache.New(cache.NoExpiration, time.Minute),
		changed: make(chan struct{}, 1),
	}
	feed.minutes.Store(defaultProcurementMinutes)
	return feed
}

func (f *procurementFeed) interval() time.Duration {
	return time.Duration(f.minutes.Load()) * time.Minute
}

func (h *WorkspaceHandler) ProcurementSettings(c *gin.Context) {
	minutes, err := h.repo.ProcurementInterval(c.Request.Context())
	if err != nil {
		response.InternalError(c, "无法读取行情采集间隔")
		return
	}
	response.Success(c, gin.H{"interval_minutes": minutes})
}

func (h *WorkspaceHandler) SetProcurementSettings(c *gin.Context) {
	var input struct {
		Minutes int `json:"interval_minutes" binding:"min=1,max=1440"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.BadRequest(c, "采集间隔须为 1 到 1440 分钟的整数")
		return
	}
	if err := h.repo.SetProcurementInterval(c.Request.Context(), input.Minutes); err != nil {
		response.InternalError(c, "无法保存行情采集间隔")
		return
	}
	if f := h.offers; f != nil && f.minutes.Swap(int64(input.Minutes)) != int64(input.Minutes) {
		select {
		case f.changed <- struct{}{}:
		default:
		}
	}
	response.Success(c, input)
}

var errPriceLimited = errors.New("PriceAI rate limited")

func (h *WorkspaceHandler) ProcurementMerchants(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	merchants, err := h.repo.ProcurementMerchants(c.Request.Context(), "")
	if err != nil {
		response.InternalError(c, "无法读取商家名单")
		return
	}
	response.Success(c, merchants)
}

func (h *WorkspaceHandler) ProcurementOffers(c *gin.Context) {
	product := c.DefaultQuery("product", procurementCatalog[0].slug)
	item, ok := procurementProductBySlug(product)
	if !ok {
		response.BadRequest(c, "Invalid procurement product")
		return
	}
	offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if err != nil || offset < 0 || offset > procurementMaxOffset || offset%procurementPageSize != 0 {
		response.BadRequest(c, "Invalid offer offset")
		return
	}
	if h.offers == nil {
		response.Error(c, http.StatusServiceUnavailable, "Invalid LITE_PRICEAI_PROXY")
		return
	}

	key := procurementKey(product, offset)
	if offset > 0 && item.geminiSource == "" {
		h.offers.pages.Set("viewed:"+key, true, 24*time.Hour)
	}
	page, err := h.offers.load(c.Request.Context(), product, offset, c.Query("refresh") == "1")
	switch {
	case errors.Is(err, errPriceLimited):
		response.Error(c, http.StatusTooManyRequests, err.Error())
	case err != nil:
		response.Error(c, http.StatusBadGateway, "Unable to load PriceAI offers")
	default:
		result := procurementOffersResponse{procurementPage: *page}
		if item.geminiSource != "" {
			result.GeminiPageCursor = &GeminiPageCursor{NextOffset: page.nextOffset}
		}
		result.IntervalMinutes = int(h.offers.minutes.Load())
		ids := make([]string, 0, len(page.Offers))
		for _, offer := range page.Offers {
			if offer.SourceID != "" {
				ids = append(ids, offer.SourceID)
			}
		}
		if len(ids) > 0 && h.offers.history != nil {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
			defer cancel()
			result.MerchantNames, err = h.offers.history.MerchantNames(ctx, ids)
			if err != nil {
				result.NamesFailed = true
				log.Printf("[Procurement] merchant names: %v", err)
			}
		}
		response.Success(c, result)
	}
}

func procurementKey(product string, offset int) string {
	return product + ":" + strconv.Itoa(offset)
}

func (f *procurementFeed) cachedPage(key string) (*procurementPage, bool) {
	value, _ := f.pages.Get(key)
	page, ok := value.(*procurementPage)
	return page, ok && page != nil
}

func (f *procurementFeed) load(ctx context.Context, product string, offset int, force bool) (*procurementPage, error) {
	item, ok := procurementProductBySlug(product)
	if !ok {
		return nil, errors.New("invalid procurement product")
	}
	key := procurementKey(product, offset)
	if !force {
		if cached, ok := f.cachedPage(key); ok {
			return cached, nil
		}
	}
	page, err, _ := f.requests.Do(key, func() (any, error) {
		if !force {
			if cached, ok := f.cachedPage(key); ok {
				return cached, nil
			}
		}
		fresh, fetchErr := f.fetchWithRetry(ctx, item, offset)
		// A mixed first page can have no usable accounts. At most one
		// additional fetch supplies the first displayed market sample.
		if item.geminiSource != "" {
			if fetchErr == nil && offset == 0 && len(fresh.Offers) == 0 && !fresh.Degraded && fresh.nextOffset != nil {
				fresh, fetchErr = f.fetchWithRetry(ctx, item, *fresh.nextOffset)
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
		if fetchErr == nil {
			fresh.ObservedAt = time.Now().UTC().Truncate(time.Microsecond)
			if !fresh.Degraded {
				saved := time.Now()
				if err := f.record(ctx, product, offset, fresh); err != nil {
					service.RecordLiteActivity(f.journal, service.LiteActivity{Scope: "market", Step: "market_trend", Outcome: "failed", Reason: "storage", Info: service.LiteActivityInfo{Source: product, Offset: offset, DurationMS: time.Since(saved).Milliseconds()}})
					fresh.HistoryFailed = true
					log.Printf("[Procurement] record %s: %v", key, err)
				}
				f.pages.Set(key, fresh, f.interval()+15*time.Second)
				f.pages.Set("last:"+key, fresh, 3*f.interval())
			} else {
				f.pages.Set(key, fresh, time.Minute)
			}
			return fresh, nil
		}
		if last, ok := f.cachedPage("last:" + key); ok {
			fallback := *last
			fallback.Degraded = true
			f.pages.Set(key, &fallback, time.Minute)
			return &fallback, nil
		}
		return nil, fetchErr
	})
	if err != nil {
		return nil, err
	}
	result, ok := page.(*procurementPage)
	if !ok || result == nil {
		return nil, fmt.Errorf("missing procurement page")
	}
	return result, nil
}

// Only the catalog's public shop link belongs to the merchant. A product URL
// identifies a single listing and must never stand in for a missing homepage.
func procurementShopURL(o procurementOffer) string {
	link := strings.TrimSpace(o.ShopURL)
	if o.SourceID == "" || strings.HasPrefix(o.SourceID, "unconfirmed-") || link == "" || len(link) > 2048 {
		return ""
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.Contains(link, "\\") {
		return ""
	}
	path := strings.ToLower(u.Path)
	if strings.HasPrefix(path, "/goods/") || strings.HasPrefix(path, "/item/") {
		return ""
	}
	if product, err := url.Parse(o.URL); err == nil && strings.EqualFold(u.Host, product.Host) && u.Path == product.Path {
		return ""
	}
	return link
}

func (f *procurementFeed) record(ctx context.Context, product string, offset int, page *procurementPage) error {
	if f.history == nil {
		return nil
	}
	quotes := make([]service.PriceQuote, 0, len(page.Offers))
	for _, o := range page.Offers {
		// SourceName can be the operator's login or phone number. Only
		// associate public store names with stable, non-fallback IDs.
		merchant := o.SourceID
		storeName := strings.TrimSpace(o.SourceStoreName)
		if merchant == "" {
			merchant = o.URL
			storeName = ""
		}
		shopURL := procurementShopURL(o)
		if o.URL == "" && storeName == "" && shopURL == "" {
			continue
		}
		if o.StockCount != nil && *o.StockCount < 0 {
			o.StockCount = nil
		}
		available := o.EffectiveStatus == "available" || (o.EffectiveStatus == "" && (o.Status == "in_stock" || o.Status == "low_stock"))
		available = available && o.Status != "out_of_stock" && (o.StockCount == nil || *o.StockCount > 0)
		if o.MinOrderQuantity != nil && o.StockCount != nil && *o.StockCount < *o.MinOrderQuantity {
			available = false
		}
		quotes = append(quotes, service.PriceQuote{URL: o.URL, ShopURL: shopURL, Merchant: merchant, StoreName: storeName, Price: o.Price,
			Currency: o.Currency, Stock: o.StockCount, Available: available})
	}
	if len(quotes) == 0 {
		return nil
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	return f.history.RecordQuotes(saveCtx, product, offset, page.ObservedAt, int(f.minutes.Load()), quotes)
}

// Start after Wire has successfully built the application. A single worker
// services the entire catalog and stops before the shared database is closed.
func (h *WorkspaceHandler) StartProcurement() func() {
	if h == nil || h.offers == nil || h.offers.history == nil {
		return func() {}
	}
	f := h.offers
	configCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	minutes, err := f.history.ProcurementInterval(configCtx)
	stop()
	if err == nil && minutes >= 1 && minutes <= 1440 {
		f.minutes.Store(int64(minutes))
	} else {
		log.Printf("[Procurement] using default interval: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(f.interval())
		defer ticker.Stop()
		f.refresh(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-f.changed:
				ticker.Reset(f.interval())
			case <-ticker.C:
				f.refresh(ctx)
			}
		}
	}()
	return func() { cancel(); <-done }
}

func (f *procurementFeed) refresh(ctx context.Context) {
	// Finish the existing seven feeds and viewed pages before sampling the mixed catalogs.
	for offset := 0; offset <= procurementMaxOffset; offset += procurementPageSize {
		for _, item := range procurementCatalog {
			if item.geminiSource != "" {
				continue
			}
			product := item.slug
			if ctx.Err() != nil {
				return
			}
			if offset > 0 {
				if _, viewed := f.pages.Get("viewed:" + procurementKey(product, offset)); !viewed {
					continue
				}
			}
			if _, err := f.load(ctx, product, offset, true); err != nil && ctx.Err() == nil {
				log.Printf("[Procurement] refresh %s page %d: %v", product, offset, err)
			}
		}
	}
	// Gemini extension pages are strictly on demand, even after viewing.
	for _, item := range procurementCatalog {
		if item.geminiSource == "" || ctx.Err() != nil {
			continue
		}
		if _, err := f.load(ctx, item.slug, 0, true); err != nil && ctx.Err() == nil {
			log.Printf("[Procurement] refresh %s page 0: %v", item.slug, err)
		}
	}
}

func (h *WorkspaceHandler) ProcurementHistory(c *gin.Context) {
	product := c.Query("product")
	if _, ok := procurementProductBySlug(product); !ok {
		response.BadRequest(c, "Invalid procurement product")
		return
	}
	until := time.Now()
	since := until.Add(-7 * 24 * time.Hour)
	if c.Query("from") != "" || c.Query("to") != "" {
		start, es := time.Parse(time.RFC3339, c.Query("from"))
		end, ee := time.Parse(time.RFC3339, c.Query("to"))
		if es != nil || ee != nil || !start.Before(end) {
			response.BadRequest(c, "Invalid history range")
			return
		}
		since, until = start, end
	} else if raw := c.Query("hours"); raw != "" {
		hours, _ := strconv.Atoi(raw)
		if hours != 1 && hours != 6 && hours != 24 && hours != 168 {
			response.BadRequest(c, "Invalid history range")
			return
		}
		since = until.Add(-time.Duration(hours) * time.Hour)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()
	var result any
	var err error
	if link := c.Query("url"); link != "" {
		result, err = h.repo.PriceHistory(ctx, product, link, since, until)
	} else {
		result, err = h.repo.MarketHistory(ctx, product, since, until)
	}
	if err != nil {
		log.Printf("[Procurement] history: %v", err)
		response.InternalError(c, "Unable to read price history")
		return
	}
	response.Success(c, result)
}

// Retry inside the shared page request, before consulting the last good snapshot.
func (f *procurementFeed) fetchWithRetry(ctx context.Context, item procurementProduct, offset int) (*procurementPage, error) {
	product := item.slug
	trace := uuid.NewString()
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, limited := f.pages.Get("limited"); limited {
			return nil, errPriceLimited
		}
		start := time.Now()
		page, err := f.fetch(ctx, item, offset)
		a := service.LiteActivity{
			Trace: trace, Scope: "market", Step: "market_offers", Outcome: "ok",
			Info: service.LiteActivityInfo{Source: product, Offset: offset, Attempt: attempt, DurationMS: time.Since(start).Milliseconds()},
		}
		retry := false
		switch {
		case errors.Is(err, errPriceLimited):
			a.Outcome, a.Reason, a.Info.Status = "failed", "throttled", http.StatusTooManyRequests
		case err != nil:
			a.Failure(err, "upstream")
			retry = item.geminiSource == "" && attempt <= procurementMaxRetries && ctx.Err() == nil && !errors.Is(err, context.Canceled)
			if retry {
				a.Outcome, a.Info.RetryMS = "retry", procurementRetryDelay.Milliseconds()
			}
		case page.Degraded:
			a.Outcome, a.Reason = "attention", "partial_feed"
		}
		service.RecordLiteActivity(f.journal, a)
		if !retry {
			return page, err
		}
		if !sleepWithContext(ctx, procurementRetryDelay) {
			return nil, ctx.Err()
		}
	}
}

// Only the fixed catalog URL is sent upstream, without console credentials.
func (f *procurementFeed) fetch(ctx context.Context, item procurementProduct, offset int) (*procurementPage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, item.endpoint(offset), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Sub2API-Lite/0.2.30 (personal price tracker)")
	res, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusTooManyRequests {
		wait := time.Minute
		retry := res.Header.Get("Retry-After")
		if seconds, err := strconv.ParseInt(retry, 10, 32); err == nil && seconds > 0 {
			wait = time.Duration(seconds) * time.Second
		} else if until, err := http.ParseTime(retry); err == nil && until.After(time.Now()) {
			wait = time.Until(until)
		}
		f.pages.Set("limited", true, wait)
		return nil, errPriceLimited
	}
	if res.StatusCode != http.StatusOK {
		return nil, infraerrors.Newf(res.StatusCode, "", "PriceAI HTTP %d", res.StatusCode)
	}
	decoder := json.NewDecoder(io.LimitReader(res.Body, 2<<20))
	if item.geminiSource != "" {
		return decodeGeminiOffers(decoder, item.geminiSource, offset)
	}
	var page procurementPage
	if err := decoder.Decode(&page); err != nil {
		return nil, err
	}
	if page.Offers == nil || len(page.Offers) > procurementPageSize || page.Total < 0 {
		return nil, errors.New("invalid PriceAI page")
	}
	for i := range page.Offers {
		page.Offers[i].SourceID = strings.TrimSpace(page.Offers[i].SourceID)
	}
	return &page, nil
}
