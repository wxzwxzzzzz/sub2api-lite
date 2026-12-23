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
	geminiProKey    = "gemini-pro-account"
	geminiFiveKey   = "gemini-ultra-5x-account"
	geminiTwentyKey = "gemini-ultra-20x-account"
)

func TestProcurementGeminiProEligibility(t *testing.T) {
	const source = "gemini-pro-year"
	listing := geminiListing{
		procurementOffer: procurementOffer{SourceTitle: "Gemini Pro 个人成品号"},
		Product:          source, FilterTags: []string{"delivery_account"},
	}
	for _, title := range []string{
		"Gemini Pro 成品号 有效期 31天", "Google AI Pro 成品 年卡", "GeminiPro 个人成品账号 月卡",
		"谷歌 Gemini 3 Pro 独立账号", "Ｇｅｍｉｎｉ ＰＲＯ 完整账号", "Google AI Pro 成品 21 天",
		"Pro 年卡成品号", "GeminiPro 年卡成品号", "Gemini 3.1Pro 成品号", "Google AI Pro AI 会员成品号",
	} {
		item := listing
		item.SourceTitle = title
		require.True(t, item.isAccount(source), title)
	}
	explicit := listing
	explicit.FilterTags = nil
	require.True(t, explicit.isAccount(source))
	for _, bad := range []string{
		"", "Gemini Pro 独享", "Gemini Pro 年卡", "Google 普通成品号", "Gemini Ultra 成品号", "谷歌成品号",
		"Gemini 免费成品号", "Gemini Pro 仅凭证", "Gemini Pro 非成品号", "Gemini Pro 成品号家庭组",
		"Promotion 成品号", "Gemini Profile 成品号", "Proxy 成品号", "ＧｅｍｉｎｉＰｒｏｘｙ 成品号",
		"ChatGPT Pro 成品号", "Chat GPT Pro 年卡成品号", "Claude Pro 成品号", "Perplexity Pro 成品号",
	} {
		item := listing
		item.SourceTitle = bad
		require.False(t, item.isAccount(source), bad)
	}
	for _, conflict := range []string{
		"ＵＬＴＲＡ", "gemini_ultra", "5 ×", "２０倍", "x5", "Ultra 20X", "普通号", "谷歌普号",
		"普通账号", "白号", "未开通会员", "非Pro", "gemini_free_account", "gemini_plus", "account_normal",
		"家 庭", "可拉人", "母号", "合租", "共享", "1天", "日抛", "非成品", "代充", "自充", "直充",
		"gemini_family", "gemini_pro_recharge", "delivery_recharge", "delivery_code", "family_share",
		"chatgpt_pro", "openai_pro", "claude_pro", "仅密钥",
		"仅凭证", "仅卡密", "只发验证码", "仅提供密码", "仅Token", "cookie_only", "credential_only",
	} {
		item := listing
		item.SourceTitle += " " + conflict
		require.False(t, item.isAccount(source), "title: %s", conflict)
		item = listing
		item.FilterTags = []string{"delivery_account", conflict}
		require.False(t, item.isAccount(source), "filterTags: %s", conflict)
		item = listing
		item.Tags = []string{conflict}
		require.False(t, item.isAccount(source), "tags: %s", conflict)
	}
	for _, other := range []string{"", geminiProKey, "gemini-pro-recharge", "gemini-ultra", "gemini-ultra-5x"} {
		item := listing
		item.Product = other
		require.False(t, item.isAccount(source), other)
	}
}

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

