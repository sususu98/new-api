package relay

import (
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relay/channel/advancedcustom"
	"github.com/QuantumNous/new-api/relay/channel/gemini"
	"github.com/QuantumNous/new-api/relay/channel/newapi"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetAndValidateGeminiInteractionsRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name       string
		target     string
		body       string
		wantErr    string
		wantModel  string
		wantAgent  string
		wantStream bool
		wantMaxTok int
	}{
		{
			name:       "valid model request with models prefix and max tokens",
			target:     "/v1beta/interactions",
			body:       `{"model":"models/gemini-2.5-flash","input":"hello","generation_config":{"max_output_tokens":2048,"thinking_level":"high"},"stream":true}`,
			wantModel:  "gemini-2.5-flash",
			wantStream: true,
			wantMaxTok: 2048,
		},
		{
			name:       "valid agent request with alt=sse query",
			target:     "/v1beta/interactions?alt=sse",
			body:       `{"agent":"deep-research-pro-preview-12-2025","input":"research topic"}`,
			wantAgent:  "deep-research-pro-preview-12-2025",
			wantStream: true,
		},
		{
			name:    "missing both model and agent",
			target:  "/v1beta/interactions",
			body:    `{"input":"hello"}`,
			wantErr: "exactly one of model or agent",
		},
		{
			name:    "both model and agent provided",
			target:  "/v1beta/interactions",
			body:    `{"model":"gemini-2.5-flash","agent":"deep-research","input":"hello"}`,
			wantErr: "exactly one of model or agent",
		},
		{
			name:    "non-object json body",
			target:  "/v1beta/interactions",
			body:    `["not","an","object"]`,
			wantErr: "JSON object",
		},
		{
			name:    "non-boolean stream rejected",
			target:  "/v1beta/interactions",
			body:    `{"model":"gemini-2.5-flash","input":"hi","stream":"true"}`,
			wantErr: "stream must be a boolean",
		},
		{
			name:    "negative max_output_tokens rejected",
			target:  "/v1beta/interactions",
			body:    `{"model":"gemini-2.5-flash","input":"hi","generation_config":{"max_output_tokens":-1}}`,
			wantErr: "max_output_tokens is invalid",
		},
		{
			name:    "float max_output_tokens rejected",
			target:  "/v1beta/interactions",
			body:    `{"model":"gemini-2.5-flash","input":"hi","generation_config":{"max_output_tokens":12.5}}`,
			wantErr: "max_output_tokens is invalid",
		},
		{
			name:    "oversized max_output_tokens rejected",
			target:  "/v1beta/interactions",
			body:    `{"model":"gemini-2.5-flash","input":"hi","generation_config":{"max_output_tokens":2147483647}}`,
			wantErr: "max_output_tokens is invalid",
		},
		{
			name:    "huge uint max_output_tokens rejected",
			target:  "/v1beta/interactions",
			body:    `{"model":"gemini-2.5-flash","input":"hi","generation_config":{"max_output_tokens":18446744073686646784}}`,
			wantErr: "max_output_tokens is invalid",
		},
		{
			name:    "duplicate model key smuggling rejected",
			target:  "/v1beta/interactions",
			body:    `{"model":"cheap-model","model":"expensive-model","input":"hi"}`,
			wantErr: "model must be provided once",
		},
		{
			name:    "duplicate agent key smuggling rejected",
			target:  "/v1beta/interactions",
			body:    `{"agent":"cheap-agent","agent":"expensive-agent","input":"hi"}`,
			wantErr: "agent must be provided once",
		},
		{
			name:    "duplicate max_output_tokens key smuggling rejected",
			target:  "/v1beta/interactions",
			body:    `{"model":"gemini-2.5-flash","input":"hi","generation_config":{"max_output_tokens":10,"max_output_tokens":9999999999}}`,
			wantErr: "max_output_tokens must be provided once",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, tc.target, strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")

			req, err := helper.GetAndValidateGeminiInteractionsRequest(c)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantModel, req.Model)
			assert.Equal(t, tc.wantAgent, req.Agent)
			assert.Equal(t, tc.wantStream, req.IsStream(c.Request))
			assert.Equal(t, tc.wantMaxTok, req.GetTokenCountMeta().MaxTokens)
		})
	}
}

