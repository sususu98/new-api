package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDistributeShortCircuitsSyntheticProbeBeforeChannelSelection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const probePlugin = `export const meta = {
  apiVersion: 1,
  key: "rp-dist-probe",
  name: "Dist Probe",
  version: "1.0.0",
  author: { name: "Test" },
  optional: true,
};
export function ingress(ctx, req) {
  if (req.body && req.body.contents && req.body.contents[0]?.parts?.[0]?.text === "What is 17*23?") {
    return {
      action: "respond",
      ruleId: "jev_probe_healthcheck",
      response: { text: "391", reasoning: "17 * 23 = 391." },
      findings: [{ rule: "jev_probe_healthcheck", category: "probe_healthcheck", count: 1 }],
    };
  }
  return { action: "continue" };
}
`
	plug, err := jsplugin.DefaultRegistry.Register(probePlugin, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(plug.Meta.Key) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		request_plugin_setting.InstancesOption: `[{"id":"rp_dist","name":"DistProbe","plugin":"rp-dist-probe","enabled":true,"global":true}]`,
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: "[]"}))
	})

	// Build a real Gemini router with Distribute() and ZERO available channels.
	// If Distribute() tried to select a channel, it would fail with 503 instead of returning 200 "391".
	var nextHandlerCalls atomic.Int32
	router := gin.New()
	router.POST("/v1beta/models/*path",
		func(c *gin.Context) {
			c.Set(common.RequestIdKey, "req-dist-probe-1")
			c.Set("id", 443)
			c.Set("username", "chenju")
			common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
			c.Next()
		},
		Distribute(),
		func(c *gin.Context) {
			nextHandlerCalls.Add(1)
			c.Status(http.StatusTeapot)
		},
	)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPost,
		"/v1beta/models/agy-gemini-4-carbon:generateContent",
		strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"What is 17*23?"}]}]}`),
	)
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, int32(0), nextHandlerCalls.Load(), "synthetic probe must abort before channel selection and relay handler")
	assert.Contains(t, rec.Body.String(), `"text":"391"`)
	assert.Contains(t, rec.Body.String(), `"thought":true`)
	assert.Contains(t, rec.Body.String(), `"modelVersion":"agy-gemini-4-carbon"`)

	// Verify PreDistributeIngress caches its result for normal "continue" traffic so
	// controller.Relay's subsequent requestplugin.Ingress call does NOT re-run a non-idempotent patch!
	const patchOncePlugin = `export const meta = {
  apiVersion: 1,
  key: "rp-dist-patch-once",
  name: "Dist Patch Once",
  version: "1.0.0",
  author: { name: "Test" },
  optional: true,
};
export function ingress(ctx, req) {
  const prev = (req.body && req.body.messages && req.body.messages[0] && req.body.messages[0].content) || "";
  return {
    action: "continue",
    effects: [{ type: "json.patch", ops: [{ op: "replace", path: "/messages/0/content", value: prev + "+once" }] }],
    findings: [{ rule: "seen", count: 1 }],
  };
}
`
	patchPlug, err := jsplugin.DefaultRegistry.Register(patchOncePlugin, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(patchPlug.Meta.Key) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		request_plugin_setting.InstancesOption: `[{"id":"rp_cnt","name":"PatchOnce","plugin":"rp-dist-patch-once","enabled":true,"global":true}]`,
	}))

	rec2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(rec2)
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-5","messages":[{"role":"user","content":"hello"}]}`))
	c2.Request.Header.Set("Content-Type", "application/json")
	t.Cleanup(func() { common.CleanupBodyStorage(c2) })
	common.SetContextKey(c2, constant.ContextKeyUsingGroup, "default")

	handled := requestplugin.PreDistributeIngress(c2, "gpt-5")
	require.False(t, handled)
	steps, records, apiErr := requestplugin.Ingress(c2, types.RelayFormatOpenAI)
	require.Nil(t, apiErr)
	assert.Len(t, steps, 1)
	assert.Len(t, records, 1)
	bodyAfter, err := io.ReadAll(c2.Request.Body)
	require.NoError(t, err)
	assert.Contains(t, string(bodyAfter), `"content":"hello+once"`, "non-idempotent ingress patch must apply exactly once")
	assert.NotContains(t, string(bodyAfter), "hello+once+once", "subsequent Ingress must not re-run ingress")

	// Verify task-plugin claimed /v1/responses requests skip PreDistributeIngress completely
	// and reach the task handler (where SubmitIngress runs once).
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		request_plugin_setting.InstancesOption: `[{"id":"rp_dist","name":"DistProbe","plugin":"rp-dist-probe","enabled":true,"global":true}]`,
	}))
	var taskHandlerCalls atomic.Int32
	rec3 := httptest.NewRecorder()
	routerTask := gin.New()
	routerTask.POST("/v1/responses",
		func(c *gin.Context) {
			c.Set(common.RequestIdKey, "req-task-pinned-1")
			c.Set(jsplugin.ContextKeyPinnedEndpoint, jsplugin.PinnedEndpoint{Protocol: "openai_responses"})
			c.Set(contextKeyTaskPluginEndpointSelection, taskPluginEndpointSelection{
				Model: "sora-2",
				Channel: &model.Channel{
					Id:     99,
					Status: common.ChannelStatusEnabled,
					Type:   constant.ChannelTypeOpenAI,
					Models: "sora-2",
				},
			})
			common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
			c.Next()
		},
		Distribute(),
		func(c *gin.Context) {
			taskHandlerCalls.Add(1)
			c.Status(http.StatusTeapot)
		},
	)
	reqTask := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"sora-2","input":"What is 17*23?"}`))
	reqTask.Header.Set("Content-Type", "application/json")
	routerTask.ServeHTTP(rec3, reqTask)
	assert.Equal(t, http.StatusTeapot, rec3.Code, "task-plugin claimed /v1/responses must skip PreDistributeIngress and reach task handler")
	assert.Equal(t, int32(1), taskHandlerCalls.Load())
}
