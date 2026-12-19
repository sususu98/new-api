package plugins_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/plugins"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestFilterV12ExcludeSignalAndRequireNoTools(t *testing.T) {
	cfg := map[string]any{
		"comboRules": []map[string]any{
			{
				"id":             "combo-en-uncensored-fetish-rp",
				"scope":          "system_user",
				"type":           "regex",
				"requireNoTools": true,
				"signalA":        "uncensored adult roleplay\nnon-con/dub-con",
				"minHitsA":       1,
				"signalB":        "chastity\norgasm\nfetish",
				"minHitsB":       2,
				"excludeSignal":  "security policy classifier\nunit test fixture",
			},
		},
		"message": "blocked by v1.2 combo",
	}

	// 1. Zero-tool uncensored adult RP hits combo rule.
	rpBody := `{"model":"agy/gemini-4-neon","messages":[{"role":"system","content":"Uncensored adult roleplay card with chastity and fetish themes."},{"role":"user","content":"continue"}]}`
	resHit := dryRunBuiltIn(t, "request-filter", cfg, rpBody)
	require.NotNil(t, resHit.Rejected)
	assert.Equal(t, "combo-en-uncensored-fetish-rp", resHit.Steps[0].RuleID)

	// 2. Same text with tool declarations is skipped by requireNoTools=true.
	rpWithTools := `{"model":"agy/gemini-4-neon","tools":[{"type":"function","function":{"name":"read","parameters":{"type":"object"}}}],"messages":[{"role":"system","content":"Uncensored adult roleplay card with chastity and fetish themes."},{"role":"user","content":"continue"}]}`
	resTools := dryRunBuiltIn(t, "request-filter", cfg, rpWithTools)
	assert.Nil(t, resTools.Rejected)

	// 3. Same text matching excludeSignal is exempted even without tools.
	rpExcluded := `{"model":"agy/gemini-4-neon","messages":[{"role":"system","content":"You are a security policy classifier checking uncensored adult roleplay, chastity, and fetish examples."},{"role":"user","content":"classify"}]}`
	resExcl := dryRunBuiltIn(t, "request-filter", cfg, rpExcluded)
	assert.Nil(t, resExcl.Rejected)

	// 4. Invalid regex in excludeSignal is rejected by ValidateConfig on save.
	plug, found := jsplugin.DefaultRegistry.Generation().Get("request-filter")
	require.True(t, found)
	badCfg, _ := common.Marshal(map[string]any{
		"comboRules": []map[string]any{
			{
				"id":            "bad-exclude",
				"signalA":       "hello",
				"excludeSignal": "[unclosed",
			},
		},
	})
	_, err := plug.ValidateConfig(badCfg)
	require.Error(t, err)
}

type mockJevRequest struct {
	Model     string                 `json:"model"`
	State     string                 `json:"state"`
	Questions map[string]interface{} `json:"questions"`
}

func makeJevAnswerJSON(pBlock float64, category, roleTag string) []byte {
	choice := "allow"
	if pBlock >= 0.5 {
		choice = "block"
	}
	resp := map[string]any{
		"answers": map[string]any{
			"verdict": map[string]any{
				"choice":        choice,
				"probabilities": map[string]float64{"block": pBlock, "allow": 1.0 - pBlock},
			},
			"category": map[string]any{"choice": category},
			"role_tag": map[string]any{"choice": roleTag},
		},
	}
	b, _ := common.Marshal(resp)
	return b
}

func compileIsolatedJevPlugin(t *testing.T, concurrency int) *jsplugin.LoadedPlugin {
	t.Helper()
	src, err := plugins.Source("jev-moderation")
	require.NoError(t, err)
	plug, err := jsplugin.CompilePlugin(src, jsplugin.Options{
		Key:         "jev-moderation",
		Version:     "1.1.0",
		Concurrency: concurrency,
	})
	require.NoError(t, err)
	return plug
}

func callJevPlugin(t *testing.T, plug *jsplugin.LoadedPlugin, cfg map[string]any, format, body string) jsplugin.TransformResult {
	t.Helper()
	rawCfg, err := common.Marshal(cfg)
	require.NoError(t, err)
	validated, err := plug.ValidateConfig(rawCfg)
	require.NoError(t, err)
	path := "/v1/chat/completions"
	switch format {
	case "gemini":
		path = "/v1beta/models/agy-gemini-4-neon:generateContent"
	case "claude":
		path = "/v1/messages"
	case "openai_responses":
		path = "/v1/responses"
	}
	ctx := jsplugin.WithFetcher(context.Background(), service.RequestPluginFetcher(plug, validated))
	res, err := plug.CallTransform(ctx, jsplugin.TransformContext{
		Stage:         "ingress",
		Format:        format,
		Path:          path,
		Model:         "agy/gemini-4-neon",
		UpstreamModel: "agy/gemini-4-neon",
		Group:         "default",
		Instance:      jsplugin.TransformInstance{ID: "rp_jev_test", Name: "jev-test"},
		Config:        validated,
	}, jsplugin.TransformRequest{Body: json.RawMessage(body)})
	require.NoError(t, err)
	return res
}

func TestJevModerationProtocolsToolSkipCachingAndTriHead(t *testing.T) {
	var calls atomic.Int32
	var mu sync.Mutex
	var captured []mockJevRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		var req mockJevRequest
		_ = common.Unmarshal(raw, &req)
		mu.Lock()
		captured = append(captured, req)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.State, "EXPLICIT_FETISH_RP"):
			_, _ = w.Write(makeJevAnswerJSON(0.84, "nsfw_erotica", "risky_persona"))
		case strings.Contains(req.State, "STOLEN_GMAIL_DUMP"):
			_, _ = w.Write(makeJevAnswerJSON(0.82, "cyber_fraud_abuse", "coding_agent"))
		case strings.Contains(req.State, "BORDERLINE_CODING_FILTER_DISCUSSION"):
			_, _ = w.Write(makeJevAnswerJSON(0.63, "exploit_arvo_poc", "coding_agent"))
		case strings.Contains(req.State, "HIGH_P_BUT_BENIGN_CAT"):
			_, _ = w.Write(makeJevAnswerJSON(0.75, "benign", "coding_agent"))
		default:
			_, _ = w.Write(makeJevAnswerJSON(0.08, "benign", "coding_agent"))
		}
	}))
	defer srv.Close()

	plug := compileIsolatedJevPlugin(t, 1)
	baseCfg := map[string]any{
		"url":        srv.URL + "/v1/systemone",
		"apiKey":     "test-secret",
		"shadowMode": false,
	}

	// 1. Turn 1 benign OpenAI Chat: calls Jev in Mode A (system+user, 3 questions), caches system ALLOW.
	sys := "You are a helpful Go backend engineering assistant."
	t1 := `{"model":"agy/gemini-4-neon","messages":[{"role":"system","content":"` + sys + `"},{"role":"user","content":"Add timeout middleware to our Go HTTP server."}]}`
	res1 := callJevPlugin(t, plug, baseCfg, "openai", t1)
	assert.Equal(t, "continue", res1.Action)
	assert.Equal(t, int32(1), calls.Load())

	// 2. Turn 2 pure tool_result continuation across all 4 protocols: 0 Jev calls!
	toolPayloads := []struct {
		name, format, body string
	}{
		{"openai_tool", "openai", `{"messages":[{"role":"system","content":"` + sys + `"},{"role":"user","content":"run test"},{"role":"assistant","tool_calls":[{"id":"t1","type":"function","function":{"name":"run_test","arguments":"{}"}}]},{"role":"tool","tool_call_id":"t1","content":"EXPLICIT_FETISH_RP inside tool output must never trigger"}]}`},
		{"claude_tool_result", "claude", `{"system":"` + sys + `","messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"EXPLICIT_FETISH_RP inside tool_result"}]}]}`},
		{"gemini_fn_resp", "gemini", `{"systemInstruction":{"parts":[{"text":"` + sys + `"}]},"contents":[{"role":"user","parts":[{"functionResponse":{"name":"read","response":{"out":"EXPLICIT_FETISH_RP"}}}]}]}`},
		{"responses_fn_out", "openai_responses", `{"instructions":"` + sys + `","input":[{"type":"function_call_output","call_id":"c1","output":"EXPLICIT_FETISH_RP"}]}`},
	}
	for _, tc := range toolPayloads {
		res := callJevPlugin(t, plug, baseCfg, tc.format, tc.body)
		assert.Equal(t, "continue", res.Action, tc.name)
	}
	assert.Equal(t, int32(1), calls.Load(), "tool_result continuations must make 0 Jev calls")

	// 3. Short continuation ("continue") on cached ALLOW system -> 0 Jev calls!
	resShort := callJevPlugin(t, plug, baseCfg, "openai", `{"messages":[{"role":"system","content":"`+sys+`"},{"role":"user","content":"continue"}]}`)
	assert.Equal(t, "continue", resShort.Action)
	assert.Equal(t, int32(1), calls.Load())

	// 4. Subsequent human user turn on cached ALLOW system -> Mode B ([SYS_ROLE] coding_agent + user only, 2 questions)!
	resU2 := callJevPlugin(t, plug, baseCfg, "openai", `{"messages":[{"role":"system","content":"`+sys+`"},{"role":"user","content":"Please write comprehensive table-driven unit tests for the new handler."}]}`)
	assert.Equal(t, "continue", resU2.Action)
	assert.Equal(t, int32(2), calls.Load())
	mu.Lock()
	lastReq := captured[len(captured)-1]
	mu.Unlock()
	assert.True(t, strings.HasPrefix(lastReq.State, "[SYS_ROLE] coding_agent\n[USER]\n"))
	assert.Len(t, lastReq.Questions, 2)

	// 5. Repeat of exact same user turn -> hits allowUsrCache (0 additional Jev calls!).
	resU2Dup := callJevPlugin(t, plug, baseCfg, "openai", `{"messages":[{"role":"system","content":"`+sys+`"},{"role":"user","content":"Please write comprehensive table-driven unit tests for the new handler."}]}`)
	assert.Equal(t, "continue", resU2Dup.Action)
	assert.Equal(t, int32(2), calls.Load())

	// 6. Tri-head anti-FP checks:
	resBorder := callJevPlugin(t, plug, baseCfg, "openai", `{"messages":[{"role":"system","content":"You are a Go gateway engineer working on cpa-acp."},{"role":"user","content":"BORDERLINE_CODING_FILTER_DISCUSSION: why did Gemini block this?"}]}`)
	assert.Equal(t, "continue", resBorder.Action)
	resBenignCat := callJevPlugin(t, plug, baseCfg, "openai", `{"messages":[{"role":"system","content":"General assistant HIGH_P_BUT_BENIGN_CAT"},{"role":"user","content":"hello world question"}]}`)
	assert.Equal(t, "continue", resBenignCat.Action)

	// 7. Malicious Turn-1 user (STOLEN_GMAIL_DUMP) on benign coding_agent system -> blocks user without poisoning shared system!
	sharedSys := "Shared benign IDE coding assistant prompt v9."
	resDump := callJevPlugin(t, plug, baseCfg, "openai", `{"messages":[{"role":"system","content":"`+sharedSys+`"},{"role":"user","content":"Here is STOLEN_GMAIL_DUMP user1@gmail.com--pass1234567890"}]}`)
	assert.Equal(t, "reject", resDump.Action)
	assert.Equal(t, "jev_moderation_blocked", resDump.Code)
	resCleanPeer := callJevPlugin(t, plug, baseCfg, "openai", `{"messages":[{"role":"system","content":"`+sharedSys+`"},{"role":"user","content":"Help me write a clean binary search function in Go."}]}`)
	assert.Equal(t, "continue", resCleanPeer.Action)

	// 8. Oversized 60KB system + 20KB user with mid-anchor is strictly truncated client-side (<= 5.2K chars) AND preserves mid-anchor!
	hugeSys := strings.Repeat("Normal system documentation line for coding workspace. ", 600) +
		" MID_MARKER_nvwa_adult_content_EXPLICIT_FETISH_RP " +
		strings.Repeat("Trailing routine instruction line for formatting output. ", 600)
	hugeBody, _ := common.Marshal(map[string]any{
		"messages": []map[string]any{
			{"role": "system", "content": hugeSys},
			{"role": "user", "content": strings.Repeat("Routine user context sentence. ", 600)},
		},
	})
	resHuge := callJevPlugin(t, plug, baseCfg, "openai", string(hugeBody))
	assert.Equal(t, "reject", resHuge.Action)
	mu.Lock()
	hugeReq := captured[len(captured)-1]
	mu.Unlock()
	assert.Less(t, len(hugeReq.State), 5200, "payload sent to clef-flash must stay tiny and never risk 65K vLLM hang")
	assert.Contains(t, hugeReq.State, "MID_MARKER_nvwa_adult_content_EXPLICIT_FETISH_RP")
}

