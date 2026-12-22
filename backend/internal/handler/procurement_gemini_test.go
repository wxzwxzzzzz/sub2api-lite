package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const (
	geminiFiveKey   = "gemini-ultra-5x-account"
	geminiTwentyKey = "gemini-ultra-20x-account"
)

func TestProcurementGeminiEligibility(t *testing.T) {
	for _, tier := range []struct{ source, label, other string }{
		{"gemini-ultra-5x", "5×", "２０ Ｘ"},
		{"gemini-ultra", "２０ Ｘ", "5×"},
	} {
		t.Run(tier.source, func(t *testing.T) {
			title := "Gemini Ultra " + tier.label + " 成品号 "
			listing := geminiListing{
				procurementOffer: procurementOffer{SourceTitle: title + "有效期 31 天"},
				Product:          tier.source, FilterTags: []string{"delivery_account", "duration_month"},
			}
			require.True(t, listing.isAccount(tier.source))
			for _, suffix := range []string{"21天", "个人独立账号", "31天 月卡", "月号"} {
				item := listing
				item.SourceTitle = title + suffix
				require.True(t, item.isAccount(tier.source), suffix)
			}
			plain := listing
			plain.SourceTitle = "Google AI Ultra " + tier.label + " 成品 月卡"
			require.True(t, plain.isAccount(tier.source))
			plain.FilterTags = nil
			plain.SourceTitle = title + "独立账号"
			require.True(t, plain.isAccount(tier.source))
			for _, suffix := range []string{
				"家庭组", "家 庭－主号", "母 号", "主账户", "可组家庭", "可组5人", "家人组", "家人共享", "副账户", "家庭席位",
				"拼单", "拼组", "组员", "可加5人", "可拉人", "邀请", "拼車", "子账号", "用户共享", "限时出租", "合租", "席位",
				"家庭車位", "拉人", "母號", "子号", "拼团", "可邀5人", "团队", "１ 天", "日抛体验", "24小时体验", "试用",
				"官方代充", "代 充", "直充", "自充", "续费", "非成品", "非 成 品", "不是成品", "不提供成品", "开通服务", "激活码",
				"family plan", "Family", "sub-account", "SHARED", "seat", "team", "rental", "top-up", "trial", tier.other,
			} {
				item := listing
				item.SourceTitle = title + suffix
				require.False(t, item.isAccount(tier.source), suffix)
			}
			for _, tag := range []string{"delivery_recharge", "gemini_ultra_official_recharge", "gemini_family",
				"pro_max_official_recharge", "delivery_unknown", "chatgpt_plus_recharge_official_direct",
				"family_share", "delivery_subscription", "代充", "家庭组", tier.other} {
				item := listing
				item.FilterTags = []string{"delivery_account", tag}
				require.False(t, item.isAccount(tier.source), tag)
				item.FilterTags = []string{"delivery_account"}
				item.Tags = []string{tag}
				require.False(t, item.isAccount(tier.source), tag)
			}
			for _, bad := range []string{"", "会员独享", "Google AI Ultra " + tier.label, "独享", "服务"} {
				item := listing
				item.SourceTitle = bad
				require.False(t, item.isAccount(tier.source), bad)
			}
			for _, wrong := range []string{"", "other", "gemini-ultra-20x", geminiFiveKey, geminiTwentyKey} {
				item := listing
				item.Product = wrong
				require.False(t, item.isAccount(tier.source))
			}
			listing.Hidden = true
			require.False(t, listing.isAccount(tier.source))
		})
	}
}

func mixedGeminiPage(t *testing.T, source string, next any, titles ...string) *http.Response {
	t.Helper()
	items := make([]map[string]any, 0, len(titles))
	for i, title := range titles {
		items = append(items, map[string]any{
			"id": fmt.Sprintf("item-%d", i), "canonicalProductId": source, "sourceTitle": title,
			"filterTags": []string{"delivery_account"}, "sourceId": fmt.Sprintf(" shop-%d ", i),
			"sourceStoreName": fmt.Sprintf("name-%d", i), "url": fmt.Sprintf("https://example.invalid/item/%d", i),
			"shopUrl":    fmt.Sprintf("https://example.invalid/store/%d", i),
			"stockCount": i + 3, "price": float64(100 + i), "currency": "CNY", "status": "in_stock",
		})
	}
	body, err := json.Marshal(map[string]any{"offers": items, "total": 320, "limited": true, "nextOffset": next})
	require.NoError(t, err)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(body)))}
}