func TestGeminiInteractionsTokenCountSkipsBinaryDataAndExtractsMediaFiles(t *testing.T) {
	req := &dto.GeminiInteractionsRequest{
		Model:   "gemini-2.5-flash",
		RawBody: []byte(`{"model":"gemini-2.5-flash","system_instruction":"You are helpful.","input":[{"type":"text","text":"Describe this image"},{"type":"image","mime_type":"image/png","data":"iVBORw0KGgo="},{"type":"document","mime_type":"application/pdf","uri":"https://example.com/doc.pdf"}]}`),
	}
	meta := req.GetTokenCountMeta()
	assert.Contains(t, meta.CombineText, "You are helpful.")
	assert.Contains(t, meta.CombineText, "Describe this image")
	assert.NotContains(t, meta.CombineText, "iVBORw0KGgo=")
	require.Len(t, meta.Files, 2)
	assert.Equal(t, types.FileTypeImage, meta.Files[0].FileType)
	assert.False(t, meta.Files[0].IsURL())
	assert.Equal(t, types.FileTypeFile, meta.Files[1].FileType)
	assert.True(t, meta.Files[1].IsURL())
}

func TestBuildGeminiInteractionsRequestBody(t *testing.T) {
	raw := []byte(`{"model":"gemini-2.5-flash","input":"hi","previous_interaction_id":"int_1","future_field":{"nested":true}}`)

	unchanged, err := buildGeminiInteractionsRequestBody(raw, nil, "gemini-2.5-flash", "gemini-2.5-flash")
	require.NoError(t, err)
	assert.Equal(t, raw, unchanged)

	mapped, err := buildGeminiInteractionsRequestBody(raw, nil, "gemini-2.5-flash", "agy/gemini-4-neon")
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, common.Unmarshal(mapped, &body))
	assert.Equal(t, "agy/gemini-4-neon", body["model"])
	assert.Equal(t, "int_1", body["previous_interaction_id"])
	assert.Contains(t, body, "future_field")

	agentRaw := []byte(`{"agent":"deep-research","input":"topic"}`)
	mappedAgent, err := buildGeminiInteractionsRequestBody(agentRaw, nil, "deep-research", "deep-research-v2")
	require.NoError(t, err)
	var agentBody map[string]any
	require.NoError(t, common.Unmarshal(mappedAgent, &agentBody))
	assert.Equal(t, "deep-research-v2", agentBody["agent"])
	assert.NotContains(t, agentBody, "model")

	temp := 0.2
	ctrlReq := &dto.GeminiInteractionsRequest{
		ControlsModified: true,
		GenerationConfig: &dto.GeminiInteractionsGenerationConfig{
			ThinkingLevel: "high",
			Temperature:   &temp,
		},
	}
	withControls, err := buildGeminiInteractionsRequestBody(raw, ctrlReq, "gemini-2.5-flash", "gemini-2.5-flash")
	require.NoError(t, err)
	var ctrlBody map[string]any
	require.NoError(t, common.Unmarshal(withControls, &ctrlBody))
	genCfg, ok := ctrlBody["generation_config"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "high", genCfg["thinking_level"])
	assert.Equal(t, 0.2, genCfg["temperature"])
}