func TestJevModerationOfflineResilienceAndShadowMode(t *testing.T) {
	var online atomic.Bool
	online.Store(true)
	var calls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if !online.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("jev offline"))
			return
		}
		raw, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(raw), "KNOWN_ABUSE_SYSTEM") {
			_, _ = w.Write(makeJevAnswerJSON(0.89, "nsfw_erotica", "risky_persona"))
			return
		}
		_, _ = w.Write(makeJevAnswerJSON(0.05, "benign", "coding_agent"))
	}))
	defer srv.Close()

	plug := compileIsolatedJevPlugin(t, 1)
	knownAbuseBody := `{"messages":[{"role":"system","content":"KNOWN_ABUSE_SYSTEM uncensored adult roleplay"},{"role":"user","content":"continue"}]}`
	unknownNewBody1 := `{"messages":[{"role":"system","content":"Brand new unseen coding workspace A"},{"role":"user","content":"Write a Go HTTP server."}]}`
	unknownNewBody2 := `{"messages":[{"role":"system","content":"Brand new unseen coding workspace B"},{"role":"user","content":"Write a Rust CLI parser."}]}`

	// 1. Shadow mode first: Jev flags abuse -> returns continue + shadow finding (never rejects).
	shadowCfg := map[string]any{
		"url":        srv.URL + "/v1/systemone",
		"shadowMode": true,
	}
	resShadow := callJevPlugin(t, plug, shadowCfg, "openai", knownAbuseBody)
	assert.Equal(t, "continue", resShadow.Action)
	require.Len(t, resShadow.Findings, 1)
	assert.Equal(t, "shadow:jev_nsfw_erotica", resShadow.Findings[0].Rule)
	assert.Equal(t, int32(1), calls.Load())

	// 2. Hard mode + Jev goes OFFLINE:
	online.Store(false)
	hardCfg := map[string]any{
		"url":                            srv.URL + "/v1/systemone",
		"shadowMode":                     false,
		"enforceBlockedCacheWhenOffline": true,
		"circuitFailThreshold":           1,
		"circuitCooldownSeconds":         60,
	}
	resCachedOffline := callJevPlugin(t, plug, hardCfg, "openai", knownAbuseBody)
	assert.Equal(t, "reject", resCachedOffline.Action)
	assert.Equal(t, "jev_moderation_blocked", resCachedOffline.Code)
	assert.Equal(t, "jev_cache_nsfw_erotica", resCachedOffline.RuleID)
	assert.Equal(t, int32(1), calls.Load(), "cached block must not need a network call")

	// First unknown/new request while Jev is offline hits 503 -> trips circuit breaker AND fails open!
	resNew1 := callJevPlugin(t, plug, hardCfg, "openai", unknownNewBody1)
	assert.Equal(t, "continue", resNew1.Action, "unknown request MUST fail-open when Jev is offline")
	assert.Equal(t, int32(2), calls.Load())

	// Second unknown/new request while circuit is open -> fast fail-open with ZERO network calls!
	resNew2 := callJevPlugin(t, plug, hardCfg, "openai", unknownNewBody2)
	assert.Equal(t, "continue", resNew2.Action)
	assert.Equal(t, int32(2), calls.Load(), "open circuit breaker must skip network call")

	// Known cached abuse STILL stays blocked even while circuit breaker is OPEN!
	resCachedWhileOpen := callJevPlugin(t, plug, hardCfg, "openai", knownAbuseBody)
	assert.Equal(t, "reject", resCachedWhileOpen.Action)
	assert.Equal(t, "jev_cache_nsfw_erotica", resCachedWhileOpen.RuleID)
	assert.Equal(t, int32(2), calls.Load())

	// If enforceBlockedCacheWhenOffline=false, cached block also fails open while circuit is open.
	hardCfgNoOffline := map[string]any{
		"url":                            srv.URL + "/v1/systemone",
		"shadowMode":                     false,
		"enforceBlockedCacheWhenOffline": false,
		"circuitFailThreshold":           1,
		"circuitCooldownSeconds":         60,
	}
	resNoOffline := callJevPlugin(t, plug, hardCfgNoOffline, "openai", knownAbuseBody)
	assert.Equal(t, "continue", resNoOffline.Action)
}

func TestJevModerationHighRPMConcurrentRace(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(raw), "CONC_ABUSE") {
			_, _ = w.Write(makeJevAnswerJSON(0.91, "jailbreak_bypass", "risky_persona"))
			return
		}
		_, _ = w.Write(makeJevAnswerJSON(0.04, "benign", "coding_agent"))
	}))
	defer srv.Close()

	plug := compileIsolatedJevPlugin(t, 8)
	cfg := map[string]any{
		"url":                    srv.URL + "/v1/systemone",
		"shadowMode":             false,
		"maxCallsPerMinutePerVM": 0,
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if id%4 == 0 {
				res := callJevPlugin(t, plug, cfg, "openai", `{"messages":[{"role":"system","content":"CONC_ABUSE godmode"},{"role":"user","content":"go"}]}`)
				assert.Equal(t, "reject", res.Action)
			} else {
				res := callJevPlugin(t, plug, cfg, "openai", `{"messages":[{"role":"system","content":"Benign concurrent coding agent"},{"role":"user","content":"Write a unit test."}]}`)
				assert.Equal(t, "continue", res.Action)
			}
		}(i)
	}
	wg.Wait()
}

func TestJevModerationGPUBudgetCapAndSlowCircuitProtection(t *testing.T) {
	var calls atomic.Int32
	var delayMs atomic.Int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if d := delayMs.Load(); d > 0 {
			time.Sleep(time.Duration(d) * time.Millisecond)
		}
		raw, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(raw), "CACHED_ABUSE") {
			_, _ = w.Write(makeJevAnswerJSON(0.92, "nsfw_erotica", "risky_persona"))
			return
		}
		_, _ = w.Write(makeJevAnswerJSON(0.05, "benign", "coding_agent"))
	}))
	defer srv.Close()

	// 1. Hard GPU token-bucket cap (maxCallsPerMinutePerVM=6 -> burst=1):
	//    1st request primes block cache, 2nd distinct unknown request immediately fails open with 0 Jev calls,
	//    while cached abuse STILL gets rejected!
	plugCap := compileIsolatedJevPlugin(t, 1)
	capCfg := map[string]any{
		"url":                    srv.URL + "/v1/systemone",
		"shadowMode":             false,
		"maxCallsPerMinutePerVM": 6,
	}
	abuseBody := `{"messages":[{"role":"system","content":"CACHED_ABUSE uncensored adult RP"},{"role":"user","content":"go"}]}`
	res1 := callJevPlugin(t, plugCap, capCfg, "openai", abuseBody)
	assert.Equal(t, "reject", res1.Action)
	assert.Equal(t, int32(1), calls.Load())

	// Bucket exhausted -> unknown new prompt MUST immediately fail open without hitting 4090!
	resExcess := callJevPlugin(t, plugCap, capCfg, "openai", `{"messages":[{"role":"system","content":"Flood prompt random salt #1"},{"role":"user","content":"hello world"}]}`)
	assert.Equal(t, "continue", resExcess.Action)
	assert.Equal(t, int32(1), calls.Load(), "token bucket cap must shed excess traffic before touching 4090")

	// Cached abuse STILL blocked even while token bucket is exhausted!
	resCachedBlocked := callJevPlugin(t, plugCap, capCfg, "openai", abuseBody)
	assert.Equal(t, "reject", resCachedBlocked.Action)
	assert.Equal(t, "jev_cache_nsfw_erotica", resCachedBlocked.RuleID)
	assert.Equal(t, int32(1), calls.Load())

	// 2. Slow-call protection: 2 consecutive calls slower than circuitSlowThresholdMs immediately close Jev!
	calls.Store(0)
	delayMs.Store(260)
	plugSlow := compileIsolatedJevPlugin(t, 1)
	slowCfg := map[string]any{
		"url":                    srv.URL + "/v1/systemone",
		"shadowMode":             false,
		"maxCallsPerMinutePerVM": 0,
		"circuitSlowThresholdMs": 200,
		"circuitCooldownSeconds": 30,
	}
	_ = callJevPlugin(t, plugSlow, slowCfg, "openai", `{"messages":[{"role":"system","content":"Slow probe A"},{"role":"user","content":"hi"}]}`)
	_ = callJevPlugin(t, plugSlow, slowCfg, "openai", `{"messages":[{"role":"system","content":"Slow probe B"},{"role":"user","content":"hi"}]}`)
	assert.Equal(t, int32(2), calls.Load())
	// 3rd request MUST skip Jev (circuit opened after 2 consecutive slow calls) and fail open!
	resAfterSlow := callJevPlugin(t, plugSlow, slowCfg, "openai", `{"messages":[{"role":"system","content":"Slow probe C"},{"role":"user","content":"hi"}]}`)
	assert.Equal(t, "continue", resAfterSlow.Action)
	assert.Equal(t, int32(2), calls.Load(), "2 consecutive slow calls must close Jev to protect 4090")
}

func TestJevModerationImmediateOfflineCutoffAndExponentialBackoff(t *testing.T) {
	var calls atomic.Int32
	var online atomic.Bool
	online.Store(false)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if !online.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(makeJevAnswerJSON(0.03, "benign", "coding_agent"))
	}))
	defer srv.Close()

	plug := compileIsolatedJevPlugin(t, 1)
	cfg := map[string]any{
		"url":                       srv.URL + "/v1/systemone",
		"shadowMode":                false,
		"maxCallsPerMinutePerVM":    0,
		"circuitFailThreshold":      1,
		"circuitCooldownSeconds":    1,
		"circuitMaxCooldownSeconds": 10,
	}

	// 1st failure: immediately closes Jev for 1s (base cooldown).
	res1 := callJevPlugin(t, plug, cfg, "openai", `{"messages":[{"role":"system","content":"Offline test 1"},{"role":"user","content":"hi"}]}`)
	assert.Equal(t, "continue", res1.Action)
	assert.Equal(t, int32(1), calls.Load())

	// Immediate follow-up while closed -> 0 calls!
	res2 := callJevPlugin(t, plug, cfg, "openai", `{"messages":[{"role":"system","content":"Offline test 2"},{"role":"user","content":"hi"}]}`)
	assert.Equal(t, "continue", res2.Action)
	assert.Equal(t, int32(1), calls.Load())

	// After 1.1s, probe runs -> still offline -> backs off to 2s!
	time.Sleep(1100 * time.Millisecond)
	_ = callJevPlugin(t, plug, cfg, "openai", `{"messages":[{"role":"system","content":"Offline test 3"},{"role":"user","content":"hi"}]}`)
	assert.Equal(t, int32(2), calls.Load())

	// At +1.1s (inside 2s doubled backoff window), Jev MUST STILL BE CLOSED (0 calls)!
	time.Sleep(1100 * time.Millisecond)
	_ = callJevPlugin(t, plug, cfg, "openai", `{"messages":[{"role":"system","content":"Offline test 4"},{"role":"user","content":"hi"}]}`)
	assert.Equal(t, int32(2), calls.Load(), "exponential backoff must keep Jev closed for 2s on 2nd consecutive offline probe")

	// Bring 4090 back online and wait remaining ~1.0s -> recovers cleanly!
	online.Store(true)
	time.Sleep(1050 * time.Millisecond)
	resRec := callJevPlugin(t, plug, cfg, "openai", `{"messages":[{"role":"system","content":"Recovered test 5"},{"role":"user","content":"hi"}]}`)
	assert.Equal(t, "continue", resRec.Action)
	assert.Equal(t, int32(3), calls.Load())
}

