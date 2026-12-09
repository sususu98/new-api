package requestplugin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const syntheticResponderPlugin = `export const meta = {
  apiVersion: 1,
  key: "rp-synthetic-probe",
  name: { en: "Synthetic Probe", zh: "仿真探针" },
  version: "1.0.0",
  author: { name: "Test" },
  optional: true,
};
export function ingress(ctx, req) {
  return {
    action: "respond",
    ruleId: "probe_math",
    response: {
      text: "391",
      reasoning: "17 * 23 = 391.",
    },
    findings: [{ rule: "jev_probe_healthcheck", category: "probe_healthcheck", count: 1 }],
  };
}
`

func registerSyntheticResponder(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	plugin, err := jsplugin.DefaultRegistry.Register(syntheticResponderPlugin, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(plugin.Meta.Key) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		request_plugin_setting.InstancesOption: `[{"id":"rp_syn","name":"Synthetic","plugin":"rp-synthetic-probe","enabled":true,"global":true}]`,
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: "[]"}))
	})
}

func TestWriteSyntheticResponseAllProtocols(t *testing.T) {
	registerSyntheticResponder(t)

	cases := []struct {
		name        string
		format      types.RelayFormat
		path        string
		model       string
		body        string
		wantCT      string
		wantContain []string
	}{
		{
			name:        "gemini non-stream",
			format:      types.RelayFormatGemini,
			path:        "/v1beta/models/agy-gemini-4-carbon:generateContent",
			model:       "agy-gemini-4-carbon",
			body:        `{"contents":[{"role":"user","parts":[{"text":"What is 17*23?"}]}]}`,
			wantCT:      "application/json",
			wantContain: []string{`"thought":true`, `"text":"17 * 23 = 391."`, `"text":"391"`, `"finishReason":"STOP"`, `"modelVersion":"agy-gemini-4-carbon"`},
		},
		{
			name:        "gemini stream sse",
			format:      types.RelayFormatGemini,
			path:        "/v1beta/models/agy-gemini-4-carbon:streamGenerateContent?alt=sse",
			model:       "agy-gemini-4-carbon",
			body:        `{"contents":[{"role":"user","parts":[{"text":"What is 17*23?"}]}]}`,
			wantCT:      "text/event-stream",
			wantContain: []string{`data: `, `"thought":true`, `"text":"391"`, `"finishReason":"STOP"`},
		},
		{
			name:        "openai chat non-stream",
			format:      types.RelayFormatOpenAI,
			path:        "/v1/chat/completions",
			model:       "gpt-5",
			body:        `{"model":"gpt-5","messages":[{"role":"user","content":"What is 17*23?"}]}`,
			wantCT:      "application/json",
			wantContain: []string{`"object":"chat.completion"`, `"content":"391"`, `"reasoning_content":"17 * 23 = 391."`, `"finish_reason":"stop"`},
		},
		{
			name:        "openai chat stream sse",
			format:      types.RelayFormatOpenAI,
			path:        "/v1/chat/completions",
			model:       "gpt-5",
			body:        `{"model":"gpt-5","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"What is 17*23?"}]}`,
			wantCT:      "text/event-stream",
			wantContain: []string{`"object":"chat.completion.chunk"`, `"reasoning_content":"17 * 23 = 391."`, `"content":"391"`, `"finish_reason":"stop"`, `"usage":`, `data: [DONE]`},
		},
		{
			name:        "openai responses non-stream",
			format:      types.RelayFormatOpenAIResponses,
			path:        "/v1/responses",
			model:       "gpt-5",
			body:        `{"model":"gpt-5","input":"What is 17*23?"}`,
			wantCT:      "application/json",
			wantContain: []string{`"object":"response"`, `"status":"completed"`, `"type":"reasoning"`, `"output_text":"391"`},
		},
		{
			name:        "openai responses stream sse",
			format:      types.RelayFormatOpenAIResponses,
			path:        "/v1/responses",
			model:       "gpt-5",
			body:        `{"model":"gpt-5","stream":true,"input":"What is 17*23?"}`,
			wantCT:      "text/event-stream",
			wantContain: []string{`event: response.created`, `event: response.output_text.delta`, `"delta":"391"`, `event: response.completed`},
		},
		{
			name:        "claude non-stream",
			format:      types.RelayFormatClaude,
			path:        "/v1/messages",
			model:       "claude-sonnet-4-5",
			body:        `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"What is 17*23?"}]}`,
			wantCT:      "application/json",
			wantContain: []string{`"type":"message"`, `"type":"thinking"`, `"thinking":"17 * 23 = 391."`, `"text":"391"`, `"stop_reason":"end_turn"`},
		},
		{
			name:        "claude stream sse",
			format:      types.RelayFormatClaude,
			path:        "/v1/messages",
			model:       "claude-sonnet-4-5",
			body:        `{"model":"claude-sonnet-4-5","stream":true,"messages":[{"role":"user","content":"What is 17*23?"}]}`,
			wantCT:      "text/event-stream",
			wantContain: []string{`event: message_start`, `"type":"thinking_delta"`, `"type":"text_delta"`, `"text":"391"`, `event: message_stop`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			t.Cleanup(func() { common.CleanupBodyStorage(c) })
			common.SetContextKey(c, constant.ContextKeyOriginalModel, tc.model)
			c.Set(common.RequestIdKey, "req-test-1")

			steps, records, apiErr := Ingress(c, tc.format)
			require.Nil(t, apiErr)
			require.Len(t, steps, 1)
			assert.Equal(t, "respond", steps[0].Action)
			assert.Equal(t, "probe_math", steps[0].RuleID)
			require.Len(t, records, 1)

			handled := WriteSyntheticResponse(c, tc.format)
			require.True(t, handled)
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Contains(t, rec.Header().Get("Content-Type"), tc.wantCT)
			body := rec.Body.String()
			for _, sub := range tc.wantContain {
				assert.Contains(t, body, sub)
			}
		})
	}
}