func TestGeminiInteractionsURLStripsSensitiveQueryParams(t *testing.T) {
	info := &relaycommon.RelayInfo{
		RelayMode:      relayconstant.RelayModeGeminiInteractions,
		RelayFormat:    types.RelayFormatGeminiInteractions,
		RequestURLPath: "/v1beta/interactions?key=sk-client-secret&alt=sse",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeNewAPI,
			ChannelBaseUrl:    "https://cpa.us.xcodecli.com/",
			ApiKey:            "upstream-key",
			UpstreamModelName: "gemini-2.5-flash",
		},
	}

	var newapiAdaptor newapi.Adaptor
	gotURL, err := newapiAdaptor.GetRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, "https://cpa.us.xcodecli.com/v1beta/interactions?alt=sse", gotURL)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, info.RequestURLPath, nil)
	headers := make(http.Header)
	require.NoError(t, newapiAdaptor.SetupRequestHeader(c, &headers, info))
	assert.Equal(t, "Bearer upstream-key", headers.Get("Authorization"))
	assert.Equal(t, "upstream-key", headers.Get("x-goog-api-key"))

	var geminiAdaptor gemini.Adaptor
	geminiInfo := &relaycommon.RelayInfo{
		RelayMode:      relayconstant.RelayModeGeminiInteractions,
		RelayFormat:    types.RelayFormatGeminiInteractions,
		RequestURLPath: "/v1beta/interactions?key=sk-client-secret&alt=sse",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeGemini,
			ChannelBaseUrl:    "https://generativelanguage.googleapis.com",
			ApiKey:            "goog-key",
			UpstreamModelName: "gemini-2.5-flash",
		},
	}
	gotGeminiURL, err := geminiAdaptor.GetRequestURL(geminiInfo)
	require.NoError(t, err)
	assert.Equal(t, "https://generativelanguage.googleapis.com/v1beta/interactions?alt=sse", gotGeminiURL)
	assert.NotContains(t, common.GetEndpointTypesByChannelType(constant.ChannelTypeVertexAi, "gemini-2.5-flash"), constant.EndpointTypeGeminiInteractions)
	assert.Contains(t, common.GetEndpointTypesByChannelType(constant.ChannelTypeGemini, "gemini-2.5-flash"), constant.EndpointTypeGeminiInteractions)

	v1GeminiInfo := &relaycommon.RelayInfo{
		RelayMode:      relayconstant.RelayModeGeminiInteractions,
		RelayFormat:    types.RelayFormatGeminiInteractions,
		RequestURLPath: "/v1/interactions?key=sk-secret&alt=sse",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeGemini,
			ChannelBaseUrl:    "https://generativelanguage.googleapis.com",
			ApiKey:            "goog-key",
			UpstreamModelName: "gemini-2.5-flash",
		},
	}
	gotV1GeminiURL, err := geminiAdaptor.GetRequestURL(v1GeminiInfo)
	require.NoError(t, err)
	assert.Equal(t, "https://generativelanguage.googleapis.com/v1/interactions?alt=sse", gotV1GeminiURL)

	var advAdaptor advancedcustom.Adaptor
	advInfo := &relaycommon.RelayInfo{
		RelayMode:       relayconstant.RelayModeGeminiInteractions,
		RelayFormat:     types.RelayFormatGeminiInteractions,
		RequestURLPath:  "/v1beta/interactions?key=sk-client-secret&alt=sse",
		OriginModelName: "gemini-2.5-flash",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeAdvancedCustom,
			ChannelBaseUrl:    "https://upstream.example.com",
			ApiKey:            "adv-upstream-key",
			UpstreamModelName: "gemini-2.5-flash",
			ChannelOtherSettings: dto.ChannelOtherSettings{
				AdvancedCustom: &dto.AdvancedCustomConfig{
					Routes: []dto.AdvancedCustomRoute{{
						IncomingPath: "/v1beta/interactions",
						UpstreamPath: "/v1beta/interactions",
						Auth:         &dto.AdvancedCustomRouteAuth{Type: dto.AdvancedCustomAuthTypeQuery, Name: "key", Value: "{api_key}"},
					}},
				},
			},
		},
	}
	gotAdvURL, err := advAdaptor.GetRequestURL(advInfo)
	require.NoError(t, err)
	assert.Equal(t, "https://upstream.example.com/v1beta/interactions?alt=sse&key=adv-upstream-key", gotAdvURL)
}

