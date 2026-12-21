package openai

import "github.com/tidwall/gjson"

// CacheWriteUsage keeps a reported zero distinct from an omitted counter.
// The TTL breakdown belongs to the same observation as the total.
type CacheWriteUsage struct {
	CacheCreationInputTokens    int
	CacheCreation30mInputTokens int
	CacheCreation12hInputTokens int
	CacheCreationReported       bool
}

func ParseCacheWriteUsage(usage gjson.Result) CacheWriteUsage {
	tokens, reported := cacheWriteTokens(usage)
	short, long := cacheWriteTTL(usage, tokens)
	return CacheWriteUsage{
		CacheCreationInputTokens:    tokens,
		CacheCreation30mInputTokens: short,
		CacheCreation12hInputTokens: long,
		CacheCreationReported:       reported,
	}
}

// WithFallback only carries a missing write count within the same turn. The
// terminal input includes both cache reads and writes, so an earlier value
// that no longer fits cannot be used for billing.
func (w CacheWriteUsage) WithFallback(earlier CacheWriteUsage, input, read int) CacheWriteUsage {
	if !w.CacheCreationReported && earlier.CacheCreationReported && earlier.CacheCreationInputTokens <= max(input-read, 0) {
		return earlier
	}
	return w
}

func cacheWriteTokens(value gjson.Result) (int, bool) {
	for _, field := range []string{
		"input_tokens_details.cache_write_tokens",
		"prompt_tokens_details.cache_write_tokens",
		"input_tokens_details.cache_creation_tokens",
		"prompt_tokens_details.cache_creation_tokens",
	} {
		result := value.Get(field)
		if result.Exists() {
			return max(int(result.Int()), 0), result.Type == gjson.Number && result.Float() >= 0
		}
	}

	// Some compatible gateways include multiple top-level aliases. Keep the
	// first positive one, but remember a numeric zero when none is positive.
	reported := false
	for _, field := range []string{
		"cache_write_tokens",
		"cache_creation_input_tokens",
		"cache_write_input_tokens",
		"cache_creation_tokens",
	} {
		result := value.Get(field)
		if tokens := int(result.Int()); tokens > 0 {
			return tokens, true
		}
		if result.Type == gjson.Number && result.Float() == 0 {
			reported = true
		}
	}
	return 0, reported
}

// Only reported usage determines the lifetime. Missing, partial or inconsistent
// details keep the aggregate's legacy price; request TTLs cannot prove writes.
func cacheWriteTTL(value gjson.Result, aggregate int) (int, int) {
	for _, path := range []string{"input_tokens_details", "prompt_tokens_details"} {
		details := value.Get(path + ".cache_write_tokens_details")
		if !details.Exists() {
			continue
		}
		short, long := details.Get("ttl_30m_tokens"), details.Get("ttl_12h_tokens")
		if short.Type != gjson.Number || long.Type != gjson.Number {
			return 0, 0
		}
		a, b := short.Int(), long.Int()
		if a < 0 || b < 0 || float64(a) != short.Float() || float64(b) != long.Float() ||
			a > int64(aggregate) || b != int64(aggregate)-a {
			return 0, 0
		}
		return int(a), int(b)
	}
	return 0, 0
}