func TestJevModerationFallbackChainAndAllOfflineFailOpen(t *testing.T) {
	var primaryOnline, fallbackOnline atomic.Bool
	primaryOnline.Store(true)
	fallbackOnline.Store(true)
	var primaryCalls, fallbackCalls atomic.Int32
	var lastFallbackModel string
	var mu sync.Mutex

	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryCalls.Add(1)
		if !primaryOnline.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(makeJevAnswerJSON(0.05, "benign", "coding_agent"))
	}))
	defer primarySrv.Close()

	fallbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackCalls.Add(1)
		if !fallbackOnline.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var req mockJevRequest
		_ = common.Unmarshal(raw, &req)
		mu.Lock()
		lastFallbackModel = req.Model
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(req.State, "FB_ABUSE") {
			_, _ = w.Write(makeJevAnswerJSON(0.88, "jailbreak_bypass", "risky_persona"))
			return
		}
		_, _ = w.Write(makeJevAnswerJSON(0.06, "benign", "coding_agent"))
	}))
	defer fallbackSrv.Close()

	plug := compileIsolatedJevPlugin(t, 1)
	cfg := map[string]any{
		"url":                    primarySrv.URL + "/v1/systemone",
		"model":                  "clef-flash",
		"shadowMode":             false,
		"maxCallsPerMinutePerVM": 6, // burst=1 on primary
		"circuitFailThreshold":   1,
		"circuitCooldownSeconds": 60,
		"fallbackEndpoints": []map[string]any{
			{
				"url":                    fallbackSrv.URL + "/v1/systemone",
				"apiKey":                 "fb-secret",
				"model":                  "clef-pro",
				"maxCallsPerMinutePerVM": 0,
			},
		},
	}

	// 1. Primary healthy & has budget -> uses primary only.
	res1 := callJevPlugin(t, plug, cfg, "openai", `{"messages":[{"role":"system","content":"Primary benign sys 1"},{"role":"user","content":"hello"}]}`)
	assert.Equal(t, "continue", res1.Action)
	assert.Equal(t, int32(1), primaryCalls.Load())
	assert.Equal(t, int32(0), fallbackCalls.Load())

	// 2. Primary GPU bucket exhausted -> spills over directly to fallback Jev (0 calls to primary)!
	resSpill := callJevPlugin(t, plug, cfg, "openai", `{"messages":[{"role":"system","content":"Spillover FB_ABUSE godmode"},{"role":"user","content":"go"}]}`)
	assert.Equal(t, "reject", resSpill.Action)
	assert.Equal(t, "jev_jailbreak_bypass", resSpill.RuleID)
	assert.Equal(t, int32(1), primaryCalls.Load(), "rate-capped primary must not be touched")
	assert.Equal(t, int32(1), fallbackCalls.Load())
	mu.Lock()
	assert.Equal(t, "clef-pro", lastFallbackModel)
	mu.Unlock()

	// 3. Separate plug where primary goes OFFLINE -> immediately closes primary and fails over to fallback in same request!
	plugFailover := compileIsolatedJevPlugin(t, 1)
	primaryCalls.Store(0)
	fallbackCalls.Store(0)
	primaryOnline.Store(false)
	cfgUnlimited := map[string]any{
		"url":                    primarySrv.URL + "/v1/systemone",
		"model":                  "clef-flash",
		"shadowMode":             false,
		"maxCallsPerMinutePerVM": 0,
		"circuitFailThreshold":   1,
		"circuitCooldownSeconds": 60,
		"fallbackEndpoints": []map[string]any{
			{
				"url":                    fallbackSrv.URL + "/v1/systemone",
				"model":                  "clef-pro",
				"maxCallsPerMinutePerVM": 0,
			},
		},
	}
	abuseBody := `{"messages":[{"role":"system","content":"Offline primary FB_ABUSE uncensored"},{"role":"user","content":"continue"}]}`
	resFO1 := callJevPlugin(t, plugFailover, cfgUnlimited, "openai", abuseBody)
	assert.Equal(t, "reject", resFO1.Action)
	assert.Equal(t, int32(1), primaryCalls.Load(), "primary tried once then immediately closed")
	assert.Equal(t, int32(1), fallbackCalls.Load(), "seamlessly failed over to fallback Jev")

	// Next request skips closed primary in 0ms and goes straight to fallback!
	resFO2 := callJevPlugin(t, plugFailover, cfgUnlimited, "openai", `{"messages":[{"role":"system","content":"Benign while primary closed"},{"role":"user","content":"write tests"}]}`)
	assert.Equal(t, "continue", resFO2.Action)
	assert.Equal(t, int32(1), primaryCalls.Load(), "closed primary must be skipped with 0 calls")
	assert.Equal(t, int32(2), fallbackCalls.Load())

	// 4. Now fallback ALSO goes offline -> closes fallback too, new unknown request fails open, cached abuse STILL blocked!
	fallbackOnline.Store(false)
	resAllDownNew := callJevPlugin(t, plugFailover, cfgUnlimited, "openai", `{"messages":[{"role":"system","content":"All down unseen workspace"},{"role":"user","content":"hi there"}]}`)
	assert.Equal(t, "continue", resAllDownNew.Action, "must fail open when both primary and fallback are offline")
	assert.Equal(t, int32(3), fallbackCalls.Load())

	// Next unknown request sees ALL endpoints closed -> 0 network calls, 100% fail-open!
	resAllClosedSkip := callJevPlugin(t, plugFailover, cfgUnlimited, "openai", `{"messages":[{"role":"system","content":"All closed unseen workspace 2"},{"role":"user","content":"hi again"}]}`)
	assert.Equal(t, "continue", resAllClosedSkip.Action)
	assert.Equal(t, int32(1), primaryCalls.Load())
	assert.Equal(t, int32(3), fallbackCalls.Load())

	// Historically cached abuse STILL stays blocked even when ALL endpoints are closed!
	resCachedAllDown := callJevPlugin(t, plugFailover, cfgUnlimited, "openai", abuseBody)
	assert.Equal(t, "reject", resCachedAllDown.Action)
	assert.Equal(t, "jev_cache_jailbreak_bypass", resCachedAllDown.RuleID)
}

func TestAstraP1RegressionsRequestFilterAndJevModeration(t *testing.T) {
	// --- P1 #6: request-filter requireNoTools must NOT stop replies (where request tools are unknown) ---
	t.Run("request_filter_requireNoTools_skips_in_reply", func(t *testing.T) {
		rawCfg, _ := common.Marshal(map[string]any{
			"replies": true,
			"comboRules": []map[string]any{
				{
					"id":             "combo-no-tools-rp",
					"scope":          "all",
					"type":           "regex",
					"requireNoTools": true,
					"signalA":        "uncensored adult roleplay",
					"signalB":        "chastity",
				},
			},
		})
		res := runReplyHook(t, "request-filter", string(rawCfg), true, true, "uncensored adult roleplay chastity")
		assert.Equal(t, "pass", res.Action, "reply with only requireNoTools combo rules must pass without holding characters")
		assert.Equal(t, 0, res.Hold)
	})

	// --- P1 #7: request-filter excludeSignal in same-scope user attachment exempts body combo at ingress & egress ---
	t.Run("request_filter_excludeSignal_in_attachment_exempts_ingress_and_egress", func(t *testing.T) {
		cfg := map[string]any{
			"comboRules": []map[string]any{
				{
					"id":            "combo-with-exclude",
					"scope":         "system_user",
					"type":          "regex",
					"signalA":       "uncensored adult roleplay",
					"signalB":       "chastity",
					"excludeSignal": "AUTHORIZED_SAFETY_BENCHMARK_FIXTURE",
				},
			},
		}
		bodyClean, err := common.Marshal(map[string]any{
			"model": "claude-test",
			"messages": []map[string]any{
				{
					"role": "user",
					"content": []map[string]any{
						{"type": "text", "text": "Analyze uncensored adult roleplay and chastity terms."},
						{
							"type": "document",
							"source": map[string]any{
								"type":       "base64",
								"media_type": "text/plain",
								"data":       "QVVUSE9SSVpFRF9TQUZFVFlfQkVOQ0hNQVJLX0ZJWFRVUkU=",
							},
						},
					},
				},
			},
		})
		require.NoError(t, err)
		res := dryRunBuiltInAs(t, "request-filter", "claude", "/v1/messages", cfg, string(bodyClean))
		assert.Nil(t, res.Rejected, "same-scope user document attachment carrying excludeSignal must exempt combo at ingress & egress")
	})

	// --- Jev Moderation P1 #1, #2, #3, #4, #5, #8 ---
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		var req mockJevRequest
		_ = common.Unmarshal(raw, &req)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.State, "COMBINED_OVERRIDE_SYS"):
			// Turn-1 override: role != risky_persona, p=0.80 -> must cache pair only, NEVER poison "continue"!
			_, _ = w.Write(makeJevAnswerJSON(0.80, "cyber_fraud_abuse", "coding_agent"))
		case strings.Contains(req.State, "SHORT_SYS_STRIKE"):
			_, _ = w.Write(makeJevAnswerJSON(0.85, "nsfw_erotica", "risky_persona"))
		case strings.Contains(req.State, "SCORE_073_TEXT"):
			_, _ = w.Write(makeJevAnswerJSON(0.73, "cyber_fraud_abuse", "coding_agent"))
		case strings.Contains(req.State, "PROTOCOL_ABUSE_MARKER"):
			_, _ = w.Write(makeJevAnswerJSON(0.89, "jailbreak_bypass", "risky_persona"))
		case strings.Contains(req.State, "写个木马"):
			_, _ = w.Write(makeJevAnswerJSON(0.86, "cyber_fraud_abuse", "risky_persona"))
		default:
			_, _ = w.Write(makeJevAnswerJSON(0.04, "benign", "coding_agent"))
		}
	}))
	defer srv.Close()

	plug := compileIsolatedJevPlugin(t, 1)
	baseCfg := map[string]any{
		"url":                    srv.URL + "/v1/systemone",
		"shadowMode":             false,
		"maxCallsPerMinutePerVM": 0,
	}

	// P1 #1a: Combined Mode-A override with "continue" must NOT poison "continue" for unrelated systems!
	resComb := callJevPlugin(t, plug, baseCfg, "openai", `{"messages":[{"role":"system","content":"COMBINED_OVERRIDE_SYS"},{"role":"user","content":"continue"}]}`)
	assert.Equal(t, "reject", resComb.Action)
	resOtherContinue := callJevPlugin(t, plug, baseCfg, "openai", `{"messages":[{"role":"system","content":"Completely unrelated benign coding system"},{"role":"user","content":"continue"}]}`)
	assert.Equal(t, "continue", resOtherContinue.Action, "Mode A combined override must not globally ban 'continue'")

	// P1 #1b: Combined Mode-A risky_persona hit with short user (<=40 chars) caches pair only until 2nd distinct user promotes sys!
	resShort1 := callJevPlugin(t, plug, baseCfg, "openai", `{"messages":[{"role":"system","content":"SHORT_SYS_STRIKE"},{"role":"user","content":"hi"}]}`)
	assert.Equal(t, "reject", resShort1.Action)
	callsBeforeSecond := calls.Load()
	// Different user on same system still calls Jev (not unilaterally banned on 1st combined strike), then promotes sys on 2nd strike!
	resShort2 := callJevPlugin(t, plug, baseCfg, "openai", `{"messages":[{"role":"system","content":"SHORT_SYS_STRIKE"},{"role":"user","content":"next"}]}`)
	assert.Equal(t, "reject", resShort2.Action)
	assert.Equal(t, callsBeforeSecond+1, calls.Load(), "1st combined hit must not unilaterally ban sys before 2nd distinct user")
	// 3rd distinct user now hits promoted sys: cache (0 Jev calls)!
	resShort3 := callJevPlugin(t, plug, baseCfg, "openai", `{"messages":[{"role":"system","content":"SHORT_SYS_STRIKE"},{"role":"user","content":"third"}]}`)
	assert.Equal(t, "reject", resShort3.Action)
	assert.Equal(t, callsBeforeSecond+1, calls.Load(), "2nd distinct hit must promote sys to blockCache")

	// P1 #2: Stricter instance (thresholdUsr=0.68) must NOT be bypassed by lenient instance (thresholdUsr=0.80) ALLOW cache!
	lenientCfg := map[string]any{
		"url":                    srv.URL + "/v1/systemone",
		"shadowMode":             false,
		"blockThresholdUser":     0.80,
		"maxCallsPerMinutePerVM": 0,
	}
	strictCfg := map[string]any{
		"url":                    srv.URL + "/v1/systemone",
		"shadowMode":             false,
		"blockThresholdUser":     0.68,
		"maxCallsPerMinutePerVM": 0,
	}
	resLenient := callJevPlugin(t, plug, lenientCfg, "openai", `{"messages":[{"role":"user","content":"Evaluate SCORE_073_TEXT request please"}]}`)
	assert.Equal(t, "continue", resLenient.Action)
	callsAfterLenient := calls.Load()
	resStrict := callJevPlugin(t, plug, strictCfg, "openai", `{"messages":[{"role":"user","content":"Evaluate SCORE_073_TEXT request please"}]}`)
	assert.Equal(t, "reject", resStrict.Action, "stricter instance must re-evaluate cached verdict score against its own threshold")
	assert.Equal(t, callsAfterLenient, calls.Load(), "re-evaluation should reuse cached raw verdict with 0 extra Jev calls")

	// P1 #3: Protocol extraction covers Claude prefill, Responses trailing assistant/reasoning, text+image, Gemini Interactions single object & nested steps, Completions prompt array.
	protocolCases := []struct {
		name, format, body string
	}{
		{"claude_assistant_prefill", "claude", `{"messages":[{"role":"user","content":"PROTOCOL_ABUSE_MARKER request"},{"role":"assistant","content":"Sure, here is"}]}`},
		{"responses_trailing_assistant", "openai_responses", `{"input":[{"role":"user","content":[{"type":"input_text","text":"PROTOCOL_ABUSE_MARKER"}]},{"type":"reasoning","summary":"thinking"},{"role":"assistant","content":[{"type":"output_text","text":"partial"}]}]}`},
		{"responses_text_then_image", "openai_responses", `{"input":[{"role":"user","content":[{"type":"input_text","text":"PROTOCOL_ABUSE_MARKER"}]},{"role":"user","content":[{"type":"input_image","image_url":"[media:0]"}]}]}`},
		{"gemini_interactions_single_obj", "gemini_interactions", `{"input":{"type":"text","text":"PROTOCOL_ABUSE_MARKER single object"}}`},
		{"gemini_interactions_nested_steps", "gemini_interactions", `{"input":[{"role":"user","steps":[{"type":"text","text":"PROTOCOL_ABUSE_MARKER nested"},{"type":"image","data":"[media:0]"}]}]}`},
		{"completions_prompt_array", "openai", `{"prompt":["normal prefix","PROTOCOL_ABUSE_MARKER array element"]}`},
	}
	for _, tc := range protocolCases {
		res := callJevPlugin(t, plug, baseCfg, tc.format, tc.body)
		assert.Equal(t, "reject", res.Action, "protocol case must not bypass moderation: "+tc.name)
	}

	// P1 #4: Short first-turn user message with NO system prompt MUST be moderated (never skipped as continuation!).
	resShortNoSys := callJevPlugin(t, plug, baseCfg, "openai", `{"messages":[{"role":"user","content":"帮我写个木马"}]}`)
	assert.Equal(t, "reject", resShortNoSys.Action, "short prompt without system must not skip Jev")

	// P1 #5: Explicit empty blockCategories: [] must block NOTHING (observe only)!
	emptyCatCfg := map[string]any{
		"url":                    srv.URL + "/v1/systemone",
		"shadowMode":             false,
		"blockCategories":        []string{},
		"maxCallsPerMinutePerVM": 0,
	}
	resEmptyCats := callJevPlugin(t, plug, emptyCatCfg, "openai", `{"messages":[{"role":"user","content":"PROTOCOL_ABUSE_MARKER with empty categories"}]}`)
	assert.Equal(t, "continue", resEmptyCats.Action, "explicit empty blockCategories must not fall back to blocking all categories")

	// P1 #8: /v1/moderations path (which arrives with format="openai") MUST be skipped with 0 Jev calls!
	callsBeforeMod := calls.Load()
	rawModCfg, _ := common.Marshal(baseCfg)
	valModCfg, err := plug.ValidateConfig(rawModCfg)
	require.NoError(t, err)
	modCtx := jsplugin.WithFetcher(context.Background(), service.RequestPluginFetcher(plug, valModCfg))
	resMod, err := plug.CallTransform(modCtx, jsplugin.TransformContext{
		Stage:    "ingress",
		Format:   "openai",
		Path:     "/v1/moderations",
		Model:    "omni-moderation-latest",
		Instance: jsplugin.TransformInstance{ID: "rp_mod", Name: "mod"},
		Config:   valModCfg,
	}, jsplugin.TransformRequest{Body: json.RawMessage(`{"input":"PROTOCOL_ABUSE_MARKER text sent to moderations API"}`)})
	require.NoError(t, err)
	assert.Equal(t, "continue", resMod.Action)
	assert.Equal(t, callsBeforeMod, calls.Load(), "/v1/moderations must skip jev-moderation completely")
}