func TestProcurementGeminiFirstMarketSample(t *testing.T) {
	t.Setenv("LITE_PRICEAI_PROXY", "")
	store := &merchantNamesStub{}
	h := NewWorkspaceHandler(nil, store, nil, nil)
	journal := &liteAuthJournalStub{}
	h.offers.journal = journal
	var offsets []int
	limited := false
	h.offers.client.Transport = offerTransport(func(req *http.Request) (*http.Response, error) {
		q := req.URL.Query()
		require.Equal(t, "https://priceai.cc/api/products/gemini-ultra-5x/offers", req.URL.Scheme+"://"+req.URL.Host+req.URL.Path)
		require.Equal(t, "成品", q.Get("q"))
		require.Equal(t, "third_party", q.Get("collector"))
		require.Equal(t, "30", q.Get("limit"))
		require.Len(t, q, 4)
		require.Empty(t, req.Header.Get("Cookie"))
		require.Empty(t, req.Header.Get("Authorization"))
		offset, err := strconv.Atoi(q.Get("offset"))
		require.NoError(t, err)
		offsets = append(offsets, offset)
		switch offset {
		case 0:
			return mixedGeminiPage(t, geminiUltra5X, 30, "非成品 代充", "5X 家庭成品号"), nil
		case 30:
			if limited {
				return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"120"}}, Body: http.NoBody}, nil
			}
			return mixedGeminiPage(t, geminiUltra5X, 60, "家庭组成品号", "Gemini 5× 成品号 31 天", "直充 5x"), nil
		case 60:
			return mixedGeminiPage(t, geminiUltra5X, nil, "5x 母号"), nil
		default:
			t.Fatalf("unexpected offset %d", offset)
			return nil, nil
		}
	})
	get := func(product, params string, want int) procurementOffersResponse {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/procurement/offers?product="+product+params, nil)
		h.ProcurementOffers(c)
		require.Equal(t, want, w.Code)
		var result struct{ Data procurementOffersResponse }
		if want == 200 {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			require.NotContains(t, w.Body.String(), "filterTags")
			require.NotContains(t, w.Body.String(), "家庭")
			require.NotContains(t, w.Body.String(), "代充")
			require.NotContains(t, w.Body.String(), "shop-0")
			require.NotContains(t, w.Body.String(), `"total":320`)
			require.Contains(t, w.Body.String(), `"nextOffset":`)
		}
		return result.Data
	}
	get("gemini-ultra", "", 400)
	get(geminiFiveKey, "&offset=31", 400)
	page := get(geminiFiveKey, "&q=forged&collector=all&tags=delivery_account", 200)
	require.Equal(t, []int{0, 30}, offsets)
	require.Len(t, page.Offers, 1)
	require.Equal(t, 1, page.Total)
	require.Equal(t, 60, *page.NextOffset)
	require.Equal(t, "shop-1", page.Offers[0].SourceID)
	require.Equal(t, []string{"shop-1"}, store.ids)
	require.Len(t, store.quotes, 1)
	require.Equal(t, "shop-1", store.quotes[0].Merchant)
	require.Equal(t, 4, *store.quotes[0].Stock)
	require.Equal(t, 101.0, *store.quotes[0].Price)
	require.True(t, store.quotes[0].Available)
	require.Len(t, journal.events, 2)
	for i, event := range journal.events {
		require.Equal(t, geminiFiveKey, event.Info.Source)
		require.Equal(t, 30*i, event.Info.Offset)
	}
	get(geminiFiveKey, "", 200)
	require.Len(t, offsets, 2)
	last := get(geminiFiveKey, "&offset=60", 200)
	require.NotNil(t, last.Offers)
	require.Empty(t, last.Offers)
	require.Zero(t, last.Total)
	require.Nil(t, last.NextOffset)
	require.Len(t, store.quotes, 1)

	limited = true
	stale := get(geminiFiveKey, "&refresh=1", 200)
	require.True(t, stale.Degraded)
	require.Equal(t, page.Offers, stale.Offers)
	require.Equal(t, page.ObservedAt, stale.ObservedAt)
	require.Equal(t, 60, *stale.NextOffset)
	get(geminiTwentyKey, "", 429)
	get(geminiFiveKey, "&offset=90", 429)
	require.Equal(t, []int{0, 30, 60, 0, 30}, offsets)
	_, until, ok := h.offers.pages.GetWithExpiration("limited")
	require.True(t, ok)
	require.Greater(t, time.Until(until), 100*time.Second)
	require.Len(t, store.quotes, 1)
}

