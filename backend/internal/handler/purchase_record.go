package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

var (
	manualWZYP  = regexp.MustCompile(`^https://wzyp\.cn/item/[a-zA-Z0-9]{1,32}$`)
	manual16688 = regexp.MustCompile(`^https://www\.16688\.(?:com\.cn|store)/goods/G[0-9]{1,24}$`)
)

func validPurchaseLine(kind, line string) bool {
	if kind == "phone" {
		return line != "" && !strings.ContainsAny(line, "\r\n\x00")
	}
	if strings.IndexFunc(line, unicode.IsControl) >= 0 || strings.IndexFunc(line, unicode.IsSpace) >= 0 {
		return false
	}
	if kind != "account" || strings.Contains(line, "-----") {
		return false
	}
	for _, prefix := range []string{"使用说明", "发货格式", "交付格式", "卡密格式", "格式说明", "教程", "说明", "邮箱----密码----", "账号----密码----", "账户----密码----", "帐号----密码----"} {
		if strings.HasPrefix(line, prefix) {
			return false
		}
	}
	parts := strings.SplitN(line, "----", 4)
	return len(parts) == 3 && parts[0] != "" && parts[1] != "" && parts[2] != ""
}

// A purchase describes a completed sale. Prices and listings may have changed
// since then, so recording it never depends on a network request.
func (h *WorkspaceHandler) preparePurchase(ctx context.Context, data map[string]any) (map[string]any, error) {
	var p struct {
		Shop     string   `json:"shop"`
		Source   string   `json:"source_id"`
		Platform string   `json:"platform"`
		Title    string   `json:"title"`
		Product  string   `json:"product"`
		URL      string   `json:"url"`
		Currency string   `json:"currency"`
		Unit     *int64   `json:"unit_price"`
		Quantity int      `json:"quantity"`
		Amount   *int64   `json:"amount"`
		Items    []string `json:"items"`
	}
	raw, err := json.Marshal(data)
	if err != nil || json.Unmarshal(raw, &p) != nil {
		return nil, errors.New("请核对卡密和实付总额")
	}
	for _, v := range []*string{&p.Shop, &p.Source, &p.Title} {
		*v = strings.TrimSpace(*v)
		if len(*v) > 2048 || strings.IndexFunc(*v, unicode.IsControl) >= 0 {
			return nil, errors.New("请核对商家和商品，卡密请单独粘贴")
		}
	}
	if p.Shop == "" || (p.Product != "account" && p.Product != "phone") {
		return nil, errors.New("请填写商家名称并选择类别")
	}
	if p.Title == "" {
		p.Title = map[string]string{"phone": "接码", "account": "账号"}[p.Product]
	}
	platform := "manual"
	switch {
	case p.Platform != "":
		if p.URL != "" || p.Source == "" {
			return nil, errors.New("请重新选择商家")
		}
		merchants, err := h.repo.ProcurementMerchants(ctx, p.Source)
		if err != nil {
			return nil, errors.New("无法核对商家，请稍后重试")
		}
		// A shop may change names between opening the form and retrying
		// a save. Keep the submitted snapshot stable for replay.
		if !slices.ContainsFunc(merchants, func(m service.ProcurementMerchant) bool {
			return m.Platform == p.Platform && m.SourceID == p.Source && slices.Contains(m.Names, p.Shop)
		}) {
			return nil, errors.New("商家信息已变更，请重新选择或手动输入")
		}
		platform = p.Platform
	case p.URL == "":
		p.Source = strings.ToLower(p.Shop)
	case manualWZYP.MatchString(p.URL):
		platform = "wzyp"
	case manual16688.MatchString(p.URL):
		platform = "16688"
	default:
		return nil, errors.New("请从商家卡片登记，或直接填写商家名称")
	}
	if p.Source == "" {
		return nil, errors.New("缺少商家标识")
	}
	if p.Currency == "" {
		p.Currency = "CNY"
	}
	if p.Amount == nil || *p.Amount < 0 || *p.Amount > 999999999999 || p.Unit != nil && (*p.Unit < 0 || *p.Unit > 999999999999) {
		return nil, errors.New("请填写实际支付的整单总额")
	}
	if len(p.Items) == 0 {
		return nil, errors.New("请粘贴商家提供的卡密")
	}
	if p.Quantity < 1 || p.Quantity > 10000 || p.Quantity != len(p.Items) {
		return nil, errors.New("请核对卡密和份数")
	}
	out := map[string]any{"shop": p.Shop, "source_id": p.Source, "product": p.Product, "title": p.Title, "url": p.URL,
		"platform": platform, "unit_price": p.Unit, "quantity": p.Quantity, "amount": *p.Amount, "currency": p.Currency}
	seen := make(map[[32]byte]int)
	sealed := make([]string, len(p.Items))
	fingerprints := make([]string, len(p.Items))
	for i, line := range p.Items {
		line = strings.TrimSpace(line)
		if !validPurchaseLine(p.Product, line) {
			return nil, fmt.Errorf("请核对第 %d 份卡密", i+1)
		}
		sum := sha256.Sum256([]byte(line))
		if prev := seen[sum]; prev > 0 {
			return nil, fmt.Errorf("第 %d 份与第 %d 份内容重复", i+1, prev)
		}
		seen[sum] = i + 1
		fingerprints[i] = hex.EncodeToString(sum[:])
		if h.cipher == nil {
			return nil, errors.New("本机加密不可用，未登记")
		}
		sealed[i], err = h.cipher.Encrypt(line)
		if err != nil || sealed[i] == "" {
			return nil, errors.New("卡密加密失败，未登记")
		}
	}
	out["sealed"], out["fingerprints"] = sealed, fingerprints
	return out, nil
}

func (h *WorkspaceHandler) ReadDelivery(c *gin.Context) {
	middleware.SkipAudit(c)
	c.Header("Cache-Control", "no-store")
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	repo, ok := h.repo.(service.LiteDeliveryReader)
	if err != nil || id < 1 || !ok || h.cipher == nil || c.GetHeader("X-Lite-Console") != "1" {
		response.BadRequest(c, "请从库存查看卡密")
		return
	}
	sealed, err := repo.DeliveryByUnit(c.Request.Context(), id)
	if err != nil {
		response.NotFound(c, "这份库存未保存卡密")
		return
	}
	value, err := h.cipher.Decrypt(sealed)
	if err != nil {
		response.InternalError(c, "无法解密卡密，请核对本机密钥")
		return
	}
	response.Success(c, gin.H{"content": value})
}