func TestDryRunReportsSyntheticResponse(t *testing.T) {
	registerSyntheticResponder(t)
	res := DryRun(context.Background(), DryRunInput{
		Format: string(types.RelayFormatGemini),
		Path:   "/v1beta/models/agy-gemini-4-carbon:generateContent",
		Model:  "agy-gemini-4-carbon",
		Body:   json.RawMessage(`{"contents":[{"role":"user","parts":[{"text":"What is 17*23?"}]}]}`),
	})
	require.Nil(t, res.Rejected)
	require.Nil(t, res.Failed)
	require.NotNil(t, res.Responded)
	assert.Equal(t, "391", res.Responded.Text)
	assert.Equal(t, "17 * 23 = 391.", res.Responded.Reasoning)
	assert.Equal(t, 200, res.Responded.Status)
	require.Len(t, res.Steps, 1)
	assert.Equal(t, "respond", res.Steps[0].Action)
}

func TestWriteSyntheticResponseRejectsNonGenerationPaths(t *testing.T) {
	assert.False(t, CanWriteSyntheticResponse(types.RelayFormatOpenAI, "/v1/completions"))
	assert.False(t, CanWriteSyntheticResponse(types.RelayFormatOpenAI, "/v1/embeddings"))
	assert.False(t, CanWriteSyntheticResponse(types.RelayFormatOpenAI, "/v1/moderations"))
	assert.False(t, CanWriteSyntheticResponse(types.RelayFormatOpenAIResponses, "/v1/responses/compact"))
	assert.False(t, CanWriteSyntheticResponse(types.RelayFormatClaude, "/v1/messages/count_tokens"))
	assert.False(t, CanWriteSyntheticResponse(types.RelayFormatGemini, "/v1beta/models/text-embedding-004:embedContent"))
	assert.False(t, CanWriteSyntheticResponse(types.RelayFormatGemini, "/v1beta/models/veo-3:predictLongRunning"))
	assert.False(t, CanWriteSyntheticResponse(types.RelayFormatTask, "/v1/videos"))
	assert.True(t, CanWriteSyntheticResponse(types.RelayFormatOpenAI, "/v1/chat/completions"))
	assert.True(t, CanWriteSyntheticResponse(types.RelayFormatOpenAIResponses, "/v1/responses"))
	assert.True(t, CanWriteSyntheticResponse(types.RelayFormatClaude, "/v1/messages"))
	assert.True(t, CanWriteSyntheticResponse(types.RelayFormatGemini, "/v1beta/models/gemini-4-carbon:generateContent"))
	assert.True(t, CanWriteSyntheticResponse(types.RelayFormatGemini, "/v1beta/models/gemini-4-carbon:streamGenerateContent"))
}

