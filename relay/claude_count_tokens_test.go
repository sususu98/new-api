package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsClaudeCountTokensPath(t *testing.T) {
	assert.True(t, common.IsClaudeCountTokensPath("/v1/messages/count_tokens"))
	assert.True(t, common.IsClaudeCountTokensPath("/v1/messages/count_tokens?beta=true"))
	assert.True(t, common.IsClaudeCountTokensPath("/V1/Messages/Count_Tokens/"))
	assert.False(t, common.IsClaudeCountTokensPath("/v1/messages"))
	assert.False(t, common.IsClaudeCountTokensPath(""))
}

func TestClaudeCountTokensRelay(t *testing.T) {
	service.InitHttpClient()
	gin.SetMode(gin.TestMode)

	t.Run("rewrites mapped model, strips stream flag, skips billing, and returns upstream json", func(t *testing.T) {
		var gotPath, gotQuery, gotAPIKey string
		var gotBody map[string]any
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotQuery = r.URL.RawQuery
			gotAPIKey = r.Header.Get("x-api-key")
			raw, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			require.NoError(t, common.Unmarshal(raw, &gotBody))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"input_tokens":2095}`)
		}))
		t.Cleanup(upstream.Close)

		body := `{"model":"claude-alias","stream":true,"messages":[{"role":"user","content":"hello"}],"tools":[{"name":"lookup","input_schema":{"type":"object"}}]}`
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens?beta=true", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("model_mapping", `{"claude-alias":"claude-sonnet-4-5-20250929"}`)
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "claude-alias")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL+"/")
		common.SetContextKey(c, constant.ContextKeyChannelKey, "ant-key")

		req, err := helper.GetAndValidateClaudeRequest(c)
		require.NoError(t, err)
		info := relaycommon.GenRelayInfoClaude(c, req)
		assert.False(t, info.IsStream, "count_tokens must never enter SSE streaming mode")

		require.Nil(t, PrepareRequestBilling(c, info))
		assert.Zero(t, info.GetEstimatePromptTokens(), "free count_tokens must skip local prompt token estimation")
		assert.Nil(t, info.Billing)

		apiErr := ClaudeHelper(c, info)
		require.Nil(t, apiErr)
		assert.Equal(t, "/v1/messages/count_tokens", gotPath)
		assert.Equal(t, "beta=true", gotQuery)
		assert.Equal(t, "ant-key", gotAPIKey)
		assert.Equal(t, "claude-sonnet-4-5-20250929", gotBody["model"])
		assert.NotContains(t, gotBody, "stream")
		assert.Contains(t, gotBody, "tools")
		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.JSONEq(t, `{"input_tokens":2095}`, recorder.Body.String())
	})

	t.Run("unsupported non-claude channel fails retryably before upstream request", func(t *testing.T) {
		called := false
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(upstream.Close)

		body := `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hello"}]}`
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "claude-sonnet-4-5")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyChannelKey, "oai-key")

		req, err := helper.GetAndValidateClaudeRequest(c)
		require.NoError(t, err)
		info := relaycommon.GenRelayInfoClaude(c, req)

		apiErr := ClaudeHelper(c, info)
		require.NotNil(t, apiErr)
		assert.False(t, called)
		assert.False(t, types.IsSkipRetryError(apiErr))
	})
}