func TestProcurementGeminiRentalTerms(t *testing.T) {
	for _, tier := range []struct{ source, title string }{
		{geminiPro, "Gemini Pro 成品账号"},
		{geminiUltra5X, "Gemini Ultra 5× 成品账号"},
		{geminiUltra20X, "Gemini Ultra 20× 成品账号"},
	} {
		t.Run(tier.source, func(t *testing.T) {
			listing := geminiListing{
				procurementOffer: procurementOffer{SourceTitle: tier.title},
				Product:          tier.source, FilterTags: []string{"delivery_account"},
			}
			for _, term := range []string{
				"只供出借", "按月借用", "借 出", "借號", "借账号", "到期须归还账号", "到期歸還", "短租",
				"lease only (30 days)", "leased", "ＬＥＡＳＩＮＧ", "lease-only", "account_lease", "sublease",
				"borrow for 30 days then return", "BORROWED", "borrowing", "lend", "lending only",
				"lent", "account on loan", "loaned", "rent", "rented", "renting", "rental_only",
				"accountRental", "accountrental", "account_rental", "account-rental", "ａｃｃｏｕｎｔＲｅｎｔａｌ",
				"rentalOnly", "rentalonly", "rental-only", "ＲＥＮＴＡＬＯＮＬＹ",
				"forRent, 30 days", "forrent", "for_rent", "for-rent", "ｆｏｒＲｅｎｔ", "r-e_n t",
				"accountLease", "accountlease", "account-lease", "ａｃｃｏｕｎｔＬｅａｓｅ",
				"leaseOnly", "leaseonly", "lease_only", "ＬｅａｓｅＯｎｌｙ", "leasingOnly",
				"loanOnly", "loanonly", "loan_only", "loan-only", "ＬＯＡＮＯＮＬＹ",
				"accountBorrow", "accountborrow", "account_borrow", "account-borrow", "ａｃｃｏｕｎｔＢｏｒｒｏｗ",
				"accountLending", "current rentalOnly", "please lease", "release_forRent", "blend loanOnly",
				"current_forRent", "cur-rent", "p_lease", "b-lend", "forRent", "rentOnly",
			} {
				item := listing
				item.SourceTitle += " | " + term
				require.False(t, item.isAccount(tier.source), "title: %s", term)
				item = listing
				item.FilterTags = []string{"delivery_account", term}
				require.False(t, item.isAccount(tier.source), "filterTags: %s", term)
				item = listing
				item.Tags = []string{term}
				require.False(t, item.isAccount(tier.source), "tags: %s", term)
			}
			for _, term := range []string{
				"月卡", "年卡", "21 天", "31天", "current subscription period", "ＲＥＬＥＡＳＥ", "please", "different", "blend",
				"new release", "current_different", "please release", "ＢＬＥＮＤ", "CURRENT", "excellent",
			} {
				item := listing
				item.SourceTitle += " " + term
				item.FilterTags = []string{"delivery_account", term}
				item.Tags = []string{term}
				require.True(t, item.isAccount(tier.source), term)
			}
		})
	}
}

func TestProcurementGeminiRentalExcludedFromMarketSample(t *testing.T) {
	t.Setenv("LITE_PRICEAI_PROXY", "")
	items := []map[string]any{
		{"sourceId": "lease", "price": 1, "sourceTitle": "Gemini Pro 成品账号 | lease only (30 days)"},
		{"sourceId": "loan", "price": 2, "sourceTitle": "Gemini Pro 成品账号 | 按月借用，到期归还"},
		{"sourceId": "filtered", "price": 3, "sourceTitle": "Gemini Pro 成品号", "filterTags": []string{"LEASING"}},
		{"sourceId": "tagged", "price": 4, "sourceTitle": "Gemini Pro 成品号", "tags": []string{"delivery_account", "lease-only"}},
		{"sourceId": "account", "price": 5, "sourceTitle": "Gemini Pro 成品号", "tags": []string{"delivery_account", "accountRental"}},
		{"sourceId": "only", "price": 6, "sourceTitle": "Gemini Pro 成品号", "filterTags": []string{"rentalOnly"}},
		{"sourceId": "for-rent", "price": 7, "sourceTitle": "Gemini Pro 成品号 | forRent, 30 days"},
		{"sourceId": "valid", "price": 31, "sourceTitle": "Gemini Pro 31 天成品号"},
	}
	for i, item := range items {
		item["canonicalProductId"] = geminiPro
		item["url"] = fmt.Sprintf("https://example.invalid/item/%d", i)
		item["currency"] = "CNY"
		item["status"] = "in_stock"
	}
	body, err := json.Marshal(map[string]any{"total": len(items), "offers": items})
	require.NoError(t, err)
	store := &merchantNamesStub{}
	h := NewWorkspaceHandler(nil, store, nil, nil)
	calls := 0
	h.offers.client.Transport = offerTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
	})
	for range 2 {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/offers?product="+geminiProKey, nil)
		h.ProcurementOffers(c)
		require.Equal(t, http.StatusOK, w.Code)
		var result struct{ Data procurementOffersResponse }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Equal(t, 1, result.Data.Total)
		require.Len(t, result.Data.Offers, 1)
		require.Equal(t, "valid", result.Data.Offers[0].SourceID)
		require.Equal(t, []string{"valid"}, store.ids)
	}
	require.Equal(t, 1, calls)
	require.Equal(t, []string{geminiProKey}, store.products)
	require.Len(t, store.quotes, 1)
	require.Equal(t, "valid", store.quotes[0].Merchant)
	require.True(t, store.quotes[0].Available)
	require.Equal(t, 31.0, *store.quotes[0].Price)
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

