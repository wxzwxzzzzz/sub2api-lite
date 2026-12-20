package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Opaque references let the handler tests check what was sealed without
// importing the database implementation of the encryption service.
type purchaseTestCipher map[string]string

func (c purchaseTestCipher) Encrypt(value string) (string, error) {
	key := "sealed-" + strconv.Itoa(len(c))
	c[key] = value
	return key, nil
}

func (c purchaseTestCipher) Decrypt(key string) (string, error) {
	value, ok := c[key]
	if !ok {
		return "", errors.New("unknown reference")
	}
	return value, nil
}

type purchaseMerchantStub struct {
	service.PersonalRepository
	requested string
	err       error
}

func (s *purchaseMerchantStub) ProcurementMerchants(_ context.Context, id string) ([]service.ProcurementMerchant, error) {
	s.requested = id
	return []service.ProcurementMerchant{{
		Platform: "16688", SourceID: "16688-s70001",
		MerchantNameHistory: service.MerchantNameHistory{Names: []string{"初名", "现名"}, Current: "现名"},
	}}, s.err
}

func TestPurchaseManualMerchant(t *testing.T) {
	cipher := purchaseTestCipher{}
	store := &purchaseMerchantStub{}
	h := &WorkspaceHandler{cipher: cipher, repo: store}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/procurement/merchants", nil)
	h.ProcurementMerchants(c)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	require.Contains(t, w.Body.String(), `"names":["初名","现名"]`)
	require.Contains(t, w.Body.String(), `"sourceId":"16688-s70001"`)
	require.Empty(t, store.requested)

	data := map[string]any{"shop": "初名", "platform": "16688", "source_id": "16688-s70001",
		"product": "phone", "quantity": 1, "amount": 100, "items": []string{"sample"}}
	p, err := h.preparePurchase(t.Context(), data)
	require.NoError(t, err)
	require.Equal(t, "16688-s70001", store.requested)
	require.Equal(t, "16688-s70001", p["source_id"])
	require.Equal(t, "16688", p["platform"])
	require.Equal(t, "初名", p["shop"])
	require.Empty(t, p["url"])
	for key, value := range map[string]string{"shop": "无关商家", "platform": "wzyp", "source_id": "unknown", "url": "https://wzyp.cn/item/demo"} {
		old := data[key]
		data[key] = value
		_, err = h.preparePurchase(t.Context(), data)
		require.ErrorContains(t, err, "商家")
		data[key] = old
	}
	store.err = errors.New("unavailable")
	_, err = h.preparePurchase(t.Context(), data)
	require.ErrorContains(t, err, "核对商家")
	delete(data, "platform")
	data["shop"] = " Demo店 "
	p, err = h.preparePurchase(t.Context(), data)
	require.NoError(t, err)
	require.Equal(t, "manual", p["platform"])
	require.Equal(t, "demo店", p["source_id"])
}

func TestPurchaseManual(t *testing.T) {
	cipher := purchaseTestCipher{}
	h := &WorkspaceHandler{cipher: cipher}
	data := map[string]any{"shop": " 示例 ", "product": "phone", "source_id": "ldxp-demo", "url": "https://wzyp.cn/item/test",
		"quantity": 2, "amount": 93, "payment_fee": "0.03", "at": "2005-01-01", "items": []string{
			" sample-private-line ", "second line"}}
	p, err := h.preparePurchase(t.Context(), data)
	require.NoError(t, err)
	require.Equal(t, "wzyp", p["platform"])
	require.Equal(t, "示例", p["shop"])
	require.Equal(t, int64(93), p["amount"])
	require.NotContains(t, p, "payment_fee")
	require.NotContains(t, p, "at")
	raw, _ := json.Marshal(p)
	require.NotContains(t, string(raw), "sample-private-line")
	sealed, ok := p["sealed"].([]string)
	require.True(t, ok)
	require.Len(t, sealed, 2)
	line, err := cipher.Decrypt(sealed[0])
	require.NoError(t, err)
	require.Equal(t, "sample-private-line", line)
	retry, err := h.preparePurchase(t.Context(), data)
	require.NoError(t, err)
	require.Equal(t, p["fingerprints"], retry["fingerprints"])
	require.NotEqual(t, p["sealed"], retry["sealed"])
	for k, v := range map[string]any{"quantity": 3, "amount": -1, "items": []string{line, " " + line + " "}, "url": "https://invalid.invalid"} {
		prev := data[k]
		data[k] = v
		_, err = h.preparePurchase(t.Context(), data)
		require.Error(t, err, k)
		data[k] = prev
	}
	delete(data, "amount")
	_, err = h.preparePurchase(t.Context(), data)
	require.ErrorContains(t, err, "总额")
	data["amount"] = nil
	_, err = h.preparePurchase(t.Context(), data)
	require.ErrorContains(t, err, "总额")
	data["amount"] = 0
	free, err := h.preparePurchase(t.Context(), data)
	require.NoError(t, err)
	require.Equal(t, int64(0), free["amount"])
	for _, kind := range []string{"account", "phone"} {
		_, err = h.preparePurchase(t.Context(), map[string]any{"shop": "测试", "product": kind, "quantity": 3, "amount": 100})
		require.ErrorContains(t, err, "卡密")
	}
	manual, err := h.preparePurchase(t.Context(), map[string]any{"shop": "测试", "product": "account", "quantity": 1, "amount": 100, "items": []string{"a----b----c"}})
	require.NoError(t, err)
	require.Equal(t, "manual", manual["platform"])
	require.Len(t, manual["sealed"], 1)
	_, err = h.preparePurchase(t.Context(), map[string]any{"shop": "测试", "product": "fee", "quantity": 1, "amount": 100})
	require.ErrorContains(t, err, "类别")
	for _, bad := range []string{"", "a--b--c", "a----b----", "a----b----c----d", "a-----b----c", "发货格式是：a----b----c", line} {
		require.False(t, validPurchaseLine("account", bad))
	}
	for _, value := range []string{"one code", "https://example.invalid/custom", "123"} {
		require.True(t, validPurchaseLine("phone", value))
	}
	for _, bad := range []string{"", "a\nb", "a\rb", "\x00"} {
		require.False(t, validPurchaseLine("phone", bad))
	}
}
