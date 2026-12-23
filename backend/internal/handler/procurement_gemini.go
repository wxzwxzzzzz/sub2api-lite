package handler

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

const (
	geminiPro      = "gemini-pro-year" // PriceAI's Pro account catalog includes shorter terms too.
	geminiUltra5X  = "gemini-ultra-5x"
	geminiUltra20X = "gemini-ultra"
)

// GeminiPageCursor is present only on Gemini responses. A nil next offset
// explicitly marks the end of the mixed upstream feed.
type GeminiPageCursor struct {
	NextOffset *int `json:"nextOffset"`
}

// PriceAI returns mixed products even for an account search. These fields
// exist only at the decoding boundary and never enter the page cache.
type geminiListing struct {
	procurementOffer
	Product    string   `json:"canonicalProductId"`
	FilterTags []string `json:"filterTags"`
	Tags       []string `json:"tags"`
	Hidden     bool     `json:"hidden"`
}

var geminiIncompatible = regexp.MustCompile(
	`家庭|家族|全家|家[组組人长長]|[母主副子][号號账帳賬]|拉人|可[拉邀]|可[组組加带帶].{0,3}人|邀[请請]|成[员員]|` +
		`共享|共用|合用|合购|合購|拼[团團车車单單组組]|[组組][队隊员員]|[团團][队隊]|上[车車]|[车車][位头頭主]|座位|席位|名[额額]|多人|` +
		`租|出借|借[用出入号號账帳賬给給]|[归歸][还還]|` +
		`日抛|日拋|天抛|天拋|体验|體驗|试用|試用|小时号|小時號|临时|臨時|24小[时時]|(^|[^0-9])1[天日]|一[天日]|` +
		`[代直自帮幫快秒首]充|充[值号號卡]|儲值|[续續][费費订訂]|代[开開升办辦]|[开開]通服[务務]|[开開][会會][员員]|自[备備]|自有[号號]|提供[账帳賬][号號]|[兑兌][换換]|激活[码碼]|` +
		`非.{0,4}成品|非独|非獨|非账号|非帳號|非整号|不.{0,3}成品|无成品|無成品|无账号|無帳號|教程|代购|代購|排队|排隊|` +
		`family|parent|child|subaccount|masteraccount|mainaccount|group|team|invite|invitation|shar(e|ing)|seat|slot|trial|daypass|disposable|temporary|recharge|topup|renew|activation|redeem|noaccount|notanaccount|nonaccount|notpremade|freewithrt`)

// Search compacted text so accountRental, for-rent and r_e_n_t are equivalent.
// Keep the irregular past tense separate to avoid matching e.g. "excellent".
var geminiRentalTerm = regexp.MustCompile(`rent|lease|leasing|borrow|lend|loan`)
var geminiLent = regexp.MustCompile(`(?i)(?:^|[^a-z])lent(?:$|[^a-z])`)
var geminiNonRentalWord = regexp.MustCompile(`(?i)\b(?:current|different|release|please|blend)\b`)

var geminiMultiplier = regexp.MustCompile(`([0-9]+)(?:x|倍)|(?:^|[^0-9])x([0-9]+)`)

// Match before removing separators so “Pro AI” and “Profile” stay distinct.
var geminiProMarker = regexp.MustCompile(`(?i)(?:^|[^a-z])(?:gemini|google|googleai|ai)?pro(?:$|[^a-z])`)

// The Pro feed also contains other subscriptions and standalone credentials.
// An account delivery tag cannot override a conflicting title or another tag.
var geminiProIncompatible = regexp.MustCompile(
	`ultra|plus|gpt|openai|claude|anthropic|perplexity|grok|` +
		`普通|[普白空裸][号號]|免[费費]|未[开開升]|[非无無]pro|[无無][会會][员員]|不含pro|` +
		`(?:gemini|account)(?:free|normal|basic)|(?:free|normal|basic)account|nonpro|notpro|` +
		`[凭憑][证證]|卡密|[验驗][证證][码碼]|[仅僅只](?:提供|发|發|含)?(?:密[码碼钥鑰]|口令|[账帳賬]密|rt|at)|` +
		`deliverycode|codeonly|credential|passwordonly|token|cookie|session|apikey|voucher`)