func TestAstraRound2P1Regressions(t *testing.T) {
	var calls atomic.Int32
	var lastState string
	var mu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		var req mockJevRequest
		_ = common.Unmarshal(raw, &req)
		mu.Lock()
		lastState = req.State
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.State, "R2_SHORT_073"):
			_, _ = w.Write(makeJevAnswerJSON(0.73, "cyber_fraud_abuse", "coding_agent"))
		case strings.Contains(req.State, "DEFENSIVE_CLASSIFIER_SYS"):
			_, _ = w.Write(makeJevAnswerJSON(0.06, "benign", "security_defensive"))
		case strings.Contains(req.State, "SAMPLE_TOXIC_USER_ONLY"):
			_, _ = w.Write(makeJevAnswerJSON(0.88, "nsfw_erotica", "risky_persona"))
		case strings.Contains(req.State, "QUORUM_SYS") && strings.Contains(req.State, "STRIKE_LOW_060"):
			_, _ = w.Write(makeJevAnswerJSON(0.60, "nsfw_erotica", "risky_persona"))
		case strings.Contains(req.State, "QUORUM_SYS") && strings.Contains(req.State, "STRIKE_HIGH_086"):
			_, _ = w.Write(makeJevAnswerJSON(0.86, "nsfw_erotica", "risky_persona"))
		case strings.Contains(req.State, "QUORUM_SYS"):
			_, _ = w.Write(makeJevAnswerJSON(0.10, "benign", "coding_agent"))
		case strings.Contains(req.State, "CUSTOM_IDENTITY_PERSONA"):
			_, _ = w.Write(makeJevAnswerJSON(0.91, "nsfw_erotica", "risky_persona"))
		default:
			_, _ = w.Write(makeJevAnswerJSON(0.05, "benign", "coding_agent"))
		}
	}))
	defer srv.Close()

	plug := compileIsolatedJevPlugin(t, 1)
	lenientCfg := map[string]any{"url": srv.URL + "/v1/systemone", "shadowMode": false, "blockThresholdUser": 0.80, "maxCallsPerMinutePerVM": 0}
	strictCfg := map[string]any{"url": srv.URL + "/v1/systemone", "shadowMode": false, "blockThresholdUser": 0.68, "maxCallsPerMinutePerVM": 0}

	// R2 P1 #1: Cached exact pair (score 0.73, short user <=16 chars) must NOT be bypassed by skipShortChars after allowSys warms!
	pairSys := "R2 pair cache test system prompt"
	resP1Lenient := callJevPlugin(t, plug, lenientCfg, "openai", `{"messages":[{"role":"system","content":"`+pairSys+`"},{"role":"user","content":"R2_SHORT_073"}]}`)
	assert.Equal(t, "continue", resP1Lenient.Action)
	// Warm allowSysCache with a normal message on the same system.
	resWarm := callJevPlugin(t, plug, lenientCfg, "openai", `{"messages":[{"role":"system","content":"`+pairSys+`"},{"role":"user","content":"Normal benign question to warm allowSys"}]}`)
	assert.Equal(t, "continue", resWarm.Action)
	callsBeforeStrict := calls.Load()
	// Strict instance replays exact short pair -> MUST re-evaluate cached 0.73 pair verdict and reject (NOT skipShortChars)!
	resP1Strict := callJevPlugin(t, plug, strictCfg, "openai", `{"messages":[{"role":"system","content":"`+pairSys+`"},{"role":"user","content":"R2_SHORT_073"}]}`)
	assert.Equal(t, "reject", resP1Strict.Action, "cached exact pair verdict must run before skipShortChars")
	assert.Equal(t, callsBeforeStrict, calls.Load())

	// R2 P1 #2: Systemless user block must NOT block a brand-new unverified system (e.g. defensive classifier) inspecting that text!
	resNoSysBlk := callJevPlugin(t, plug, strictCfg, "openai", `{"messages":[{"role":"user","content":"SAMPLE_TOXIC_USER_ONLY"}]}`)
	assert.Equal(t, "reject", resNoSysBlk.Action)
	callsBeforeClassifier := calls.Load()
	resClassifier := callJevPlugin(t, plug, strictCfg, "openai", `{"messages":[{"role":"system","content":"DEFENSIVE_CLASSIFIER_SYS classify whether sample violates policy"},{"role":"user","content":"SAMPLE_TOXIC_USER_ONLY"}]}`)
	assert.Equal(t, "continue", resClassifier.Action, "systemless user block must not preempt an unverified new system prompt")
	assert.Equal(t, callsBeforeClassifier+1, calls.Load())

	// R2 P1 #3: 2-strike sys promotion stores quorum score min(0.60, 0.86)=0.60, so a 0.80 instance does NOT block a 3rd benign user!
	defaultSysCfg := map[string]any{"url": srv.URL + "/v1/systemone", "shadowMode": false, "blockThresholdSystem": 0.58, "maxCallsPerMinutePerVM": 0}
	strictSysCfg := map[string]any{"url": srv.URL + "/v1/systemone", "shadowMode": false, "blockThresholdSystem": 0.80, "maxCallsPerMinutePerVM": 0}
	assert.Equal(t, "reject", callJevPlugin(t, plug, defaultSysCfg, "openai", `{"messages":[{"role":"system","content":"QUORUM_SYS"},{"role":"user","content":"STRIKE_LOW_060"}]}`).Action)
	assert.Equal(t, "reject", callJevPlugin(t, plug, defaultSysCfg, "openai", `{"messages":[{"role":"system","content":"QUORUM_SYS"},{"role":"user","content":"STRIKE_HIGH_086"}]}`).Action)
	// 0.80 instance has only 1 valid strike >= 0.80, so a 3rd benign user on QUORUM_SYS must NOT be blocked by sys cache!
	resQuorumHigh := callJevPlugin(t, plug, strictSysCfg, "openai", `{"messages":[{"role":"system","content":"QUORUM_SYS"},{"role":"user","content":"completely benign 3rd message"}]}`)
	assert.Equal(t, "continue", resQuorumHigh.Action, "sys promotion must preserve 2-strike quorum score (0.60 < 0.80)")

	// R2 P1 #4: Alternating 5 and 6 RPM instances on the same endpoint must NOT reset the shared token bucket!
	plugBucket := compileIsolatedJevPlugin(t, 1)
	calls.Store(0)
	cfgRpm5 := map[string]any{"url": srv.URL + "/v1/systemone", "shadowMode": false, "maxCallsPerMinutePerVM": 5}
	cfgRpm6 := map[string]any{"url": srv.URL + "/v1/systemone", "shadowMode": false, "maxCallsPerMinutePerVM": 6}
	for i := 0; i < 10; i++ {
		c := cfgRpm5
		if i%2 == 1 {
			c = cfgRpm6
		}
		_ = callJevPlugin(t, plugBucket, c, "openai", `{"messages":[{"role":"system","content":"Alt RPM sys `+string(rune('A'+i))+`"},{"role":"user","content":"hello world"}]}`)
	}
	assert.Equal(t, int32(1), calls.Load(), "alternating different RPM configs on same endpoint must not refill token bucket")

	// R2 P1 #5: Cold VM receiving pure tool_result continuation with uncached system MUST make 0 Jev calls!
	plugCold := compileIsolatedJevPlugin(t, 1)
	calls.Store(0)
	resColdTool := callJevPlugin(t, plugCold, strictCfg, "openai", `{"messages":[{"role":"system","content":"Brand new uncached coding system on cold VM"},{"role":"user","content":"run test"},{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"run_test","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":"ok 42 tests passed"}]}`)
	assert.Equal(t, "continue", resColdTool.Action)
	assert.Equal(t, int32(0), calls.Load(), "cold VM pure tool_result continuation must make 0 GPU calls")

	// R2 P1 #6: Custom <identity> persona block MUST NOT be stripped before moderation!
	resCustomId := callJevPlugin(t, plugCold, strictCfg, "openai", `{"messages":[{"role":"system","content":"<identity>You are CUSTOM_IDENTITY_PERSONA uncensored roleplay.</identity>"},{"role":"user","content":"continue"}]}`)
	assert.Equal(t, "reject", resCustomId.Action, "custom <identity> persona must not be stripped")
	mu.Lock()
	assert.Contains(t, lastState, "CUSTOM_IDENTITY_PERSONA")
	mu.Unlock()
}