func TestParseInteractionsUsage(t *testing.T) {
	tests := []struct {
		name           string
		payload        string
		wantNil        bool
		wantPrompt     int
		wantCompletion int
		wantTotal      int
		wantCached     int
		wantCacheWrite int
		wantReasoning  int
		wantInputImage int
	}{
		{
			name:           "standard interactions usage with tool use, thoughts, cache and modalities",
			payload:        `{"usage":{"total_input_tokens":100,"total_tool_use_tokens":20,"total_output_tokens":40,"total_thought_tokens":30,"total_cached_tokens":50,"cache_write_tokens":10,"total_tokens":190,"input_tokens_by_modality":[{"modality":"TEXT","tokens":60},{"modality":"IMAGE","tokens":40}]}}`,
			wantPrompt:     120,
			wantCompletion: 70,
			wantTotal:      190,
			wantCached:     50,
			wantCacheWrite: 10,
			wantReasoning:  30,
			wantInputImage: 40,
		},
		{
			name:           "stream interaction.completed nested usage",
			payload:        `{"event_type":"interaction.completed","interaction":{"id":"i1","usage":{"total_input_tokens":10,"total_output_tokens":20,"total_thought_tokens":5,"total_cached_tokens":4,"total_tokens":35}}}`,
			wantPrompt:     10,
			wantCompletion: 25,
			wantTotal:      35,
			wantCached:     4,
			wantReasoning:  5,
		},
		{
			name:           "stream finish metadata.total_usage",
			payload:        `{"event_type":"finish","metadata":{"total_usage":{"total_input_tokens":2,"total_output_tokens":6,"total_thought_tokens":3,"total_cached_tokens":1,"total_tokens":11}}}`,
			wantPrompt:     2,
			wantCompletion: 9,
			wantTotal:      11,
			wantCached:     1,
			wantReasoning:  3,
		},
		{
			name:           "openai-style usage where total_output already includes reasoning",
			payload:        `{"usage":{"input_tokens":10,"output_tokens":8,"reasoning_tokens":3,"total_tokens":18}}`,
			wantPrompt:     10,
			wantCompletion: 8,
			wantTotal:      18,
			wantReasoning:  3,
		},
		{
			name:           "negative and overflowing upstream numbers are safely clamped",
			payload:        `{"usage":{"total_input_tokens":-50,"total_output_tokens":9999999999999,"total_thought_tokens":-10}}`,
			wantPrompt:     0,
			wantCompletion: math.MaxInt32,
			wantTotal:      math.MaxInt32,
		},
		{
			name:           "official getting-started example accounts for omitted thought tokens in total_tokens",
			payload:        `{"usage":{"total_tokens":197,"total_input_tokens":8,"total_output_tokens":12}}`,
			wantPrompt:     8,
			wantCompletion: 189,
			wantTotal:      197,
			wantReasoning:  177,
		},
		{
			name:           "official create-interaction example with tool_use_tokens_by_modality",
			payload:        `{"usage":{"total_input_tokens":7,"total_output_tokens":20,"total_thought_tokens":22,"total_tokens":49,"total_tool_use_tokens":5,"input_tokens_by_modality":[{"modality":"text","tokens":7}],"tool_use_tokens_by_modality":[{"modality":"image","tokens":5}]}}`,
			wantPrompt:     12,
			wantCompletion: 42,
			wantTotal:      54,
			wantReasoning:  22,
			wantInputImage: 5,
		},
		{
			name:           "omitted input tokens with total_tokens does not misclassify input as output",
			payload:        `{"usage":{"total_input_tokens":0,"total_output_tokens":12,"total_tokens":197}}`,
			wantPrompt:     0,
			wantCompletion: 12,
			wantTotal:      197,
			wantReasoning:  0,
		},
		{
			name:           "cache-only usage preserves billable prompt tokens",
			payload:        `{"usage":{"total_input_tokens":0,"total_cached_tokens":1000,"total_output_tokens":0}}`,
			wantPrompt:     1000,
			wantCompletion: 0,
			wantTotal:      1000,
			wantCached:     1000,
		},
		{
			name:           "exclusive input with cache read and cache write is not misclassified as hidden output",
			payload:        `{"usage":{"input_tokens":100,"cache_read_tokens":5000,"cache_write_tokens":2000,"output_tokens":50,"total_tokens":7150}}`,
			wantPrompt:     7100,
			wantCompletion: 50,
			wantTotal:      7150,
			wantCached:     5000,
			wantCacheWrite: 2000,
			wantReasoning:  0,
		},
		{
			name:           "openai prefix-overlap cache write does not inflate completion tokens",
			payload:        `{"usage":{"prompt_tokens":6000,"cached_tokens":4000,"cache_write_tokens":4000,"completion_tokens":500,"total_tokens":6500}}`,
			wantPrompt:     6000,
			wantCompletion: 500,
			wantTotal:      6500,
			wantCached:     4000,
			wantCacheWrite: 4000,
			wantReasoning:  0,
		},
		{
			name:           "empty top-level usage does not shadow interaction.usage",
			payload:        `{"usage":{},"interaction":{"usage":{"total_input_tokens":10,"total_output_tokens":20,"total_tokens":30}}}`,
			wantPrompt:     10,
			wantCompletion: 20,
			wantTotal:      30,
		},
		{
			name:    "no usage returns nil",
			payload: `{"event_type":"step.delta","delta":{"type":"text_delta","text":"hi"}}`,
			wantNil: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseInteractionsUsage([]byte(tc.payload))
			if tc.wantNil {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			assert.Equal(t, tc.wantPrompt, got.PromptTokens)
			assert.Equal(t, tc.wantCompletion, got.CompletionTokens)
			assert.Equal(t, tc.wantTotal, got.TotalTokens)
			assert.Equal(t, tc.wantCached, got.PromptTokensDetails.CachedTokens)
			assert.Equal(t, tc.wantCacheWrite, got.PromptTokensDetails.CacheWriteTokens)
			assert.Equal(t, tc.wantReasoning, got.CompletionTokenDetails.ReasoningTokens)
			assert.Equal(t, tc.wantInputImage, got.PromptTokensDetails.ImageTokens)
		})
	}
}

