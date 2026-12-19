package service

import (
	"context"
	"time"
)

type ProcurementPrices interface {
	ProcurementInterval(ctx context.Context) (int, error)
	SetProcurementInterval(ctx context.Context, minutes int) error
	RecordQuotes(ctx context.Context, product string, offset int, at time.Time, minutes int, quotes []PriceQuote) error
	MerchantNames(ctx context.Context, sourceIDs []string) (map[string]MerchantNameHistory, error)
	ProcurementMerchants(ctx context.Context, sourceID string) ([]ProcurementMerchant, error)
	PriceHistory(ctx context.Context, product, url string, since, until time.Time) ([]PricePoint, error)
	MarketHistory(ctx context.Context, product string, since, until time.Time) ([]MarketPoint, error)
}

// Names are distinct and ordered by first observation. A shop may reuse
// an earlier name, so the last element need not be the current one.
type MerchantNameHistory struct {
	Names   []string `json:"names"`
	Current string   `json:"current"`
	ShopURL string   `json:"shopUrl,omitempty"`
}

type ProcurementMerchant struct {
	MerchantNameHistory
	Platform string `json:"platform"`
	SourceID string `json:"sourceId"`
}

type PriceQuote struct {
	URL       string   `json:"url"`
	ShopURL   string   `json:"shop_url,omitempty"`
	Merchant  string   `json:"merchant"`
	StoreName string   `json:"store_name,omitempty"`
	Price     *float64 `json:"price"`
	Currency  string   `json:"currency"`
	Stock     *int     `json:"stock"`
	Available bool     `json:"available"`
}

type PricePoint struct {
	Minutes   int       `json:"interval_minutes"`
	At        time.Time `json:"at"`
	Price     *float64  `json:"price"`
	Currency  string    `json:"currency"`
	Stock     *int      `json:"stock"`
	Available bool      `json:"available"`
}

type MarketPoint struct {
	Minutes      int       `json:"interval_minutes"`
	Stock        *int64    `json:"stock"`
	StockSamples int       `json:"stock_samples"`
	At           time.Time `json:"at"`
	Samples      int       `json:"samples"`
	Shops        int       `json:"shops"`
	Low          *float64  `json:"low"`
	Median       *float64  `json:"median"`
	Up           int       `json:"up"`
	Down         int       `json:"down"`
	Flat         int       `json:"flat"`
}