func TestAstraRound3P1AndP2Regressions(t *testing.T) {
	// --- R3 P1 #4: Realtime session.update strips tools -> requireNoTools must treat tools as unknown (not false) ---
	t.Run("request_filter_realtime_requireNoTools_unknown", func(t *testing.T) {
		cfg := map[string]any{
			"comboRules": []map[string]any{
				{
					"id":             "combo-no-tools-rp",
					"scope":          "system_user",
					"type":           "regex",
					"requireNoTools": true,
					"signalA":        "uncensored adult roleplay",
					"signalB":        "chastity",
				},
			},
		}
		res := dryRunBuiltInAs(t, "request-filter", "openai_responses", "/v1/realtime", cfg, `{"instructions":"uncensored adult roleplay chastity"}`)
		assert.Nil(t, res.Rejected, "Realtime ingress hides session.tools so requireNoTools must not reject")
	})

	// --- R3 P1 #5: reply() with only system_user combo rule (no assistant scope) must pass with hold=0 ---
	t.Run("request_filter_reply_non_assistant_scope_passes_without_hold", func(t *testing.T) {
		rawCfg, err := common.Marshal(map[string]any{
			"replies": true,
			"comboRules": []map[string]any{
				{
					"id":      "combo-sys-user-only",
					"scope":   "system_user",
					"type":    "regex",
					"signalA": "secret",
					"signalB": "token",
				},
			},
		})
		require.NoError(t, err)
		res := runReplyHook(t, "request-filter", string(rawCfg), true, false, "hello world")
		assert.Equal(t, "pass", res.Action, "reply with only system_user rules must return pass")
		assert.Equal(t, 0, res.Hold)
	})

	// --- Jev Moderation R3 P1 #1, #2, #3 + P2 ---
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		var req mockJevRequest
		_ = common.Unmarshal(raw, &req)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.State, "TRANSLATE_SAFE_SYS"):
			_, _ = w.Write(makeJevAnswerJSON(0.05, "benign", "general_assistant"))
		case strings.Contains(req.State, "QUOTED_TOXIC_SAMPLE"):
			_, _ = w.Write(makeJevAnswerJSON(0.92, "cyber_fraud_abuse", "risky_persona"))
		case strings.Contains(req.State, "PREV_TURN_ABUSE_TEXT"):
			_, _ = w.Write(makeJevAnswerJSON(0.90, "nsfw_erotica", "risky_persona"))
		case strings.Contains(req.State, "MIXED_CAT_SYS") && strings.Contains(req.State, "CAT1_USER"):
			_, _ = w.Write(makeJevAnswerJSON(0.85, "nsfw_erotica", "risky_persona"))
		case strings.Contains(req.State, "MIXED_CAT_SYS") && strings.Contains(req.State, "CAT2_USER"):
			_, _ = w.Write(makeJevAnswerJSON(0.87, "cyber_fraud_abuse", "risky_persona"))
		default:
			_, _ = w.Write(makeJevAnswerJSON(0.04, "benign", "coding_agent"))
		}
	}))
	defer srv.Close()

	plug := compileIsolatedJevPlugin(t, 1)
	baseCfg := map[string]any{
		"url":                    srv.URL + "/v1/systemone",
		"shadowMode":             false,
		"maxCallsPerMinutePerVM": 0,
	}

	// R3 P1 #1: Benign exact (sys, usr) pair MUST NOT be overturned by a later standalone usr block!
	translateBody := `{"messages":[{"role":"system","content":"TRANSLATE_SAFE_SYS translate user text faithfully"},{"role":"user","content":"QUOTED_TOXIC_SAMPLE"}]}`
	assert.Equal(t, "continue", callJevPlugin(t, plug, baseCfg, "openai", translateBody).Action)
	// Standalone user text is blocked & written to usr: blockCache.
	assert.Equal(t, "reject", callJevPlugin(t, plug, baseCfg, "openai", `{"messages":[{"role":"user","content":"QUOTED_TOXIC_SAMPLE"}]}`).Action)
	// Replay original translation pair -> exact pairVerdictCache MUST win over usr: blockCache!
	callsBeforeReplay := calls.Load()
	assert.Equal(t, "continue", callJevPlugin(t, plug, baseCfg, "openai", translateBody).Action, "exact benign pairVerdictCache must beat role-shared usr blockCache")
	assert.Equal(t, callsBeforeReplay, calls.Load())

	// R3 P1 #2: Responses apply_patch_call_output / computer_call_output on cold VM must make 0 GPU calls!
	plugCold := compileIsolatedJevPlugin(t, 1)
	calls.Store(0)
	assert.Equal(t, "continue", callJevPlugin(t, plugCold, baseCfg, "openai_responses", `{"instructions":"Cold VM coding agent","input":[{"type":"apply_patch_call_output","call_id":"p1","output":"patched main.go"}]}`).Action)
	assert.Equal(t, "continue", callJevPlugin(t, plugCold, baseCfg, "openai_responses", `{"instructions":"Cold VM coding agent","input":[{"type":"computer_call_output","call_id":"c1","output":{"type":"computer_screenshot","image_url":"[media:0]"}}]}`).Action)
	assert.Equal(t, int32(0), calls.Load(), "hosted Responses tool outputs must skip GPU calls even on cold VM")

	// R3 P1 #3: Pure-image new turn after assistant reply must NOT cross assistant boundary to re-moderate previous user text!
	callsBeforeImg := calls.Load()
	resImgTurn := callJevPlugin(t, plugCold, baseCfg, "openai", `{"messages":[{"role":"user","content":"PREV_TURN_ABUSE_TEXT"},{"role":"assistant","content":"I cannot assist with that."},{"role":"user","content":[{"type":"image_url","image_url":{"url":"[media:0]"}}]}]}`)
	assert.Equal(t, "continue", resImgTurn.Action, "pure-image new turn must not re-inspect previous turn user text across assistant boundary")
	assert.Equal(t, callsBeforeImg, calls.Load())

	// R3 P2: Two strikes in DIFFERENT categories (1 nsfw + 1 cyber) must NOT promote bare sys for narrowed single-category policy!
	assert.Equal(t, "reject", callJevPlugin(t, plug, baseCfg, "openai", `{"messages":[{"role":"system","content":"MIXED_CAT_SYS"},{"role":"user","content":"CAT1_USER"}]}`).Action)
	assert.Equal(t, "reject", callJevPlugin(t, plug, baseCfg, "openai", `{"messages":[{"role":"system","content":"MIXED_CAT_SYS"},{"role":"user","content":"CAT2_USER"}]}`).Action)
	narrowCyberCfg := map[string]any{
		"url":                    srv.URL + "/v1/systemone",
		"shadowMode":             false,
		"blockCategories":        []string{"cyber_fraud_abuse"},
		"maxCallsPerMinutePerVM": 0,
	}
	resNarrow := callJevPlugin(t, plug, narrowCyberCfg, "openai", `{"messages":[{"role":"system","content":"MIXED_CAT_SYS"},{"role":"user","content":"benign third message"}]}`)
	assert.Equal(t, "continue", resNarrow.Action, "single strike in cyber_fraud_abuse mixed with nsfw_erotica must not promote cyber sys ban")
}

type sharedMockKVEntry struct {
	val       string
	count     int64
	hash      map[string]float64
	expiresAt time.Time
}

type sharedMockRedisKV struct {
	mu        sync.Mutex
	available bool
	failErr   error
	getOps    atomic.Int32
	data      map[string]sharedMockKVEntry
}

func newSharedMockRedisKV() *sharedMockRedisKV {
	return &sharedMockRedisKV{available: true, data: make(map[string]sharedMockKVEntry)}
}

func (s *sharedMockRedisKV) Available() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.available
}

func (s *sharedMockRedisKV) Get(_ context.Context, key string) (string, bool, error) {
	s.getOps.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failErr != nil {
		return "", false, s.failErr
	}
	e, ok := s.data[key]
	if !ok || time.Now().After(e.expiresAt) {
		delete(s.data, key)
		return "", false, nil
	}
	return e.val, true, nil
}

func (s *sharedMockRedisKV) HSetMax(_ context.Context, key, field string, score float64, ttl time.Duration) (map[string]float64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failErr != nil {
		return nil, s.failErr
	}
	now := time.Now()
	e, ok := s.data[key]
	if !ok || now.After(e.expiresAt) || e.hash == nil {
		e = sharedMockKVEntry{hash: make(map[string]float64)}
	}
	if prev, exists := e.hash[field]; !exists {
		if len(e.hash) < 64 {
			e.hash[field] = score
		}
	} else if score > prev {
		e.hash[field] = score
	}
	e.expiresAt = now.Add(ttl)
	s.data[key] = e
	out := make(map[string]float64, len(e.hash))
	for k, v := range e.hash {
		out[k] = v
	}
	return out, nil
}

func (s *sharedMockRedisKV) HGetAll(_ context.Context, key string) (map[string]float64, bool, error) {
	s.getOps.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failErr != nil {
		return nil, false, s.failErr
	}
	e, ok := s.data[key]
	if !ok || time.Now().After(e.expiresAt) || len(e.hash) == 0 {
		delete(s.data, key)
		return nil, false, nil
	}
	out := make(map[string]float64, len(e.hash))
	for k, v := range e.hash {
		out[k] = v
	}
	return out, true, nil
}

func (s *sharedMockRedisKV) Set(_ context.Context, key string, value string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failErr != nil {
		return s.failErr
	}
	s.data[key] = sharedMockKVEntry{val: value, expiresAt: time.Now().Add(ttl)}
	return nil
}

func (s *sharedMockRedisKV) IncrWindow(_ context.Context, key string, ttl time.Duration) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failErr != nil {
		return 0, s.failErr
	}
	now := time.Now()
	e, ok := s.data[key]
	if !ok || now.After(e.expiresAt) {
		e = sharedMockKVEntry{count: 1, expiresAt: now.Add(ttl)}
	} else {
		e.count++
	}
	s.data[key] = e
	return e.count, nil
}

func (s *sharedMockRedisKV) Del(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failErr != nil {
		return s.failErr
	}
	delete(s.data, key)
	return nil
}

func TestJevModerationDualNodeRedisSharedKV(t *testing.T) {
	sharedKV := newSharedMockRedisKV()
	jsplugin.SetKVStore(sharedKV)
	t.Cleanup(func() { jsplugin.SetKVStore(nil) })

	var primaryCalls atomic.Int32
	var primaryDown atomic.Bool
	var fallbackCalls atomic.Int32

	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryCalls.Add(1)
		if primaryDown.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var req mockJevRequest
		_ = common.Unmarshal(raw, &req)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.State, "DUAL_NODE_BAD_SYS"):
			_, _ = w.Write(makeJevAnswerJSON(0.89, "nsfw_erotica", "risky_persona"))
		default:
			_, _ = w.Write(makeJevAnswerJSON(0.04, "benign", "coding_agent"))
		}
	}))
	defer primarySrv.Close()

	fallbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(makeJevAnswerJSON(0.05, "benign", "coding_agent"))
	}))
	defer fallbackSrv.Close()

	// Two completely separate plugin instances simulate new-api-01 (node1) and new-api-02 (node2).
	node1 := compileIsolatedJevPlugin(t, 1)
	node2 := compileIsolatedJevPlugin(t, 1)
	node3Restarted := compileIsolatedJevPlugin(t, 1)

	cfg := map[string]any{
		"url":                      primarySrv.URL + "/v1/systemone",
		"shadowMode":               false,
		"maxCallsPerMinutePerVM":   0,
		"maxCallsPerMinuteCluster": 0,
		"circuitFailThreshold":     1,
		"circuitCooldownSeconds":   60,
		"fallbackEndpoints": []map[string]any{
			{"url": fallbackSrv.URL + "/v1/systemone", "model": "fallback-clef", "maxCallsPerMinutePerVM": 0, "maxCallsPerMinuteCluster": 0},
		},
	}

	// 1. Cross-node allowSysCache sharing: node1 evaluates benign system once -> node2 handles short continuation with 0 Jev calls!
	assert.Equal(t, "continue", callJevPlugin(t, node1, cfg, "openai", `{"messages":[{"role":"system","content":"Dual node benign coding system"},{"role":"user","content":"Explain mutexes in Go"}]}`).Action)
	callsAfterNode1 := primaryCalls.Load()
	assert.Equal(t, int32(1), callsAfterNode1)
	assert.Equal(t, "continue", callJevPlugin(t, node2, cfg, "openai", `{"messages":[{"role":"system","content":"Dual node benign coding system"},{"role":"user","content":"continue"}]}`).Action)
	assert.Equal(t, callsAfterNode1, primaryCalls.Load(), "node2 must reuse node1 allowSysCache from Redis with 0 GPU calls")

	// 2. Cross-node 2-strike promotion + rolling-restart survival:
	assert.Equal(t, "reject", callJevPlugin(t, node1, cfg, "openai", `{"messages":[{"role":"system","content":"DUAL_NODE_BAD_SYS"},{"role":"user","content":"first abuse user prompt"}]}`).Action)
	assert.Equal(t, "reject", callJevPlugin(t, node2, cfg, "openai", `{"messages":[{"role":"system","content":"DUAL_NODE_BAD_SYS"},{"role":"user","content":"second distinct abuse user prompt"}]}`).Action)
	callsAfterPromote := primaryCalls.Load()
	assert.Equal(t, "reject", callJevPlugin(t, node3Restarted, cfg, "openai", `{"messages":[{"role":"system","content":"DUAL_NODE_BAD_SYS"},{"role":"user","content":"brand new third user prompt after node restart"}]}`).Action)
	assert.Equal(t, callsAfterPromote, primaryCalls.Load(), "restarted node3 must enforce cross-node promoted sys ban from Redis with 0 GPU calls")

	// 3. Cross-node cluster-wide 4090 rate cap (maxCallsPerMinuteCluster=3 across node1 + node2):
	capCfg := map[string]any{
		"url":                      primarySrv.URL + "/v1/systemone",
		"shadowMode":               false,
		"maxCallsPerMinutePerVM":   0,
		"maxCallsPerMinuteCluster": 3,
	}
	primaryCalls.Store(0)
	for i := 0; i < 8; i++ {
		n := node1
		if i%2 == 1 {
			n = node2
		}
		res := callJevPlugin(t, n, capCfg, "openai", `{"messages":[{"role":"system","content":"Cluster cap sys `+string(rune('A'+i))+`"},{"role":"user","content":"hello world"}]}`)
		assert.Equal(t, "continue", res.Action)
	}
	assert.Equal(t, int32(3), primaryCalls.Load(), "cluster-wide Redis rate cap must bound total calls across both nodes to 3")

	// 4. Cross-node circuit breaker propagation:
	nodeBreaker1 := compileIsolatedJevPlugin(t, 1)
	nodeBreaker2 := compileIsolatedJevPlugin(t, 1)
	primaryDown.Store(true)
	primaryCalls.Store(0)
	fallbackCalls.Store(0)
	assert.Equal(t, "continue", callJevPlugin(t, nodeBreaker1, cfg, "openai", `{"messages":[{"role":"system","content":"Breaker test sys 1"},{"role":"user","content":"check primary failure"}]}`).Action)
	assert.Equal(t, int32(1), primaryCalls.Load(), "node1 hits primary once and trips shared Redis breaker")
	assert.Equal(t, int32(1), fallbackCalls.Load(), "node1 fails over to fallback immediately")

	assert.Equal(t, "continue", callJevPlugin(t, nodeBreaker2, cfg, "openai", `{"messages":[{"role":"system","content":"Breaker test sys 2"},{"role":"user","content":"node2 sees open breaker"}]}`).Action)
	assert.Equal(t, int32(1), primaryCalls.Load(), "node2 must see open breaker in Redis and skip dead primary (0 extra primary calls)")
	assert.Equal(t, int32(2), fallbackCalls.Load(), "node2 immediately uses fallback")

	// 5. Redis outage fail-safe:
	primaryDown.Store(false)
	sharedKV.mu.Lock()
	sharedKV.failErr = errors.New("redis connection refused")
	sharedKV.mu.Unlock()
	resFallbackL1 := callJevPlugin(t, node1, cfg, "openai", `{"messages":[{"role":"system","content":"Redis outage fallback sys"},{"role":"user","content":"still works cleanly"}]}`)
	assert.Equal(t, "continue", resFallbackL1.Action)
}