func TestProcurementGeminiProOffersAndHistory(t *testing.T) {
	t.Setenv("LITE_PRICEAI_PROXY", "")
	store := &historyStub{}
	h := NewWorkspaceHandler(nil, store, nil, nil)
	journal := &liteAuthJournalStub{}
	h.offers.journal = journal
	router := gin.New()
	router.GET("/offers", h.ProcurementOffers)
	router.GET("/history", h.ProcurementHistory)
	get := func(path string, status int) string {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, status, w.Code)
		return w.Body.String()
	}
	for _, external := range []string{"gemini-pro", "gemini-pro-year", "gemini-pro-recharge"} {
		get("/offers?product="+external, 400)
		get("/history?product="+external, 400)
	}

	var requests []string
	h.offers.client.Transport = offerTransport(func(req *http.Request) (*http.Response, error) {
		requests = append(requests, req.URL.Path)
		switch req.URL.Path {
		case "/api/products/gemini-ultra-5x/offers":
			return mixedGeminiPage(t, "gemini-ultra-5x", nil, "Gemini Ultra 5× 成品号"), nil
		case "/api/products/gemini-ultra/offers":
			return mixedGeminiPage(t, "gemini-ultra", nil, "Gemini Ultra 20× 成品号"), nil
		default:
			require.Equal(t, "https://priceai.cc/api/products/gemini-pro-year/offers?limit=30&offset=0&q=%E6%88%90%E5%93%81&collector=third_party", req.URL.String())
			return mixedGeminiPage(t, "gemini-pro-year", 30, "Gemini Pro 家庭组成品号", "Gemini Pro 成品号 31天",
				"Gemini Pro Ultra 成品号", "Gemini Pro 成品号 仅凭证", "Gemini Pro 成品号 代充"), nil
		}
	})
	five := get("/offers?product="+geminiFiveKey, 200)
	pro := get("/offers?product="+geminiProKey+"&q=all&tags=other&collector=all", 200)
	twenty := get("/offers?product="+geminiTwentyKey, 200)
	require.Contains(t, five, "Gemini Ultra 5×")
	require.Contains(t, twenty, "Gemini Ultra 20×")
	var result struct{ Data procurementOffersResponse }
	require.NoError(t, json.Unmarshal([]byte(pro), &result))
	require.Equal(t, 1, result.Data.Total)
	require.Equal(t, 30, *result.Data.NextOffset)
	require.Len(t, result.Data.Offers, 1)
	require.Equal(t, "Gemini Pro 成品号 31天", result.Data.Offers[0].SourceTitle)
	require.Equal(t, []string{geminiFiveKey, geminiProKey, geminiTwentyKey}, store.products)
	require.Len(t, store.quotes, 3)
	require.Equal(t, "shop-1", store.quotes[1].Merchant)
	require.Equal(t, 101.0, *store.quotes[1].Price)
	require.Equal(t, 4, *store.quotes[1].Stock)
	require.Len(t, journal.events, 3)
	require.Equal(t, geminiProKey, journal.events[1].Info.Source)
	require.Equal(t, pro, get("/offers?product="+geminiProKey, 200))
	require.Equal(t, five, get("/offers?product="+geminiFiveKey, 200))
	require.Equal(t, twenty, get("/offers?product="+geminiTwentyKey, 200))
	require.Len(t, requests, 3)
	for _, link := range []string{"", "https://example.invalid/item/1"} {
		get("/history?product="+geminiProKey+"&url="+link, 200)
		require.Equal(t, geminiProKey, store.product)
		require.Equal(t, link, store.link)
	}
	h.offers.client.Transport = offerTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 429, Body: http.NoBody}, nil
	})
	stale := get("/offers?product="+geminiProKey+"&refresh=1", 200)
	require.Contains(t, stale, `"degraded":true`)
	require.Contains(t, stale, "Gemini Pro 成品号 31天")
	require.NotContains(t, stale, "Ultra")
	get("/offers?product="+geminiProKey+"&offset=30", 429)
	require.Len(t, store.quotes, 3)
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
		"chatgpt-pro-5x-account", "chatgpt-pro-20x-account", geminiProKey, geminiFiveKey, geminiTwentyKey, "openai-phone-verification"}, got)
	feed := newProcurementFeed(nil)
	feed.pages.Set("viewed:"+procurementKey(geminiProKey, 60), true, time.Hour)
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
	want = append(want, "chatgpt-plus:30", "gemini-pro-year:0", "gemini-pro-year:30",
		"gemini-ultra-5x:0", "gemini-ultra-5x:30", "gemini-ultra:0", "gemini-ultra:30")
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
