package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel/newapi"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewAPIAdaptorGetRequestURLModelRewrite(t *testing.T) {
	adaptor := &newapi.Adaptor{}

	tests := []struct {
		name              string
		baseURL           string
		relayMode         int
		requestURLPath    string
		upstreamModelName string
		want              string
	}{
		{
			name:              "gemini v1beta generateContent maps bare model to slash upstream model",
			baseURL:           "https://cpa.us.xcodecli.com",
			relayMode:         relayconstant.RelayModeGemini,
			requestURLPath:    "/v1beta/models/gemini-4-neon:generateContent",
			upstreamModelName: "agy/gemini-4-neon",
			want:              "https://cpa.us.xcodecli.com/v1beta/models/agy/gemini-4-neon:generateContent",
		},
		{
			name:              "gemini v1beta streamGenerateContent preserves alt=sse and strips key",
			baseURL:           "https://cpa.us.xcodecli.com/",
			relayMode:         relayconstant.RelayModeGemini,
			requestURLPath:    "/v1beta/models/gemini-4-hydrogen:streamGenerateContent?key=sk-client-secret&alt=sse",
			upstreamModelName: "agy/gemini-4-hydrogen",
			want:              "https://cpa.us.xcodecli.com/v1beta/models/agy/gemini-4-hydrogen:streamGenerateContent?alt=sse",
		},
		{
			name:              "gemini v1beta percent-encoded colon preserves action suffix",
			baseURL:           "https://cpa.us.xcodecli.com",
			relayMode:         relayconstant.RelayModeGemini,
			requestURLPath:    "/v1beta/models/gemini-4-neon%3AgenerateContent",
			upstreamModelName: "agy/gemini-4-neon",
			want:              "https://cpa.us.xcodecli.com/v1beta/models/agy/gemini-4-neon:generateContent",
		},
		{
			name:              "gemini v1beta percent-encoded slash and colon with query",
			baseURL:           "https://cpa.us.xcodecli.com",
			relayMode:         relayconstant.RelayModeGemini,
			requestURLPath:    "/v1beta/models/agy%2Fgemini-4-carbon%3AstreamGenerateContent?key=sk-secret&alt=sse",
			upstreamModelName: "gemini-4-carbon",
			want:              "https://cpa.us.xcodecli.com/v1beta/models/gemini-4-carbon:streamGenerateContent?alt=sse",
		},
		{
			name:              "gemini v1beta slash origin model mapped to bare upstream model",
			baseURL:           "https://cpa.us.xcodecli.com",
			relayMode:         relayconstant.RelayModeGemini,
			requestURLPath:    "/v1beta/models/agy/gemini-4-carbon:generateContent",
			upstreamModelName: "gemini-4-carbon",
			want:              "https://cpa.us.xcodecli.com/v1beta/models/gemini-4-carbon:generateContent",
		},
		{
			name:              "gemini v1 models path rewrite",
			baseURL:           "https://cpa.us.xcodecli.com",
			relayMode:         relayconstant.RelayModeGemini,
			requestURLPath:    "/v1/models/gemini-helium:embedContent",
			upstreamModelName: "agy/gemini-helium",
			want:              "https://cpa.us.xcodecli.com/v1/models/agy/gemini-helium:embedContent",
		},
		{
			name:              "gemini models prefix stripped from upstream model",
			baseURL:           "https://cpa.us.xcodecli.com",
			relayMode:         relayconstant.RelayModeGemini,
			requestURLPath:    "/v1beta/models/gemini-4-neon:generateContent",
			upstreamModelName: "models/agy/gemini-4-neon",
			want:              "https://cpa.us.xcodecli.com/v1beta/models/agy/gemini-4-neon:generateContent",
		},
		{
			name:              "gemini operations path preserves operation suffix",
			baseURL:           "https://cpa.us.xcodecli.com",
			relayMode:         relayconstant.RelayModeGemini,
			requestURLPath:    "/v1beta/models/veo-3/operations/op-123",
			upstreamModelName: "upstream/veo-3",
			want:              "https://cpa.us.xcodecli.com/v1beta/models/upstream/veo-3/operations/op-123",
		},
		{
			name:              "gemini path without action suffix",
			baseURL:           "https://cpa.us.xcodecli.com",
			relayMode:         relayconstant.RelayModeGemini,
			requestURLPath:    "/v1beta/models/gemini-4-neon",
			upstreamModelName: "agy/gemini-4-neon",
			want:              "https://cpa.us.xcodecli.com/v1beta/models/agy/gemini-4-neon",
		},
		{
			name:              "empty upstream model preserves original path",
			baseURL:           "https://cpa.us.xcodecli.com",
			relayMode:         relayconstant.RelayModeGemini,
			requestURLPath:    "/v1beta/models/gemini-4-neon:generateContent",
			upstreamModelName: "",
			want:              "https://cpa.us.xcodecli.com/v1beta/models/gemini-4-neon:generateContent",
		},
		{
			name:              "openai engines embeddings path rewrites model",
			baseURL:           "https://cpa.us.xcodecli.com",
			relayMode:         relayconstant.RelayModeEmbeddings,
			requestURLPath:    "/v1/engines/text-embedding-ada-002/embeddings",
			upstreamModelName: "text-embedding-3-small",
			want:              "https://cpa.us.xcodecli.com/v1/engines/text-embedding-3-small/embeddings",
		},
		{
			name:              "chat completions path stays unchanged",
			baseURL:           "https://cpa.us.xcodecli.com",
			relayMode:         relayconstant.RelayModeChatCompletions,
			requestURLPath:    "/v1/chat/completions",
			upstreamModelName: "agy/gemini-4-neon",
			want:              "https://cpa.us.xcodecli.com/v1/chat/completions",
		},
		{
			name:              "gemini interactions strips sensitive key and keeps path",
			baseURL:           "https://cpa.us.xcodecli.com/",
			relayMode:         relayconstant.RelayModeGeminiInteractions,
			requestURLPath:    "/v1beta/interactions?key=sk-secret&foo=1",
			upstreamModelName: "agy/gemini-4-neon",
			want:              "https://cpa.us.xcodecli.com/v1beta/interactions?foo=1",
		},
		{
			name:              "alpha search stays fixed path",
			baseURL:           "https://cpa.us.xcodecli.com/",
			relayMode:         relayconstant.RelayModeAlphaSearch,
			requestURLPath:    "/v1/alpha/search",
			upstreamModelName: "gpt-6.2-sol",
			want:              "https://cpa.us.xcodecli.com/v1/alpha/search",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{
				RelayMode:      tt.relayMode,
				RequestURLPath: tt.requestURLPath,
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       constant.ChannelTypeNewAPI,
					ChannelBaseUrl:    tt.baseURL,
					UpstreamModelName: tt.upstreamModelName,
				},
			}
			got, err := adaptor.GetRequestURL(info)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestGeminiHelperChannelTypeNewAPIRewritesMappedModelInURLPath(t *testing.T) {
	service.InitHttpClient()
	gin.SetMode(gin.TestMode)
	batch, logConsume, streamTimeout := common.BatchUpdateEnabled, common.LogConsumeEnabled, constant.StreamingTimeout
	common.BatchUpdateEnabled, common.LogConsumeEnabled, constant.StreamingTimeout = true, false, 30
	t.Cleanup(func() {
		common.BatchUpdateEnabled, common.LogConsumeEnabled, constant.StreamingTimeout = batch, logConsume, streamTimeout
	})

	const reqBody = `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
	const respBody = `{"candidates":[{"content":{"role":"model","parts":[{"text":"OK"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":2,"totalTokenCount":12}}`
	const streamResp = "data: " + respBody + "\n\n"

	tests := []struct {
		name            string
		requestTarget   string
		isStream        bool
		passThroughBody bool
		wantPath        string
		wantQuery       string
	}{
		{
			name:            "generateContent rewrites mapped model in path",
			requestTarget:   "/v1beta/models/gemini-4-neon:generateContent",
			isStream:        false,
			passThroughBody: false,
			wantPath:        "/v1beta/models/agy/gemini-4-neon:generateContent",
			wantQuery:       "",
		},
		{
			name:            "streamGenerateContent with pass_through_body rewrites path and strips client key",
			requestTarget:   "/v1beta/models/gemini-4-neon:streamGenerateContent?key=sk-user-secret&alt=sse",
			isStream:        true,
			passThroughBody: true,
			wantPath:        "/v1beta/models/agy/gemini-4-neon:streamGenerateContent",
			wantQuery:       "alt=sse",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotPath, gotQuery string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				gotQuery = r.URL.RawQuery
				if tt.isStream {
					w.Header().Set("Content-Type", "text/event-stream")
					w.WriteHeader(http.StatusOK)
					_, _ = io.WriteString(w, streamResp)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, respBody)
			}))
			t.Cleanup(upstream.Close)

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, tt.requestTarget, strings.NewReader(reqBody))
			c.Request.Header.Set("Content-Type", "application/json")
			common.SetContextKey(c, constant.ContextKeyOriginalModel, "gemini-4-neon")
			common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeNewAPI)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
			common.SetContextKey(c, constant.ContextKeyChannelKey, "cpa-upstream-key")
			common.SetContextKey(c, constant.ContextKeyChannelModelMapping, `{"gemini-4-neon":"agy/gemini-4-neon"}`)
			common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{
				PassThroughBodyEnabled: tt.passThroughBody,
			})

			geminiReq := &dto.GeminiChatRequest{}
			require.NoError(t, common.UnmarshalBodyReusable(c, geminiReq))
			info := relaycommon.GenRelayInfoGemini(c, geminiReq)
			info.RelayMode = relayconstant.RelayModeGemini
			info.IsStream = tt.isStream
			billing := &recordedSettlement{}
			info.Billing = billing
			info.PriceData.ModelRatio = 1
			info.PriceData.CompletionRatio = 5
			info.PriceData.GroupRatioInfo.GroupRatio = 1
			info.PriceData.CacheRatio = 0.05
			info.PriceData.CacheCreationRatio = 1

			apiErr := GeminiHelper(c, info)
			require.Nil(t, apiErr)
			assert.Equal(t, tt.wantPath, gotPath)
			assert.Equal(t, tt.wantQuery, gotQuery)
			assert.Equal(t, http.StatusOK, recorder.Code)
			assert.NotEmpty(t, billing.settled)
		})
	}
}