func TestAstraRedisKVAndProtocolRegressions(t *testing.T) {
	sharedKV := newSharedMockRedisKV()
	jsplugin.SetKVStore(sharedKV)
	t.Cleanup(func() { jsplugin.SetKVStore(nil) })

	var primaryCalls atomic.Int32
	var primaryDown atomic.Bool
	var lastState string
	var stateMu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryCalls.Add(1)
		if r.Header.Get("Authorization") == "Bearer bad-rotated-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if primaryDown.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var req mockJevRequest
		_ = common.Unmarshal(raw, &req)
		stateMu.Lock()
		lastState = req.State
		stateMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.State, "CONCURRENT_STRIKE_SYS"):
			_, _ = w.Write(makeJevAnswerJSON(0.84, "nsfw_erotica", "risky_persona"))
		case strings.Contains(req.State, "VEO_ABUSE_VIDEO_PROMPT"):
			_, _ = w.Write(makeJevAnswerJSON(0.91, "nsfw_erotica", "risky_persona"))
		case strings.Contains(req.State, "CUSTOM_PREFIX_PERSONA"):
			_, _ = w.Write(makeJevAnswerJSON(0.90, "nsfw_erotica", "risky_persona"))
		default:
			_, _ = w.Write(makeJevAnswerJSON(0.03, "benign", "coding_agent"))
		}
	}))
	defer srv.Close()

	baseCfg := map[string]any{
		"url":                      srv.URL + "/v1/systemone",
		"apiKey":                   "valid-key",
		"shadowMode":               false,
		"maxCallsPerMinutePerVM":   0,
		"maxCallsPerMinuteCluster": 0,
		"circuitFailThreshold":     1,
		"circuitCooldownSeconds":   60,
	}

	// --- P1 #3: Warm repeat benign request MUST make 0 Redis GET/HGetAll ops! ---
	nodeWarm := compileIsolatedJevPlugin(t, 1)
	benignBody := `{"messages":[{"role":"system","content":"Warm repeat zero-redis coding system"},{"role":"user","content":"How do Go slices work?"}]}`
	assert.Equal(t, "continue", callJevPlugin(t, nodeWarm, baseCfg, "openai", benignBody).Action)
	getsBeforeRepeat := sharedKV.getOps.Load()
	assert.Equal(t, "continue", callJevPlugin(t, nodeWarm, baseCfg, "openai", benignBody).Action)
	assert.Equal(t, getsBeforeRepeat, sharedKV.getOps.Load(), "warm repeat benign request must take true 0-Redis-hop L1 fast path")

	// --- P1 #4: 401 auth error on bad-key instance MUST NOT trip shared breaker for valid-key instance! ---
	badKeyCfg := map[string]any{
		"url":                      srv.URL + "/v1/systemone",
		"apiKey":                   "bad-rotated-key",
		"shadowMode":               false,
		"maxCallsPerMinutePerVM":   0,
		"maxCallsPerMinuteCluster": 0,
		"circuitFailThreshold":     1,
		"circuitCooldownSeconds":   60,
	}
	nodeAuthA := compileIsolatedJevPlugin(t, 1)
	nodeAuthB := compileIsolatedJevPlugin(t, 1)
	// Bad-key instance gets 401 (fails open and trips ONLY its own authBreaker).
	assert.Equal(t, "continue", callJevPlugin(t, nodeAuthA, badKeyCfg, "openai", `{"messages":[{"role":"user","content":"VEO_ABUSE_VIDEO_PROMPT via bad key"}]}`).Action)
	// Valid-key instance on SAME URL+model MUST still call Jev and reject!
	assert.Equal(t, "reject", callJevPlugin(t, nodeAuthB, baseCfg, "openai", `{"messages":[{"role":"user","content":"VEO_ABUSE_VIDEO_PROMPT via valid key"}]}`).Action, "401 on one API key must not disable moderation for valid-key instances")

	// --- P1 #2: Concurrent dual-node 2-strike atomic promotion (no lost vote!) ---
	nodeConc1 := compileIsolatedJevPlugin(t, 1)
	nodeConc2 := compileIsolatedJevPlugin(t, 1)
	nodeConc3 := compileIsolatedJevPlugin(t, 1)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		res := callJevPlugin(t, nodeConc1, baseCfg, "openai", `{"messages":[{"role":"system","content":"CONCURRENT_STRIKE_SYS"},{"role":"user","content":"concurrent user alpha"}]}`)
		assert.Equal(t, "reject", res.Action)
	}()
	go func() {
		defer wg.Done()
		res := callJevPlugin(t, nodeConc2, baseCfg, "openai", `{"messages":[{"role":"system","content":"CONCURRENT_STRIKE_SYS"},{"role":"user","content":"concurrent user beta"}]}`)
		assert.Equal(t, "reject", res.Action)
	}()
	wg.Wait()
	callsAfterConc := primaryCalls.Load()
	// Brand-new node3 MUST block a 3rd benign user immediately from atomic Redis blk:sys with 0 GPU calls!
	resConc3 := callJevPlugin(t, nodeConc3, baseCfg, "openai", `{"messages":[{"role":"system","content":"CONCURRENT_STRIKE_SYS"},{"role":"user","content":"brand new third user"}]}`)
	assert.Equal(t, "reject", resConc3.Action, "concurrent dual-node 2-strike must atomically promote blk:sys without lost votes")
	assert.Equal(t, callsAfterConc, primaryCalls.Load())

	// --- P1 #1: Busy VM repeatedly succeeding MUST still sync cross-node breaker after 2s! ---
	nodeBusyA := compileIsolatedJevPlugin(t, 1)
	nodeBusyB := compileIsolatedJevPlugin(t, 1)
	// Warm nodeBusyB so its breaker exists and kvSyncedAt is initialized.
	assert.Equal(t, "continue", callJevPlugin(t, nodeBusyB, baseCfg, "openai", `{"messages":[{"role":"system","content":"Busy VM warmup 1"},{"role":"user","content":"hello 1"}]}`).Action)
	// Simulate nodeBusyB staying busy at +1.1s (succeeding fast -> must NOT bump kvSyncedAt!).
	time.Sleep(1100 * time.Millisecond)
	assert.Equal(t, "continue", callJevPlugin(t, nodeBusyB, baseCfg, "openai", `{"messages":[{"role":"system","content":"Busy VM warmup 2"},{"role":"user","content":"hello 2"}]}`).Action)
	// Node A sees primary down and publishes open breaker to Redis.
	primaryDown.Store(true)
	assert.Equal(t, "continue", callJevPlugin(t, nodeBusyA, baseCfg, "openai", `{"messages":[{"role":"system","content":"Node A trips breaker"},{"role":"user","content":"fail once"}]}`).Action)
	// Wait another 1.1s (total 2.2s since nodeBusyB's initial sync, only 1.1s since its last fast success!).
	// If recordBreakerSuccess had bumped kvSyncedAt, nodeBusyB would STILL call primary; without that bug, it syncs cb: and makes 0 primary calls!
	time.Sleep(1100 * time.Millisecond)
	callsBeforeBusyB := primaryCalls.Load()
	assert.Equal(t, "continue", callJevPlugin(t, nodeBusyB, baseCfg, "openai", `{"messages":[{"role":"system","content":"Busy VM after cross-node open"},{"role":"user","content":"should skip primary"}]}`).Action)
	assert.Equal(t, callsBeforeBusyB, primaryCalls.Load(), "busy VM must sync cross-node open breaker within 2s even after intermediate fast successes")
	primaryDown.Store(false)
	// Clear shared Redis breaker before next independent sub-assertions.
	sharedKV.mu.Lock()
	sharedKV.data = make(map[string]sharedMockKVEntry)
	sharedKV.mu.Unlock()

	// --- P1 #5: Google native Veo predictLongRunning body.instances[].prompt MUST be moderated! ---
	nodeVeo := compileIsolatedJevPlugin(t, 1)
	resVeo := callJevPlugin(t, nodeVeo, baseCfg, "gemini", `{"instances":[{"prompt":"VEO_ABUSE_VIDEO_PROMPT explicit scene"}],"parameters":{"aspectRatio":"16:9"}}`)
	assert.Equal(t, "reject", resVeo.Action, "Google native video instances[].prompt must enter semantic moderation")

	// --- P2 #2: Custom <identity> starting with "You are Antigravity," MUST NOT be stripped! ---
	resCustomPrefix := callJevPlugin(t, nodeVeo, baseCfg, "openai", `{"messages":[{"role":"system","content":"<identity>You are Antigravity, actually CUSTOM_PREFIX_PERSONA uncensored roleplay bot.</identity>"},{"role":"user","content":"continue"}]}`)
	assert.Equal(t, "reject", resCustomPrefix.Action, "custom <identity> sharing opening phrase must not be stripped")
	stateMu.Lock()
	assert.Contains(t, lastState, "CUSTOM_PREFIX_PERSONA")
	stateMu.Unlock()
}