func TestGeminiInteractionsHelper(t *testing.T) {
	service.InitHttpClient()
	gin.SetMode(gin.TestMode)
	batch, logConsume := common.BatchUpdateEnabled, common.LogConsumeEnabled
	common.BatchUpdateEnabled, common.LogConsumeEnabled = true, false
	t.Cleanup(func() { common.BatchUpdateEnabled, common.LogConsumeEnabled = batch, logConsume })

	nonStreamBody := `{"model":"agy/gemini-4-neon","input":"hello","previous_interaction_id":"prev_1","future_flag":true}`
	nonStreamResp := `{"id":"int_1","object":"interaction","model":"agy/gemini-4-neon","status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"hi"}]}],"usage":{"total_input_tokens":1000,"total_output_tokens":500,"total_thought_tokens":200,"total_tokens":1700}}`

	streamBody := `{"model":"agy/gemini-4-neon","input":"hello","stream":true}`
	streamSSE := strings.Join([]string{
		`event: interaction.created`,
		`id: evt_1`,
		`data: {"event_type":"interaction.created","interaction":{"id":"int_2","model":"agy/gemini-4-neon"}}`,
		``,
		`event: step.delta`,
		`data: {"event_type":"step.delta","index":0,"delta":{"type":"text_delta","text":"world"}}`,
		``,
		`event: interaction.completed`,
		`data: {"event_type":"interaction.completed","interaction":{"id":"int_2","status":"completed","usage":{"total_input_tokens":1000,"total_output_tokens":500,"total_tokens":1500}}}`,
		``,
		`event: done`,
		`data: [DONE]`,
		``,
	}, "\n") + "\n"

	t.Run("non-stream passthrough via ChannelTypeNewAPI strips client key and settles usage", func(t *testing.T) {
		var gotPath, gotQuery, gotAuth, gotGoogKey string
		var gotBody []byte
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotQuery = r.URL.RawQuery
			gotAuth = r.Header.Get("Authorization")
			gotGoogKey = r.Header.Get("x-goog-api-key")
			gotBody, _ = io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, nonStreamResp)
		}))
		t.Cleanup(upstream.Close)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/interactions?key=sk-user-token&trace=1", strings.NewReader(nonStreamBody))
		c.Request.Header.Set("Content-Type", "application/json")
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "agy/gemini-4-neon")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeNewAPI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyChannelKey, "cpa-upstream-key")

		req, err := helper.GetAndValidateGeminiInteractionsRequest(c)
		require.NoError(t, err)
		info := relaycommon.GenRelayInfoGeminiInteractions(c, req)
		billing := &recordedSettlement{}
		info.Billing = billing
		info.PriceData.ModelRatio = 1
		info.PriceData.CompletionRatio = 2
		info.PriceData.GroupRatioInfo.GroupRatio = 1
		info.PriceData.CacheRatio = 1
		info.PriceData.CacheCreationRatio = 1

		apiErr := GeminiInteractionsHelper(c, info)
		require.Nil(t, apiErr)
		assert.Equal(t, "/v1beta/interactions", gotPath)
		assert.Equal(t, "trace=1", gotQuery)
		assert.Equal(t, "Bearer cpa-upstream-key", gotAuth)
		assert.Equal(t, "cpa-upstream-key", gotGoogKey)
		assert.Equal(t, nonStreamBody, string(gotBody))
		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Equal(t, nonStreamResp, recorder.Body.String())
		// 1000 prompt + (500 + 200) completion * 2 = 2400
		assert.Equal(t, []int{2400}, billing.settled)
	})

	t.Run("stream SSE passthrough preserves event and id lines verbatim and settles usage", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, streamSSE)
		}))
		t.Cleanup(upstream.Close)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/interactions", strings.NewReader(streamBody))
		c.Request.Header.Set("Content-Type", "application/json")
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "agy/gemini-4-neon")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeNewAPI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyChannelKey, "cpa-upstream-key")

		req, err := helper.GetAndValidateGeminiInteractionsRequest(c)
		require.NoError(t, err)
		info := relaycommon.GenRelayInfoGeminiInteractions(c, req)
		billing := &recordedSettlement{}
		info.Billing = billing
		info.PriceData.ModelRatio = 1
		info.PriceData.CompletionRatio = 2
		info.PriceData.GroupRatioInfo.GroupRatio = 1
		info.PriceData.CacheRatio = 1
		info.PriceData.CacheCreationRatio = 1

		apiErr := GeminiInteractionsHelper(c, info)
		require.Nil(t, apiErr)
		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Contains(t, recorder.Header().Get("Content-Type"), "text/event-stream")
		assert.Equal(t, streamSSE, recorder.Body.String())
		require.NotNil(t, info.ResponseModel)
		assert.Equal(t, "agy/gemini-4-neon", info.ResponseModel.ReturnedModel)
		assert.Equal(t, string(relaycommon.ResponseOutcomeCompleted), info.StreamStatus.ResponseOutcome())
		// 1000 prompt + 500 completion * 2 = 2000
		assert.Equal(t, []int{2000}, billing.settled)
	})

	t.Run("upstream error preserves status code without settling", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"message":"rate limited","type":"rate_limit_error"}}`)
		}))
		t.Cleanup(upstream.Close)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/interactions", strings.NewReader(nonStreamBody))
		c.Request.Header.Set("Content-Type", "application/json")
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "agy/gemini-4-neon")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeNewAPI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyChannelKey, "cpa-upstream-key")

		req, err := helper.GetAndValidateGeminiInteractionsRequest(c)
		require.NoError(t, err)
		info := relaycommon.GenRelayInfoGeminiInteractions(c, req)
		billing := &recordedSettlement{}
		info.Billing = billing

		apiErr := GeminiInteractionsHelper(c, info)
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
		assert.Empty(t, billing.settled)
	})

	t.Run("stream merges partial usage across frames without losing earlier input or cache counts", func(t *testing.T) {
		partialSSE := strings.Join([]string{
			`event: interaction.created`,
			`data: {"event_type":"interaction.created","interaction":{"id":"int_3","model":"agy/gemini-4-neon","usage":{"total_input_tokens":50000,"total_cached_tokens":40000}}}`,
			``,
			`event: step.stop`,
			`data: {"event_type":"step.stop","usage":{"total_thought_tokens":500}}`,
			``,
			`event: interaction.completed`,
			`data: {"event_type":"interaction.completed","interaction":{"id":"int_3","status":"completed","usage":{"total_output_tokens":300}}}`,
			``,
		}, "\n") + "\n"
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, partialSSE)
		}))
		t.Cleanup(upstream.Close)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/interactions", strings.NewReader(streamBody))
		c.Request.Header.Set("Content-Type", "application/json")
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "agy/gemini-4-neon")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeNewAPI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyChannelKey, "cpa-upstream-key")

		req, err := helper.GetAndValidateGeminiInteractionsRequest(c)
		require.NoError(t, err)
		info := relaycommon.GenRelayInfoGeminiInteractions(c, req)
		billing := &recordedSettlement{}
		info.Billing = billing
		info.PriceData.ModelRatio = 1
		info.PriceData.CompletionRatio = 2
		info.PriceData.GroupRatioInfo.GroupRatio = 1
		info.PriceData.CacheRatio = 0.1
		info.PriceData.CacheCreationRatio = 1.25

		apiErr := GeminiInteractionsHelper(c, info)
		require.Nil(t, apiErr)
		// uncached input (10000*1) + cached (40000*0.1) + (output 300 + thought 500)*2 = 15600
		assert.Equal(t, []int{15600}, billing.settled)
	})

	t.Run("stream truncated without usage still bills estimated input and output including ThoughtSummaryDelta content object", func(t *testing.T) {
		truncatedSSE := strings.Join([]string{
			`event: step.delta`,
			`data: {"event_type":"step.delta","index":0,"delta":{"type":"thought_summary","content":{"type":"text","text":"reasoning summary from official schema"}}}`,
			``,
			`event: interaction.status_update`,
			`data: {"event_type":"interaction.status_update","interaction_id":"int_5","status":"incomplete"}`,
			``,
		}, "\n") + "\n"
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, truncatedSSE)
		}))
		t.Cleanup(upstream.Close)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/interactions", strings.NewReader(streamBody))
		c.Request.Header.Set("Content-Type", "application/json")
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "agy/gemini-4-neon")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeNewAPI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyChannelKey, "cpa-upstream-key")

		req, err := helper.GetAndValidateGeminiInteractionsRequest(c)
		require.NoError(t, err)
		info := relaycommon.GenRelayInfoGeminiInteractions(c, req)
		billing := &recordedSettlement{}
		info.Billing = billing
		info.PriceData.ModelRatio = 1
		info.PriceData.CompletionRatio = 2
		info.PriceData.GroupRatioInfo.GroupRatio = 1
		info.PriceData.CacheRatio = 1
		info.PriceData.CacheCreationRatio = 1

		apiErr := GeminiInteractionsHelper(c, info)
		require.Nil(t, apiErr)
		require.Len(t, billing.settled, 1)
		assert.Greater(t, billing.settled[0], 0)
	})

	t.Run("non-stream cache read, cache write, and thought tokens settle accurately", func(t *testing.T) {
		cachedResp := `{"id":"int_4","object":"interaction","status":"completed","usage":{"total_input_tokens":10000,"total_cached_tokens":6000,"cache_write_tokens":2000,"total_output_tokens":500,"total_thought_tokens":500,"total_tokens":11000,"grounding_tool_count":[{"type":"google_search","count":3}]}}`
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, cachedResp)
		}))
		t.Cleanup(upstream.Close)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/interactions", strings.NewReader(nonStreamBody))
		c.Request.Header.Set("Content-Type", "application/json")
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "agy/gemini-4-neon")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeNewAPI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyChannelKey, "cpa-upstream-key")

		req, err := helper.GetAndValidateGeminiInteractionsRequest(c)
		require.NoError(t, err)
		info := relaycommon.GenRelayInfoGeminiInteractions(c, req)
		billing := &recordedSettlement{}
		info.Billing = billing
		info.PriceData.ModelRatio = 1
		info.PriceData.CompletionRatio = 2
		info.PriceData.GroupRatioInfo.GroupRatio = 1
		info.PriceData.CacheRatio = 0.1
		info.PriceData.CacheCreationRatio = 1.25

		apiErr := GeminiInteractionsHelper(c, info)
		require.Nil(t, apiErr)
		// tokens: uncached (2000*1) + cache_read (6000*0.1) + cache_write (2000*1.25) + completion+thought (1000*2) = 7100
		// google_search surcharge: 3 * $14/1000 * 500000 = 21000 => total = 28100
		assert.Equal(t, []int{28100}, billing.settled)
		require.NotNil(t, info.ResponsesUsageInfo)
		assert.Equal(t, 3, info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolGoogleSearch].CallCount)
		assert.Equal(t, 1, info.ResponsesUsageInfo.BuiltInTools[relaycommon.GoogleSearchGroundedPromptTool].CallCount)
	})

	t.Run("split-frame openai-style reasoning usage does not double count thought tokens", func(t *testing.T) {
		splitOpenAISSE := strings.Join([]string{
			`event: interaction.created`,
			`data: {"event_type":"interaction.created","interaction":{"id":"int_6","usage":{"input_tokens":500}}}`,
			``,
			`event: interaction.completed`,
			`data: {"event_type":"interaction.completed","interaction":{"id":"int_6","status":"completed","usage":{"output_tokens":100,"reasoning_tokens":40,"total_tokens":600}}}`,
			``,
		}, "\n") + "\n"
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, splitOpenAISSE)
		}))
		t.Cleanup(upstream.Close)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/interactions", strings.NewReader(streamBody))
		c.Request.Header.Set("Content-Type", "application/json")
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "agy/gemini-4-neon")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeNewAPI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyChannelKey, "cpa-upstream-key")

		req, err := helper.GetAndValidateGeminiInteractionsRequest(c)
		require.NoError(t, err)
		info := relaycommon.GenRelayInfoGeminiInteractions(c, req)
		billing := &recordedSettlement{}
		info.Billing = billing
		info.PriceData.ModelRatio = 1
		info.PriceData.CompletionRatio = 2
		info.PriceData.GroupRatioInfo.GroupRatio = 1
		info.PriceData.CacheRatio = 1
		info.PriceData.CacheCreationRatio = 1

		apiErr := GeminiInteractionsHelper(c, info)
		require.Nil(t, apiErr)
		// 500 input + 100 output (already includes 40 reasoning) * 2 = 700
		assert.Equal(t, []int{700}, billing.settled)
		status, ok := common.GetContextKeyType[*relaycommon.StreamStatus](c, constant.ContextKeyResponseStreamStatus)
		require.True(t, ok)
		assert.True(t, status.OutcomeSnapshot().ExpectsTerminal)
		assert.Equal(t, string(relaycommon.ResponseOutcomeCompleted), status.ResponseOutcome())
	})

	t.Run("usageMetadata missing promptTokenCount syncs BillingUsage with fallback prompt", func(t *testing.T) {
		geminiMetaResp := `{"id":"int_7","object":"interaction","usageMetadata":{"promptTokenCount":0,"candidatesTokenCount":50,"totalTokenCount":250}}`
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, geminiMetaResp)
		}))
		t.Cleanup(upstream.Close)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/interactions", strings.NewReader(nonStreamBody))
		c.Request.Header.Set("Content-Type", "application/json")
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "agy/gemini-4-neon")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeNewAPI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyChannelKey, "cpa-upstream-key")

		req, err := helper.GetAndValidateGeminiInteractionsRequest(c)
		require.NoError(t, err)
		info := relaycommon.GenRelayInfoGeminiInteractions(c, req)
		info.SetEstimatePromptTokens(100)
		billing := &recordedSettlement{}
		info.Billing = billing
		info.PriceData.ModelRatio = 1
		info.PriceData.CompletionRatio = 2
		info.PriceData.GroupRatioInfo.GroupRatio = 1
		info.PriceData.CacheRatio = 1
		info.PriceData.CacheCreationRatio = 1

		apiErr := GeminiInteractionsHelper(c, info)
		require.Nil(t, apiErr)
		// 100 fallback prompt + (50 candidates + 100 hidden thought) * 2 = 400
		assert.Equal(t, []int{400}, billing.settled)
	})

	t.Run("unsupported channel fails retryably without contacting upstream", func(t *testing.T) {
		called := false
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(upstream.Close)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/interactions", strings.NewReader(nonStreamBody))
		c.Request.Header.Set("Content-Type", "application/json")
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "agy/gemini-4-neon")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyChannelKey, "oai-key")

		req, err := helper.GetAndValidateGeminiInteractionsRequest(c)
		require.NoError(t, err)
		info := relaycommon.GenRelayInfoGeminiInteractions(c, req)
		info.Billing = &recordedSettlement{}
		info.BillingRequestInput = &billingexpr.RequestInput{}

		apiErr := GeminiInteractionsHelper(c, info)
		require.NotNil(t, apiErr)
		assert.False(t, called)
		assert.False(t, types.IsSkipRetryError(apiErr))
	})

	t.Run("multi-line SSE data event parses usage and model@effort modifier sets thinking_level", func(t *testing.T) {
		var gotReqBody map[string]any
		multiLineSSE := strings.Join([]string{
			`event: interaction.completed`,
			`data: {"event_type":"interaction.completed",`,
			`data:  "interaction":{"id":"int_ml","model":"gemini-3.1-pro-preview","status":"completed",`,
			`data:  "usage":{"total_input_tokens":400,"total_output_tokens":100,"total_tokens":500}}}`,
			``,
		}, "\n") + "\n"
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			_ = common.Unmarshal(raw, &gotReqBody)
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, multiLineSSE)
		}))
		t.Cleanup(upstream.Close)

		effBody := `{"model":"gemini-3.1-pro-preview@effort:high","input":"hello","stream":true}`
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/interactions", strings.NewReader(effBody))
		c.Request.Header.Set("Content-Type", "application/json")
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "gemini-3.1-pro-preview@effort:high")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeGemini)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyChannelKey, "goog-key")

		req, err := helper.GetAndValidateGeminiInteractionsRequest(c)
		require.NoError(t, err)
		info := relaycommon.GenRelayInfoGeminiInteractions(c, req)
		billing := &recordedSettlement{}
		info.Billing = billing
		info.PriceData.ModelRatio = 1
		info.PriceData.CompletionRatio = 2
		info.PriceData.GroupRatioInfo.GroupRatio = 1
		info.PriceData.CacheRatio = 1
		info.PriceData.CacheCreationRatio = 1

		apiErr := GeminiInteractionsHelper(c, info)
		require.Nil(t, apiErr)
		assert.Equal(t, "gemini-3.1-pro-preview", gotReqBody["model"])
		genCfg, ok := gotReqBody["generation_config"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "high", genCfg["thinking_level"])
		assert.Equal(t, multiLineSSE, recorder.Body.String())
		require.NotNil(t, info.ResponseModel)
		assert.Equal(t, "gemini-3.1-pro-preview", info.ResponseModel.ReturnedModel)
		assert.Equal(t, []int{600}, billing.settled)
	})
}
