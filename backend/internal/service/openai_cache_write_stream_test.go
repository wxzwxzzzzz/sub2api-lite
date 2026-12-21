//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const cacheWriteProgress = `{"type":"response.in_progress","response":{"usage":{"input_tokens":1000,"input_tokens_details":{"cached_tokens":700,"cache_write_tokens":200,"cache_write_tokens_details":{"ttl_30m_tokens":150,"ttl_12h_tokens":50}}}}}`

func TestOpenAICacheWriteStreamRecordUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const model = "gpt-6.3-astra"
	const terminal = `{"type":"response.completed","response":{"id":"resp_cache","object":"response","model":"gpt-6.3-astra","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1000,"output_tokens":10,"input_tokens_details":{"cached_tokens":700}}}}`
	const body = "data: " + cacheWriteProgress + "\n\ndata: " + terminal + "\n\n"
	for _, route := range []string{"sse", "buffered", "passthrough", "passthrough_buffered", "ws", "video", "chat"} {
		t.Run(route, func(t *testing.T) {
			repo := &openAIRecordUsageLogRepoStub{inserted: true}
			svc := newOpenAIRecordUsageServiceForTest(repo, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
			svc.cfg.Gateway.MaxLineSize = defaultMaxLineSize
			svc.billingService = NewBillingService(svc.cfg, &PricingService{pricingData: map[string]*LiteLLMModelPricing{model: {InputCostPerToken: 5e-6, OutputCostPerToken: 30e-6, CacheReadInputTokenCost: 0.5e-6}}})
			account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
			resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body))}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			var usage *OpenAIUsage
			switch route {
			case "sse":
				result, err := svc.handleStreamingResponse(context.Background(), resp, c, account, time.Now(), model, model)
				require.NoError(t, err)
				usage = result.usage
			case "passthrough":
				result, err := svc.handleStreamingResponsePassthrough(context.Background(), resp, c, account, time.Now(), model, model)
				require.NoError(t, err)
				usage = result.usage
			case "buffered":
				result, err := svc.handleSSEToJSON(resp, c, account, []byte(body), model, model)
				require.NoError(t, err)
				usage = result.usage
			case "passthrough_buffered":
				result, err := svc.handlePassthroughSSEToJSON(resp, c, account, []byte(body), model, model)
				require.NoError(t, err)
				usage = result.usage
			case "video":
				_, turn, ok, _, err := svc.extractOpenAIVideoTurnResponseJSON(c, resp, account, []byte(body), model, nil, false)
				require.NoError(t, err)
				require.True(t, ok)
				usage = &turn
			case "chat":
				result, err := svc.handleChatBufferedStreamingResponse(resp, c, account, model, model, model, time.Now())
				require.NoError(t, err)
				usage = &result.Usage
			case "ws":
				usage = &OpenAIUsage{}
				parseOpenAIWSResponseUsageFromCompletedEvent([]byte(cacheWriteProgress), usage)
				parseOpenAIWSResponseUsageFromCompletedEvent([]byte(terminal), usage)
				populateOpenAIUsageFromResponseJSON([]byte(terminal), usage)
			}
			require.NotNil(t, usage)
			err := svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
				Result: &OpenAIForwardResult{RequestID: "resp_cache", Model: model, Usage: *usage, Stream: !strings.Contains(route, "buffered")},
				APIKey: &APIKey{ID: 1}, User: &User{ID: 2}, Account: account,
			})
			require.NoError(t, err)
			row := repo.lastLog
			require.NotNil(t, row)
			require.Equal(t, 100, row.InputTokens)
			require.Equal(t, 700, row.CacheReadTokens)
			require.Equal(t, 200, row.CacheCreationTokens)
			require.Equal(t, 150, row.CacheCreation30mTokens)
			require.Equal(t, 50, row.CacheCreation12hTokens)
			require.Equal(t, 1010, row.TotalTokens())
			require.NotNil(t, row.CacheCreationReported)
			require.True(t, *row.CacheCreationReported)
		})
	}
}

func TestOpenAICacheWriteFinalUsage(t *testing.T) {
	svc := &OpenAIGatewayService{}
	for _, tc := range []struct {
		name     string
		initial  bool
		final    string
		want     int
		reported bool
	}{
		{"missing", false, `{"input_tokens":1000}`, 0, false},
		{"null", false, `{"input_tokens":1000,"input_tokens_details":{"cache_write_tokens":null}}`, 0, false},
		{"zero", false, `{"input_tokens":1000,"input_tokens_details":{"cache_write_tokens":0}}`, 0, true},
		{"explicit zero wins", true, `{"input_tokens":1000,"input_tokens_details":{"cache_write_tokens":0},"cache_creation_tokens":100}`, 0, true},
		{"top level zero wins", true, `{"input_tokens":1000,"cache_write_tokens":0}`, 0, true},
		{"revised", true, `{"input_tokens":1000,"prompt_tokens_details":{"cache_creation_tokens":50}}`, 50, true},
		{"repeated", true, `{"input_tokens":1000,"input_tokens_details":{"cache_write_tokens":200}}`, 200, true},
		{"inconsistent totals", true, `{"input_tokens":800,"input_tokens_details":{"cached_tokens":700}}`, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var usage OpenAIUsage
			if tc.initial {
				svc.parseSSEUsage(cacheWriteProgress, &usage)
			}
			svc.parseSSEUsage(`{"type":"response.completed","response":{"usage":`+tc.final+`}}`, &usage)
			require.Equal(t, tc.want, usage.CacheCreationInputTokens)
			require.Equal(t, tc.reported, usage.cacheCreationInputTokensPresent)
			require.Zero(t, usage.CacheCreation30mInputTokens)
			require.Zero(t, usage.CacheCreation12hInputTokens)
			billed := usage.billingUsageTokens()
			require.Equal(t, usage.InputTokens, billed.InputTokens+billed.CacheReadTokens+billed.CacheCreationTokens)
		})
	}
}