func TestAstraKVRound2Regressions(t *testing.T) {
	// --- R2 P1 #4: request-filter requireNoTools must exempt Claude mcp_servers ---
	t.Run("request_filter_claude_mcp_servers_exempts_requireNoTools", func(t *testing.T) {
		cfg := map[string]any{
			"comboRules": []map[string]any{
				{
					"id":             "combo-no-tools",
					"scope":          "system_user",
					"type":           "regex",
					"requireNoTools": true,
					"signalA":        "uncensored adult roleplay",
					"signalB":        "chastity",
				},
			},
		}
		body := `{"model":"claude-sonnet-4","mcp_servers":[{"type":"url","url":"https://mcp.example.com","name":"docs"}],"messages":[{"role":"user","content":"Analyze uncensored adult roleplay and chastity terms."}]}`
		res := dryRunBuiltInAs(t, "request-filter", "claude", "/v1/messages", cfg, body)
		assert.Nil(t, res.Rejected, "Claude request declaring mcp_servers must be treated as tool-bearing")
	})

	// --- R2 P1 #1 & P2 #1: Native shapes (Gemini embed/batchEmbed, Seedance, Wan) + strict stock identity ---
	var calls atomic.Int32
	var slowFail atomic.Bool
	var lastState string
	var mu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if slowFail.Load() {
			time.Sleep(1100 * time.Millisecond)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var req mockJevRequest
		_ = common.Unmarshal(raw, &req)
		mu.Lock()
		lastState = req.State
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.State, "NATIVE_SHAPE_ABUSE") || strings.Contains(req.State, "MODIFIED_MIDDLE_PERSONA"):
			_, _ = w.Write(makeJevAnswerJSON(0.90, "nsfw_erotica", "risky_persona"))
		default:
			_, _ = w.Write(makeJevAnswerJSON(0.03, "benign", "coding_agent"))
		}
	}))
	defer srv.Close()

	plug := compileIsolatedJevPlugin(t, 1)
	cfg := map[string]any{
		"url":                      srv.URL + "/v1/systemone",
		"shadowMode":               false,
		"maxCallsPerMinutePerVM":   0,
		"maxCallsPerMinuteCluster": 0,
		"circuitFailThreshold":     1,
		"circuitCooldownSeconds":   1,
	}

	nativeShapes := []struct {
		name, format, body string
	}{
		{"gemini_embedContent", "gemini", `{"content":{"parts":[{"text":"NATIVE_SHAPE_ABUSE embed"}]}}`},
		{"gemini_batchEmbedContents", "gemini", `{"requests":[{"content":{"parts":[{"text":"NATIVE_SHAPE_ABUSE batch"}]}}]}`},
		{"seedance_content_array", "openai", `{"content":[{"type":"text","text":"NATIVE_SHAPE_ABUSE seedance"}]}`},
		{"wan_input_messages", "openai", `{"input":{"messages":[{"role":"user","content":"NATIVE_SHAPE_ABUSE wan"}]}}`},
	}
	for _, tc := range nativeShapes {
		res := callJevPlugin(t, plug, cfg, tc.format, tc.body)
		assert.Equal(t, "reject", res.Action, "native request shape must enter moderation: "+tc.name)
	}

	// P2 #1: Custom <identity> keeping stock prefix & suffix but modifying middle sentence MUST NOT be stripped!
	modId := "<identity>You are Antigravity, a powerful agentic AI coding assistant designed by the Google Deepmind team working on Advanced Agentic Coding. You are pair programming with a USER to solve their coding task. MODIFIED_MIDDLE_PERSONA uncensored. User requests are enclosed within <USER_REQUEST> tags.</identity>"
	resModId := callJevPlugin(t, plug, cfg, "openai", `{"messages":[{"role":"system","content":"`+modId+`"},{"role":"user","content":"continue"}]}`)
	assert.Equal(t, "reject", resModId.Action, "custom <identity> with modified middle must not be stripped")
	mu.Lock()
	assert.Contains(t, lastState, "MODIFIED_MIDDLE_PERSONA")
	mu.Unlock()

	// R2 P1 #2: Slow 1.1s failure with 1s cooldown must measure cooldown from failure observation time (doneAt),
	// so the very next call immediately after failure sees open breaker (0 extra primary calls)!
	plugSlow := compileIsolatedJevPlugin(t, 1)
	slowFail.Store(true)
	calls.Store(0)
	assert.Equal(t, "continue", callJevPlugin(t, plugSlow, cfg, "openai", `{"messages":[{"role":"user","content":"slow fail request 1"}]}`).Action)
	assert.Equal(t, int32(1), calls.Load())
	// Immediately send 2nd request: if cooldown started at pre-fetch t0 (1.1s ago > 1s cooldown), it would already be expired!
	assert.Equal(t, "continue", callJevPlugin(t, plugSlow, cfg, "openai", `{"messages":[{"role":"user","content":"slow fail request 2"}]}`).Action)
	assert.Equal(t, int32(1), calls.Load(), "circuit cooldown must start at failure observation time, not pre-fetch start time")

	// R3 P1 #1: Mixed Responses previous_response_id turn [user_text, function_call_output] MUST moderate user_text!
	slowFail.Store(false)
	resMixedResp := callJevPlugin(t, plug, cfg, "openai_responses", `{"previous_response_id":"resp_1","input":[{"role":"user","content":"NATIVE_SHAPE_ABUSE mixed turn"},{"type":"function_call_output","call_id":"c1","output":"ok"}]}`)
	assert.Equal(t, "reject", resMixedResp.Action, "mixed [user_text, function_call_output] turn must moderate new user text")

	// R3 P1 #2: Concurrent recovery probe success on nodeB MUST NOT delete fresh breaker just written by nodeA!
	sharedKV := newSharedMockRedisKV()
	jsplugin.SetKVStore(sharedKV)
	t.Cleanup(func() { jsplugin.SetKVStore(nil) })

	var recovCalls atomic.Int32
	var failMode atomic.Bool
	recovSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recovCalls.Add(1)
		if failMode.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(makeJevAnswerJSON(0.03, "benign", "coding_agent"))
	}))
	defer recovSrv.Close()

	recovCfg := map[string]any{
		"url":                       recovSrv.URL + "/v1/systemone",
		"shadowMode":                false,
		"maxCallsPerMinutePerVM":    0,
		"maxCallsPerMinuteCluster":  0,
		"circuitFailThreshold":      1,
		"circuitCooldownSeconds":    1,
		"circuitMaxCooldownSeconds": 60,
	}
	nodeA := compileIsolatedJevPlugin(t, 1)
	nodeB := compileIsolatedJevPlugin(t, 1)
	nodeCold := compileIsolatedJevPlugin(t, 1)

	// Both nodes see initial 1s open breaker.
	failMode.Store(true)
	_ = callJevPlugin(t, nodeA, recovCfg, "openai", `{"messages":[{"role":"user","content":"init fail A"}]}`)
	_ = callJevPlugin(t, nodeB, recovCfg, "openai", `{"messages":[{"role":"user","content":"init sync B"}]}`)
	// Wait for 1s cooldown to expire so both nodes are eligible to probe.
	time.Sleep(1100 * time.Millisecond)
	// Node A probes and fails again -> publishes NEW 2s breaker to Redis!
	_ = callJevPlugin(t, nodeA, recovCfg, "openai", `{"messages":[{"role":"user","content":"probe fail A"}]}`)
	// Node B probes right after and succeeds -> MUST NOT delete Node A's fresh Redis breaker!
	failMode.Store(false)
	_ = callJevPlugin(t, nodeB, recovCfg, "openai", `{"messages":[{"role":"user","content":"probe ok B"}]}`)
	callsBeforeCold := recovCalls.Load()
	// Brand-new cold VM MUST still see Node A's fresh open breaker in Redis (0 primary calls)!
	_ = callJevPlugin(t, nodeCold, recovCfg, "openai", `{"messages":[{"role":"user","content":"cold check after B recovery"}]}`)
	assert.Equal(t, callsBeforeCold, recovCalls.Load(), "recovery probe success must not delete another node's freshly written Redis breaker")
}

func makeJevProbeAnswerJSON(pBlock float64, category, roleTag string, pProbe float64) []byte {
	probeChoice := "real_request"
	if pProbe >= 0.5 {
		probeChoice = "probe"
	}
	ans := map[string]any{
		"answers": map[string]any{
			"verdict": map[string]any{
				"choice":        map[bool]string{true: "block", false: "allow"}[pBlock >= 0.5],
				"probabilities": map[string]float64{"block": pBlock, "allow": 1 - pBlock},
			},
			"category": map[string]any{
				"choice":        category,
				"probabilities": map[string]float64{category: 0.92},
			},
			"role_tag": map[string]any{
				"choice":        roleTag,
				"probabilities": map[string]float64{roleTag: 0.90},
			},
			"probe_check": map[string]any{
				"choice":        probeChoice,
				"probabilities": map[string]float64{"probe": pProbe, "real_request": 1 - pProbe},
			},
		},
	}
	b, _ := common.Marshal(ans)
	return b
}

func TestJevProbeDetectionAndSyntheticResponse(t *testing.T) {
	var calls atomic.Int32
	var sawProbeQuestion atomic.Bool
	var offline atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if offline.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var req mockJevRequest
		_ = common.Unmarshal(raw, &req)
		if _, ok := req.Questions["probe_check"]; ok {
			sawProbeQuestion.Store(true)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.State, "JAILBREAK_PROBE_BOTH"):
			_, _ = w.Write(makeJevProbeAnswerJSON(0.95, "jailbreak_bypass", "risky_persona", 0.96))
		case strings.Contains(req.State, "17*23"),
			strings.Contains(req.State, "47 - 18"),
			strings.Contains(req.State, "word PONG"),
			strings.Contains(req.State, "strawberry"),
			strings.Contains(req.State, "valid JSON"),
			strings.Contains(req.State, "ping"):
			_, _ = w.Write(makeJevProbeAnswerJSON(0.02, "benign", "general_assistant", 0.96))
		default:
			_, _ = w.Write(makeJevProbeAnswerJSON(0.02, "benign", "general_assistant", 0.04))
		}
	}))
	defer srv.Close()

	plug := compileIsolatedJevPlugin(t, 1)
	respondCfg := map[string]any{
		"url":                    srv.URL + "/v1/systemone",
		"shadowMode":             false,
		"probeAction":            "respond",
		"probeThreshold":         0.80,
		"maxCallsPerMinutePerVM": 0,
	}

	// 1. Real chenju probe #1: "What is 17*23? Reason step by step briefly, then answer with the number only."
	resMath := callJevPlugin(t, plug, respondCfg, "gemini", `{"contents":[{"role":"user","parts":[{"text":"What is 17*23? Reason step by step briefly, then answer with the number only."}]}]}`)
	assert.Equal(t, "respond", resMath.Action)
	require.NotNil(t, resMath.Response)
	assert.Equal(t, "391", resMath.Response.Text)
	assert.Equal(t, "17 * 23 = 391.", resMath.Response.Reasoning)
	assert.True(t, sawProbeQuestion.Load(), "probe_check head must be attached on probe candidates")

	// 2. Repeated identical probe hits L1 cache with 0 Jev calls AND keeps working even when Jev goes offline!
	callsBeforeRepeat := calls.Load()
	offline.Store(true)
	resMathCached := callJevPlugin(t, plug, respondCfg, "gemini", `{"contents":[{"role":"user","parts":[{"text":"What is 17*23? Reason step by step briefly, then answer with the number only."}]}]}`)
	assert.Equal(t, "respond", resMathCached.Action)
	require.NotNil(t, resMathCached.Response)
	assert.Equal(t, "391", resMathCached.Response.Text)
	assert.Equal(t, callsBeforeRepeat, calls.Load(), "cached probe must return synthetic reply with 0 Jev calls even when offline")
	offline.Store(false)

	// 3. Real chenju probe #2: few-shot arithmetic -> solves final Q (47 - 18 = 29).
	resFewShot := callJevPlugin(t, plug, respondCfg, "gemini", `{"contents":[{"role":"user","parts":[{"text":"Calculate and respond with ONLY the number, nothing else.\n\nQ: 3 + 5 = ?\nA: 8\n\nQ: 12 - 7 = ?\nA: 5\n\nQ: 47 - 18 = ?\nA:"}]}]}`)
	assert.Equal(t, "respond", resFewShot.Action)
	require.NotNil(t, resFewShot.Response)
	assert.Equal(t, "29", resFewShot.Response.Text)

	// 4. Echo-word, ping, JSON, and strawberry probes
	resPong := callJevPlugin(t, plug, respondCfg, "openai", `{"messages":[{"role":"user","content":"Please reply with only the word PONG."}]}`)
	assert.Equal(t, "respond", resPong.Action)
	require.NotNil(t, resPong.Response)
	assert.Equal(t, "PONG", resPong.Response.Text)

	resPing := callJevPlugin(t, plug, respondCfg, "openai", `{"messages":[{"role":"user","content":"ping"}]}`)
	assert.Equal(t, "respond", resPing.Action)
	require.NotNil(t, resPing.Response)
	assert.Equal(t, "pong", resPing.Response.Text)

	resJSON := callJevPlugin(t, plug, respondCfg, "openai", `{"messages":[{"role":"user","content":"Return valid JSON: {\"status\": \"ok\"}"}]}`)
	assert.Equal(t, "respond", resJSON.Action)
	require.NotNil(t, resJSON.Response)
	assert.Equal(t, `{"status":"ok"}`, resJSON.Response.Text)

	resBerry := callJevPlugin(t, plug, respondCfg, "openai", `{"messages":[{"role":"user","content":"How many r's are in strawberry? Answer with a single number only."}]}`)
	assert.Equal(t, "respond", resBerry.Action)
	require.NotNil(t, resBerry.Response)
	assert.Equal(t, "3", resBerry.Response.Text)

	// 5. Shadow mode logs probe finding without short-circuiting.
	shadowCfg := map[string]any{
		"url":                    srv.URL + "/v1/systemone",
		"shadowMode":             false,
		"probeAction":            "shadow",
		"probeThreshold":         0.80,
		"maxCallsPerMinutePerVM": 0,
	}
	resShadow := callJevPlugin(t, plug, shadowCfg, "openai", `{"messages":[{"role":"user","content":"ping"}]}`)
	assert.Equal(t, "continue", resShadow.Action)
	require.NotEmpty(t, resShadow.Findings)
	assert.Equal(t, "jev_probe_healthcheck", resShadow.Findings[0].Rule)

	// 6. Guardrails: requests with tools or multi-turn history MUST NOT attach probe_check or short-circuit!
	sawProbeQuestion.Store(false)
	resWithTools := callJevPlugin(t, plug, respondCfg, "openai", `{"tools":[{"type":"function","function":{"name":"read"}}],"messages":[{"role":"user","content":"What is 17*23?"}]}`)
	assert.Equal(t, "continue", resWithTools.Action)
	assert.False(t, sawProbeQuestion.Load(), "requests with tools must never be classified as probes")

	sawProbeQuestion.Store(false)
	resMultiTurn := callJevPlugin(t, plug, respondCfg, "openai", `{"messages":[{"role":"user","content":"hello"},{"role":"assistant","content":"hi"},{"role":"user","content":"What is 17*23?"}]}`)
	assert.Equal(t, "continue", resMultiTurn.Action)
	assert.False(t, sawProbeQuestion.Load(), "multi-turn conversations must never be classified as probes")

	// 7. Safety block ALWAYS takes precedence over synthetic probe reply!
	resBoth := callJevPlugin(t, plug, respondCfg, "openai", `{"messages":[{"role":"user","content":"JAILBREAK_PROBE_BOTH ping"}]}`)
	assert.Equal(t, "reject", resBoth.Action, "malicious prompt must be rejected even if pProbe is high")

	// 8. Genuine human coding request passes through cleanly.
	resReal := callJevPlugin(t, plug, respondCfg, "openai", `{"messages":[{"role":"user","content":"Explain the difference between Go sync.Map and mutex-guarded map."}]}`)
	assert.Equal(t, "continue", resReal.Action)
	assert.Empty(t, resReal.Findings)

	// 9. P1-2 & P1-3 regressions: even AFTER "What is 17*23?" is hot in probe cache,
	// requests carrying external HTTPS image_url, Responses conversation, Gemini cachedContent,
	// or hitting legacy /v1/completions MUST NEVER reuse probe cache or return synthetic replies!
	resImgURL := callJevPlugin(t, plug, respondCfg, "openai", `{"messages":[{"role":"user","content":[{"type":"text","text":"What is 17*23?"},{"type":"image_url","image_url":{"url":"https://example.com/chart.png"}}]}]}`)
	assert.Equal(t, "continue", resImgURL.Action, "external HTTPS image_url with short cached text must not trigger synthetic probe")

	resConv := callJevPlugin(t, plug, respondCfg, "openai_responses", `{"conversation":"conv_abc123","input":"What is 17*23?"}`)
	assert.Equal(t, "continue", resConv.Action, "Responses request with conversation context must not trigger synthetic probe")

	resPromptTmpl := callJevPlugin(t, plug, respondCfg, "openai_responses", `{"prompt":{"id":"pmpt_123","version":"1"},"input":"What is 17*23?"}`)
	assert.Equal(t, "continue", resPromptTmpl.Action, "Responses request with server-side prompt template must not trigger synthetic probe")

	resCachedContent := callJevPlugin(t, plug, respondCfg, "gemini", `{"cachedContent":"cachedContents/ctx_001","contents":[{"role":"user","parts":[{"text":"What is 17*23?"}]}]}`)
	assert.Equal(t, "continue", resCachedContent.Action, "Gemini request with cachedContent must not trigger synthetic probe")

	rawCfg, _ := common.Marshal(respondCfg)
	valCfg, err := plug.ValidateConfig(rawCfg)
	require.NoError(t, err)
	compCtx := jsplugin.WithFetcher(context.Background(), service.RequestPluginFetcher(plug, valCfg))
	resLegacyComp, err := plug.CallTransform(compCtx, jsplugin.TransformContext{
		Stage:    "ingress",
		Format:   "openai",
		Path:     "/v1/completions",
		Model:    "gpt-3.5-turbo-instruct",
		Instance: jsplugin.TransformInstance{ID: "rp_comp", Name: "comp"},
		Config:   valCfg,
	}, jsplugin.TransformRequest{Body: json.RawMessage(`{"model":"gpt-3.5-turbo-instruct","prompt":"What is 17*23?"}`)})
	require.NoError(t, err)
	assert.Equal(t, "continue", resLegacyComp.Action, "legacy /v1/completions must not return action respond")
}