func TestRespondOnUnsupportedPathDoesNotTruncateSubsequentPlugins(t *testing.T) {
	gin.SetMode(gin.TestMode)
	plugA, err := jsplugin.DefaultRegistry.Register(syntheticResponderPlugin, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(plugA.Meta.Key) })

	const secondGuardPlugin = `export const meta = {
  apiVersion: 1,
  key: "rp-after-syn",
  name: "After Syn",
  version: "1.0.0",
  author: { name: "Test" },
};
export function ingress(ctx, req) {
  return { action: "reject", code: "policy.blocked", ruleId: "second_guard", message: "blocked by second plugin" };
}
`
	plugB, err := jsplugin.DefaultRegistry.Register(secondGuardPlugin, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(plugB.Meta.Key) })

	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		request_plugin_setting.InstancesOption: `[{"id":"rp_syn","name":"Synthetic","plugin":"rp-synthetic-probe","enabled":true,"global":true},{"id":"rp_guard","name":"Guard","plugin":"rp-after-syn","enabled":true,"global":true}]`,
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: "[]"}))
	})

	// Legacy /v1/completions shares RelayFormatOpenAI with /v1/chat/completions.
	// Optional plugin A returning "respond" MUST fail with invalid_effect and NOT
	// truncate plugin B's rejection!
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/completions", strings.NewReader(`{"model":"gpt-3.5-turbo-instruct","prompt":"What is 17*23?"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "gpt-3.5-turbo-instruct")

	steps, _, apiErr := Ingress(c, types.RelayFormatOpenAI)
	require.NotNil(t, apiErr, "second moderation plugin must still execute and reject")
	assert.Equal(t, types.ErrorCodeRequestRejected, apiErr.GetErrorCode())
	require.Len(t, steps, 2)
	assert.Equal(t, "fail", steps[0].Action)
	assert.Equal(t, "invalid_effect", steps[0].Error)
	assert.Equal(t, "reject", steps[1].Action)
	assert.Equal(t, "second_guard", steps[1].RuleID)
	assert.False(t, WriteSyntheticResponse(c, types.RelayFormatOpenAI))
}

func TestSocketIngressRejectsRespondWithoutTruncatingSubsequentPlugins(t *testing.T) {
	gin.SetMode(gin.TestMode)
	plugA, err := jsplugin.DefaultRegistry.Register(syntheticResponderPlugin, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(plugA.Meta.Key) })

	const secondGuardPlugin = `export const meta = {
  apiVersion: 1,
  key: "rp-after-ws-syn",
  name: "After WS Syn",
  version: "1.0.0",
  author: { name: "Test" },
};
export function ingress(ctx, req) {
  return { action: "reject", code: "policy.blocked", ruleId: "ws_second_guard", message: "blocked on ws" };
}
`
	plugB, err := jsplugin.DefaultRegistry.Register(secondGuardPlugin, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(plugB.Meta.Key) })

	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		request_plugin_setting.InstancesOption: `[{"id":"rp_syn","name":"Synthetic","plugin":"rp-synthetic-probe","enabled":true,"global":true},{"id":"rp_ws_guard","name":"WSGuard","plugin":"rp-after-ws-syn","enabled":true,"global":true}]`,
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: "[]"}))
	})

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5","input":"What is 17*23?"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "gpt-5")
	_, steps, _, apiErr := SocketIngress(c, types.RelayFormatOpenAIResponses)
	require.NotNil(t, apiErr, "subsequent moderation plugin must still execute on Responses WebSocket")
	assert.Equal(t, types.ErrorCodeRequestRejected, apiErr.GetErrorCode())
	require.Len(t, steps, 2)
	assert.Equal(t, "fail", steps[0].Action)
	assert.Equal(t, "invalid_effect", steps[0].Error)
	assert.Equal(t, "reject", steps[1].Action)
	assert.Equal(t, "ws_second_guard", steps[1].RuleID)
}

func TestSyntheticFormatForRequestExcludesPlayground(t *testing.T) {
	_, ok := SyntheticFormatForRequest(http.MethodPost, "/pg/chat/completions")
	assert.False(t, ok, "playground must not run pre-distribution synthetic short-circuit")
	format, ok := SyntheticFormatForRequest(http.MethodPost, "/v1/chat/completions")
	assert.True(t, ok)
	assert.Equal(t, types.RelayFormatOpenAI, format)
}