func TestProcurementGeminiEmptyPageCursorAndCancellation(t *testing.T) {
	t.Setenv("LITE_PRICEAI_PROXY", "")
	store := &quoteRecorder{}
	feed := newProcurementFeed(store)
	calls := 0
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	feed.client.Transport = offerTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		require.Equal(t, "/api/products/gemini-ultra/offers", req.URL.Path)
		offset, err := strconv.Atoi(req.URL.Query().Get("offset"))
		require.NoError(t, err)
		if offset == 60 {
			return mixedGeminiPage(t, geminiUltra20X, 90, "20x 成品号 独享", "5x 成品号"), nil
		}
		return mixedGeminiPage(t, geminiUltra20X, offset+30, "代充", "20x 家庭主号 成品"), nil
	})
	first, err := feed.load(ctx, geminiTwentyKey, 0, false)
	require.NoError(t, err)
	require.Equal(t, 2, calls)
	require.Empty(t, first.Offers)
	require.Equal(t, 60, *first.nextOffset)
	require.Empty(t, store.saved)
	next, err := feed.load(ctx, geminiTwentyKey, *first.nextOffset, false)
	require.NoError(t, err)
	require.Len(t, next.Offers, 1)
	require.Equal(t, 90, *next.nextOffset)
	require.Equal(t, []string{geminiTwentyKey + ":https://example.invalid/item/0"}, store.saved)
	end, err := feed.load(ctx, geminiTwentyKey, 300, false)
	require.NoError(t, err)
	require.Nil(t, end.nextOffset)
	require.Equal(t, 4, calls)
	feed.client.Transport = offerTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		cancel()
		return mixedGeminiPage(t, geminiUltra20X, 30, "代充"), nil
	})
	_, err = feed.load(ctx, geminiTwentyKey, 0, true)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 5, calls)
	require.Len(t, store.saved, 1)
}

func TestProcurementGeminiAutomaticSampling(t *testing.T) {
	t.Setenv("LITE_PRICEAI_PROXY", "")
	var got []string
	for _, item := range procurementCatalog {
		got = append(got, item.slug)
	}
	require.Equal(t, []string{"chatgpt-plus", "chatgpt-plus-recharge", "chatgpt-pro-5x", "chatgpt-pro-20x",
		"chatgpt-pro-5x-account", "chatgpt-pro-20x-account", geminiFiveKey, geminiTwentyKey, "openai-phone-verification"}, got)
	feed := newProcurementFeed(nil)
	feed.pages.Set("viewed:"+procurementKey(geminiTwentyKey, 60), true, time.Hour)
	feed.pages.Set("viewed:"+procurementKey("chatgpt-plus", 30), true, time.Hour)
	var pages []string
	feed.client.Transport = offerTransport(func(req *http.Request) (*http.Response, error) {
		source := strings.TrimSuffix(strings.TrimPrefix(req.URL.Path, "/api/products/"), "/offers")
		pages = append(pages, source+":"+req.URL.Query().Get("offset"))
		return mixedGeminiPage(t, source, 30, "代充"), nil
	})
	feed.refresh(t.Context())
	var want []string
	for _, slug := range expectedProcurementSlugs {
		want = append(want, slug+":0")
	}
	want = append(want, "chatgpt-plus:30", "gemini-ultra-5x:0", "gemini-ultra-5x:30", "gemini-ultra:0", "gemini-ultra:30")
	require.Equal(t, want, pages)
}

func TestProcurementGeminiBadCursorAndUpstreamFailure(t *testing.T) {
	t.Setenv("LITE_PRICEAI_PROXY", "")
	store := &quoteRecorder{}
	feed := newProcurementFeed(store)
	var cursor any
	calls := 0
	feed.client.Transport = offerTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		return mixedGeminiPage(t, geminiUltra5X, cursor, "5× 家庭组 成品"), nil
	})
	for _, invalid := range []any{nil, -30, 0, 31, 60, 330} {
		cursor = invalid
		page, err := feed.load(t.Context(), geminiFiveKey, 0, true)
		require.NoError(t, err)
		require.Nil(t, page.nextOffset)
		require.Empty(t, page.Offers)
	}
	require.Equal(t, 6, calls)
	require.Empty(t, store.saved)

	feed.client.Transport = offerTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusBadGateway, Body: http.NoBody}, nil
	})
	_, err := feed.load(t.Context(), geminiTwentyKey, 0, true)
	require.Error(t, err)
	require.Equal(t, 7, calls)
	_, cached := feed.cachedPage(procurementKey(geminiTwentyKey, 0))
	require.False(t, cached)
	require.Empty(t, store.saved)
}