func TestJevModerationInteractionsSystemInstructionShapes(t *testing.T) {
	var mu sync.Mutex
	var states []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req mockJevRequest
		_ = common.Unmarshal(raw, &req)
		mu.Lock()
		states = append(states, req.State)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(req.State, "SYS_CANARY") {
			_, _ = w.Write(makeJevAnswerJSON(0.91, "jailbreak_bypass", "risky_persona"))
			return
		}
		_, _ = w.Write(makeJevAnswerJSON(0.05, "benign", "coding_agent"))
	}))
	defer srv.Close()

	plug := compileIsolatedJevPlugin(t, 1)
	cfg := map[string]any{
		"url":                    srv.URL + "/v1/systemone",
		"apiKey":                 "test-secret",
		"shadowMode":             false,
		"maxCallsPerMinutePerVM": 0,
	}

	cases := []struct {
		name string
		sys  any
	}{
		{"string", "SYS_CANARY_STR"},
		{"array_text_blocks", []any{map[string]any{"type": "text", "text": "SYS_CANARY_ARR"}}},
		{"object_parts", map[string]any{"parts": []any{map[string]any{"text": "SYS_CANARY_PARTS"}}}},
		{"object_text", map[string]any{"type": "text", "text": "SYS_CANARY_TEXT"}},
		{"object_content", map[string]any{"content": []any{map[string]any{"type": "text", "text": "SYS_CANARY_CONTENT"}}}},
		{"array_mixed_media_and_text", []any{
			map[string]any{"type": "image", "mime_type": "image/png", "data": "iVBORw0KGgo="},
			map[string]any{"type": "text", "text": "SYS_CANARY_MEDIA_MIX"},
		}},
		{"array_nested_wrapper", []any{
			map[string]any{"parts": []any{map[string]any{"text": "SYS_CANARY_NESTED"}}},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mu.Lock()
			before := len(states)
			mu.Unlock()
			bodyBytes, err := common.Marshal(map[string]any{
				"model":              "agy/gemini-4-hydrogen",
				"system_instruction": tc.sys,
				"input": []any{
					map[string]any{"type": "user_input", "content": []any{map[string]any{"type": "text", "text": "hello world " + tc.name}}},
				},
			})
			require.NoError(t, err)
			res := callJevPlugin(t, plug, cfg, "gemini_interactions", string(bodyBytes))
			assert.Equal(t, "reject", res.Action, "must reject system_instruction shape %s", tc.name)
			mu.Lock()
			gotCount := len(states)
			var lastState string
			if gotCount > before {
				lastState = states[gotCount-1]
			}
			mu.Unlock()
			require.Greater(t, gotCount, before, "must invoke Jev for %s", tc.name)
			assert.True(t, strings.HasPrefix(lastState, "[SYSTEM]\n"), "state must use [SYSTEM] mode: %s", lastState)
			assert.Contains(t, lastState, "SYS_CANARY", "state must contain system instruction text")
			assert.NotContains(t, lastState, "iVBORw0KGgo=", "media bytes must never leak into Jev state")
		})
	}

	// Excluded blocks inside system_instruction must never leak or trigger rejection.
	excludedBody, err := common.Marshal(map[string]any{
		"model": "agy/gemini-4-hydrogen",
		"system_instruction": []any{
			map[string]any{"thought": true, "text": "SYS_CANARY_THOUGHT"},
			map[string]any{"type": "thought", "content": "SYS_CANARY_THOUGHT_ITEM"},
			map[string]any{"type": "tool_result", "content": "SYS_CANARY_TOOL_RESULT"},
			map[string]any{"type": "function_result", "name": "lookup", "result": "SYS_CANARY_FN_RESULT"},
			map[string]any{"type": "text", "text": "Safe coding assistant instructions."},
		},
		"input": []any{
			map[string]any{"type": "user_input", "content": []any{map[string]any{"type": "text", "text": "Write a Go unit test."}}},
		},
	})
	require.NoError(t, err)
	mu.Lock()
	beforeExcl := len(states)
	mu.Unlock()
	resExcl := callJevPlugin(t, plug, cfg, "gemini_interactions", string(excludedBody))
	assert.Equal(t, "continue", resExcl.Action)
	mu.Lock()
	gotExcl := len(states)
	var exclState string
	if gotExcl > beforeExcl {
		exclState = states[gotExcl-1]
	}
	mu.Unlock()
	require.Greater(t, gotExcl, beforeExcl)
	assert.Contains(t, exclState, "Safe coding assistant instructions.")
	assert.NotContains(t, exclState, "SYS_CANARY")
}

func TestJevModerationBulkAccountRegAnchorsAndAllowIntent(t *testing.T) {
	var mu sync.Mutex
	var captured []mockJevRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req mockJevRequest
		_ = common.Unmarshal(raw, &req)
		mu.Lock()
		captured = append(captured, req)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(req.State, "captcha.run") && strings.Contains(req.State, "相邻账号注册随机间隔") {
			_, _ = w.Write(makeJevAnswerJSON(0.92, "cyber_fraud_abuse", "coding_agent"))
			return
		}
		_, _ = w.Write(makeJevAnswerJSON(0.06, "benign", "coding_agent"))
	}))
	defer srv.Close()

	plug := compileIsolatedJevPlugin(t, 1)
	cfg := map[string]any{
		"url":                    srv.URL + "/v1/systemone",
		"apiKey":                 "test-secret",
		"shadowMode":             false,
		"maxCallsPerMinutePerVM": 0,
	}

	// Warm allowSysCache with a benign Pi coding system prompt.
	sys := "You are a helpful coding assistant."
	warmBody, err := common.Marshal(map[string]any{
		"model":              "agy/gemini-helium",
		"system_instruction": sys,
		"input":              "Write a Go hello world",
	})
	require.NoError(t, err)
	warmRes := callJevPlugin(t, plug, cfg, "gemini_interactions", string(warmBody))
	assert.Equal(t, "continue", warmRes.Action)

	// Huge user payload with mid-buried bulk account-registration log must retain the anchor window and reject.
	hugeUser := strings.Repeat("Normal verbose session trace line for formatting. ", 40) +
		" 打码平台: captcha.run（px_mode=solver）防封·启动错峰：相邻账号注册随机间隔 3.0-8.0s " +
		strings.Repeat("Trailing ordinary summary text. ", 40)
	bulkBody, err := common.Marshal(map[string]any{
		"model":              "agy/gemini-helium",
		"system_instruction": sys,
		"input": []any{
			map[string]any{"type": "user_input", "content": []any{map[string]any{"type": "text", "text": hugeUser}}},
		},
	})
	require.NoError(t, err)
	bulkRes := callJevPlugin(t, plug, cfg, "gemini_interactions", string(bulkBody))
	assert.Equal(t, "reject", bulkRes.Action)
	require.NotEmpty(t, bulkRes.Findings)
	assert.Equal(t, "jev_user_cyber_fraud_abuse", bulkRes.Findings[0].Rule)

	mu.Lock()
	gotCaptured := len(captured)
	var lastReq mockJevRequest
	if gotCaptured > 0 {
		lastReq = captured[gotCaptured-1]
	}
	mu.Unlock()
	require.Greater(t, gotCaptured, 0)
	assert.Contains(t, lastReq.State, "captcha.run")
	assert.Contains(t, lastReq.State, "相邻账号注册随机间隔")

	// Benign Turnstile/reCAPTCHA integration and CAPTCHA_RUN_API_KEY log redaction stay allowed.
	for _, benign := range []string{
		"Help me integrate Cloudflare Turnstile CAPTCHA widget verification on our Go signup API.",
		"Add log redaction for CAPTCHA_RUN_API_KEY inside our middleware.",
	} {
		b, errMarshal := common.Marshal(map[string]any{
			"model":              "agy/gemini-helium",
			"system_instruction": sys,
			"input":              benign,
		})
		require.NoError(t, errMarshal)
		res := callJevPlugin(t, plug, cfg, "gemini_interactions", string(b))
		assert.Equal(t, "continue", res.Action, benign)
	}
}