// Fold separators in NFKC-normalized titles and tags such as 家 庭 / ２０ ×.
// Preserve the original listing text for display.
func geminiText(normalized string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '×', '✕', '✖', '⨯', '乘':
			return 'x'
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, normalized)
}

func geminiHasRentalTerm(normalized, text string) bool {
	if geminiLent.MatchString(normalized) {
		return true
	}
	if !geminiRentalTerm.MatchString(text) {
		return false
	}
	// Mask only complete benign words before folding, treating underscores
	// as tag separators. A second term in "current_forRent" still blocks it.
	words := strings.ReplaceAll(normalized, "_", " ")
	masked := geminiNonRentalWord.ReplaceAllString(words, "0")
	return geminiRentalTerm.MatchString(geminiText(masked))
}

func geminiEligibleText(normalized, tier string) (string, bool) {
	text := geminiText(normalized)
	if geminiHasRentalTerm(normalized, text) || geminiIncompatible.MatchString(text) ||
		(tier == "pro" && geminiProIncompatible.MatchString(text)) {
		return "", false
	}
	for _, match := range geminiMultiplier.FindAllStringSubmatch(text, -1) {
		if match[1]+match[2] != tier {
			return "", false
		}
	}
	return text, true
}

func (o geminiListing) isAccount(source string) bool {
	if o.Hidden || o.Product != source || o.SourceTitle == "" || len(o.SourceTitle) > 2048 || len(o.FilterTags)+len(o.Tags) > 128 {
		return false
	}
	normalizedTitle := norm.NFKC.String(o.SourceTitle)
	var tier string
	switch source {
	case geminiPro:
		if !geminiProMarker.MatchString(normalizedTitle) {
			return false
		}
		tier = "pro" // Any numeric Ultra multiplier conflicts with this tier.
	case geminiUltra5X:
		tier = "5"
	case geminiUltra20X:
		tier = "20"
	default:
		return false
	}
	title, ok := geminiEligibleText(normalizedTitle, tier)
	if !ok {
		return false
	}
	accountDelivery := false
	for _, tags := range [][]string{o.FilterTags, o.Tags} {
		for _, tag := range tags {
			if len(tag) > 512 {
				return false
			}
			text, ok := geminiEligibleText(norm.NFKC.String(tag), tier)
			if !ok || (strings.HasPrefix(text, "delivery") && text != "deliveryaccount") {
				return false
			}
			if text == "deliveryaccount" {
				accountDelivery = true
			}
		}
	}
	// An exclusive subscription or a generic membership is not proof of
	// account delivery. Explicit finished-account wording can stand on its own.
	explicit := strings.Contains(title, "成品号") || strings.Contains(title, "成品號") ||
		strings.Contains(title, "成品账号") || strings.Contains(title, "成品帳號") || strings.Contains(title, "成品賬號")
	return explicit || (accountDelivery && (strings.Contains(title, "成品") || strings.Contains(title, "独立账号") || strings.Contains(title, "完整账号")))
}

func decodeGeminiOffers(decoder *json.Decoder, source string, offset int) (*procurementPage, error) {
	var mixed struct {
		Offers      []geminiListing `json:"offers"`
		Total       int             `json:"total"`
		NextOffset  *int            `json:"nextOffset"`
		GeneratedAt string          `json:"generatedAt"`
		Degraded    bool            `json:"degraded"`
	}
	if err := decoder.Decode(&mixed); err != nil {
		return nil, err
	}
	if mixed.Offers == nil || len(mixed.Offers) > procurementPageSize || mixed.Total < 0 {
		return nil, errors.New("invalid PriceAI page")
	}
	page := &procurementPage{
		GeneratedAt: mixed.GeneratedAt, Degraded: mixed.Degraded,
		Offers: make([]procurementOffer, 0, len(mixed.Offers)),
	}
	if next := mixed.NextOffset; next != nil && *next == offset+procurementPageSize && *next <= procurementMaxOffset {
		page.nextOffset = next
	}
	for _, listing := range mixed.Offers {
		if !listing.isAccount(source) {
			continue
		}
		listing.SourceID = strings.TrimSpace(listing.SourceID)
		page.Offers = append(page.Offers, listing.procurementOffer)
	}
	page.Total = len(page.Offers)
	return page, nil
}
