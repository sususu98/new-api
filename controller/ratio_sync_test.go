package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/reference_pricing_setting"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPricingSyncExpressionPriority(t *testing.T) {
	expression := `tier("base", p * 2 + c * 8 + cr * 0)`
	cases := []struct {
		name       string
		local      map[string]any
		source     map[string]any
		wantFields []string
	}{
		{"equal expressions suppress stale ratios", map[string]any{"billing_mode": map[string]string{"m": "tiered_expr"}, "billing_expr": map[string]string{"m": expression}}, map[string]any{"billing_mode": map[string]string{"m": "tiered_expr"}, "billing_expr": map[string]string{"m": expression}, "model_ratio": map[string]float64{"m": 3}, "model_price": map[string]float64{"m": 2}}, nil},
		{"local expression excludes legacy-only source", map[string]any{"billing_mode": map[string]string{"m": "tiered_expr"}, "billing_expr": map[string]string{"m": expression}}, map[string]any{"model_ratio": map[string]float64{"m": 3}, "completion_ratio": map[string]float64{"m": 2}}, nil},
		{"expression imports without legacy conflicts", map[string]any{"model_ratio": map[string]float64{"m": 1}}, map[string]any{"billing_mode": map[string]string{"m": "tiered_expr"}, "billing_expr": map[string]string{"m": expression}, "model_ratio": map[string]float64{"m": 3}, "model_price": map[string]float64{"m": 2}}, []string{"billing_mode", "billing_expr"}},
		{"inactive expression follows explicit ratio mode", map[string]any{"model_ratio": map[string]float64{"m": 1}}, map[string]any{"billing_mode": map[string]string{"m": "ratio"}, "billing_expr": map[string]string{"m": expression}, "model_ratio": map[string]float64{"m": 3}}, []string{"model_ratio"}},
		{"empty active expression never imports a false free price", map[string]any{}, map[string]any{"billing_mode": map[string]string{"m": "tiered_expr"}, "billing_expr": map[string]string{"m": " "}, "model_ratio": map[string]float64{"m": 0}}, nil},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			diff := buildDifferences(tt.local, []struct {
				name string
				data map[string]any
			}{{"source", tt.source}})
			fields := make([]string, 0, len(diff["m"]))
			for field := range diff["m"] {
				fields = append(fields, field)
			}
			assert.ElementsMatch(t, tt.wantFields, fields)
		})
	}
}

func TestRatioConfigExportsEffectiveExpressions(t *testing.T) {
	before := config.GlobalConfig.ExportAllConfigs()
	expose := ratio_setting.IsExposeRatioEnabled()
	t.Cleanup(func() {
		config.UpdateConfigFromMap(config.GlobalConfig.Get("billing_setting"), map[string]string{"billing_mode": before["billing_setting.billing_mode"], "billing_expr": before["billing_setting.billing_expr"]})
		ratio_setting.SetExposeRatioEnabled(expose)
	})
	config.UpdateConfigFromMap(config.GlobalConfig.Get("billing_setting"), map[string]string{"billing_mode": `{"sync-export":"tiered_expr"}`, "billing_expr": `{"sync-export":"tier(\"base\", p * 2)"}`})
	ratio_setting.SetExposeRatioEnabled(true)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/ratio_config", nil)
	GetRatioConfig(c)
	var response struct {
		Success bool
		Data    map[string]any
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	assert.Equal(t, billing_setting.BillingModeTieredExpr, valueMap(response.Data["billing_mode"])["sync-export"])
	assert.Equal(t, `tier("base", p * 2)`, valueMap(response.Data["billing_expr"])["sync-export"])
}

func TestPricingSyncCompleteSourcesAndArrayFormats(t *testing.T) {
	before := config.GlobalConfig.ExportAllConfigs()
	oldRatios, oldCompletion := ratio_setting.ModelRatio2JSONString(), ratio_setting.CompletionRatio2JSONString()
	t.Cleanup(func() {
		config.UpdateConfigFromMap(config.GlobalConfig.Get("billing_setting"), map[string]string{"billing_mode": before["billing_setting.billing_mode"], "billing_expr": before["billing_setting.billing_expr"]})
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(oldRatios))
		require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(oldCompletion))
	})
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"sync-token":1}`))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"sync-token":2}`))
	expression := `len <= 200000 ? tier("short", p * 2 + c * 8 + cr * 0) : tier("long", p * 4 + c * 12)`
	expressions, err := common.Marshal(map[string]string{"sync-already": expression})
	require.NoError(t, err)
	config.UpdateConfigFromMap(config.GlobalConfig.Get("billing_setting"), map[string]string{"billing_mode": `{"sync-already":"tiered_expr"}`, "billing_expr": string(expressions)})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data any
		if r.URL.Path == "/ratio_config" {
			data = map[string]any{
				"billing_mode":     map[string]string{"sync-already": "tiered_expr", "sync-expression": "tiered_expr"},
				"billing_expr":     map[string]string{"sync-already": expression, "sync-expression": expression},
				"model_ratio":      map[string]float64{"sync-already": 9, "sync-expression": 9, "sync-token": 1},
				"model_price":      map[string]float64{"sync-expression": 4},
				"completion_ratio": map[string]float64{"sync-token": 4},
				"cache_ratio":      map[string]float64{"sync-token": 0},
			}
		} else {
			data = []map[string]any{
				{"model_name": "sync-already", "model_ratio": 5, "completion_ratio": 3},
				{"model_name": "sync-expression", "model_ratio": 2, "model_price": 1},
				{"model_name": "sync-array-expression", "billing_mode": "tiered_expr", "billing_expr": expression, "quota_type": 1, "model_price": 0},
				{"model_name": "sync-unpriced"},
				{"model_name": "sync-invalid-expression", "billing_mode": "tiered_expr", "billing_expr": "", "model_ratio": 0},
				{"model_name": "sync-free", "model_ratio": 0, "completion_ratio": 0},
			}
		}
		encoded, err := common.Marshal(map[string]any{"success": true, "data": data})
		require.NoError(t, err)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(encoded)
	}))
	defer server.Close()
	var response struct {
		Success bool
		Data    struct {
			Differences map[string]map[string]dto.DifferenceItem
			Prices      map[string]struct {
				Current       map[string]any
				Upstreams     map[string]map[string]any
				ReferenceOnly map[string]map[string]any `json:"reference_only"`
			}
			TestResults []dto.TestResult `json:"test_results"`
		}
	}
	body := map[string]any{"upstreams": []map[string]any{
		{"id": 1, "name": "Expressions", "base_url": server.URL, "endpoint": "/ratio_config"},
		{"id": 2, "name": "Legacy", "base_url": server.URL, "endpoint": "/pricing"},
	}}
	recorder := modelManagementRequest(t, FetchUpstreamRatios, http.MethodPost, "/api/channel/fetch_upstream_ratios", body, &response)
	require.True(t, response.Success, recorder.Body.String())
	require.Len(t, response.Data.TestResults, 2)
	for _, result := range response.Data.TestResults {
		require.Equal(t, "success", result.Status, result.Error)
	}
	assert.NotContains(t, response.Data.Differences, "sync-already")
	assert.NotContains(t, response.Data.Differences, "sync-unpriced")
	assert.NotContains(t, response.Data.Differences, "sync-invalid-expression")
	assert.Equal(t, map[string]any{"billing_mode": "tiered_expr", "billing_expr": expression}, response.Data.Prices["sync-expression"].Upstreams["Expressions(1)"])
	assert.NotContains(t, response.Data.Prices["sync-expression"].Upstreams, "Legacy(2)")
	assert.Equal(t, map[string]any{"billing_mode": "tiered_expr", "billing_expr": expression}, response.Data.Prices["sync-array-expression"].Upstreams["Legacy(2)"])
	assert.Equal(t, float64(1), response.Data.Prices["sync-token"].Upstreams["Expressions(1)"]["model_ratio"], "unchanged base prices are included for a complete price preview")
	assert.Equal(t, float64(4), response.Data.Prices["sync-token"].Upstreams["Expressions(1)"]["completion_ratio"])
	assert.Equal(t, float64(0), response.Data.Prices["sync-token"].Upstreams["Expressions(1)"]["cache_ratio"])
	assert.Equal(t, float64(0), response.Data.Prices["sync-free"].Upstreams["Legacy(2)"]["model_ratio"])
	assert.NotContains(t, response.Data.Prices, "sync-already")
	body["include_unchanged"] = true
	recorder = modelManagementRequest(t, FetchUpstreamRatios, http.MethodPost, "/api/ratio_sync/fetch", body, &response)
	require.True(t, response.Success, recorder.Body.String())
	assert.Equal(t, map[string]any{"billing_mode": "tiered_expr", "billing_expr": expression}, response.Data.Prices["sync-already"].Upstreams["Expressions(1)"])
	assert.NotContains(t, response.Data.Prices["sync-already"].Upstreams, "Legacy(2)")
	assert.NotContains(t, response.Data.Prices, "sync-unpriced")
	assert.NotContains(t, response.Data.Prices, "sync-invalid-expression")
	assert.NotContains(t, response.Data.Differences, "sync-already")
	body["include_reference_prices"] = true
	src := body["upstreams"].([]map[string]any)
	body["upstreams"] = append(src, map[string]any{"id": modelsDevPresetID, "name": modelsDevPresetName, "base_url": server.URL, "endpoint": "/pricing"})
	modelManagementRequest(t, FetchUpstreamRatios, http.MethodPost, "/api/ratio_sync/fetch", body, &response)
	require.True(t, response.Success)
	row := response.Data.Prices["sync-already"]
	assert.Equal(t, map[string]any{"billing_mode": "ratio", "model_ratio": 5.0, "completion_ratio": 3.0}, row.ReferenceOnly["models.dev 价格预设(-101)"])
	assert.NotContains(t, row.ReferenceOnly, "Legacy(2)")
	assert.NotContains(t, row.Upstreams, "models.dev 价格预设(-101)")
	// A standalone preset still quotes the model when the site's expression
	// leaves the site-pricing synchronization with no candidates.
	body["upstreams"] = body["upstreams"].([]map[string]any)[2:]
	response.Data.Prices = nil
	response.Data.Differences = nil
	modelManagementRequest(t, FetchUpstreamRatios, http.MethodPost, "/api/ratio_sync/fetch", body, &response)
	require.True(t, response.Success)
	row = response.Data.Prices["sync-already"]
	assert.Empty(t, row.Upstreams)
	assert.Contains(t, row.ReferenceOnly, "models.dev 价格预设(-101)")
	assert.NotContains(t, response.Data.Differences, "sync-already")
}

func TestOfficialPriceRefreshOnlyUpdatesImportedPresetPrices(t *testing.T) {
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			db := modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
			require.NoError(t, db.AutoMigrate(&model.SystemTask{}))
			previousReferences := reference_pricing_setting.ToJSONString()
			t.Cleanup(func() { require.NoError(t, reference_pricing_setting.UpdateByJSONString(previousReferences)) })
			expression := `tier("base", p * 3 + c * 12)`
			var mu sync.Mutex
			requested := map[string]int{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				requested[r.URL.Path]++
				mu.Unlock()
				if r.URL.Path != "/preset" {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				encoded, err := common.Marshal(map[string]any{"success": true, "data": map[string]any{
					"model_ratio":      map[string]float64{"preset-changed": 0.5, "preset-same": 2, "manual": 9, "reseller": 9, "renamed": 9, "preset-new": 1},
					"completion_ratio": map[string]float64{"preset-changed": 8},
					"model_price":      map[string]float64{"preset-legacy": 0.02, "preset-jump": 0.16, "preset-free": 0},
					"billing_mode":     map[string]string{"preset-expression": "tiered_expr", "preset-long": "tiered_expr"},
					"billing_expr":     map[string]string{"preset-expression": expression, "preset-long": `c > 2000 ? tier("long", (p+c)*8) : tier("short", (p+c)*2)`},
				}})
				require.NoError(t, err)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(encoded)
			}))
			defer server.Close()
			original := map[string]reference_pricing_setting.Entry{
				"preset-changed":    {ModelRatio: lo.ToPtr(1.0), CompletionRatio: lo.ToPtr(4.0), Source: "官方倍率预设(-100)", UpdatedAt: 1},
				"preset-long":       {BillingMode: "tiered_expr", BillingExpr: `tier("base", (p+c)*2)`, Source: officialRatioPresetName, UpdatedAt: 1},
				"preset-same":       {ModelRatio: lo.ToPtr(2.0), Source: "官方倍率预设(-100)", UpdatedAt: 1},
				"preset-legacy":     {ModelPrice: lo.ToPtr(0.04), Source: officialRatioPresetName, UpdatedAt: 1},
				"preset-expression": {ModelRatio: lo.ToPtr(1.0), Source: "官方倍率预设(-100)", UpdatedAt: 1},
				"preset-jump":       {ModelPrice: lo.ToPtr(0.1), Source: officialRatioPresetName, UpdatedAt: 1},
				"preset-free":       {ModelPrice: lo.ToPtr(1.0), Source: officialRatioPresetName, UpdatedAt: 1},
				"preset-gone":       {ModelRatio: lo.ToPtr(3.0), Source: "官方倍率预设(-100)", UpdatedAt: 1},
				"manual":            {ModelRatio: lo.ToPtr(1.0), UpdatedAt: 1},
				"reseller":          {ModelRatio: lo.ToPtr(1.0), Source: "Reseller(5)", UpdatedAt: 1},
				"renamed":           {AliasOf: "preset-changed"},
				"down-model":        {ModelRatio: lo.ToPtr(1.0), Source: "models.dev 价格预设(-101)", UpdatedAt: 1},
			}
			saved, err := common.Marshal(original)
			require.NoError(t, err)
			require.NoError(t, model.UpdateOption(reference_pricing_setting.OptionKey, string(saved)))

			result, err := refreshOfficialReferencePrices(context.Background(), []dto.UpstreamDTO{
				{ID: -100, Name: officialRatioPresetName, BaseURL: server.URL, Endpoint: "/preset"},
				{ID: -101, Name: modelsDevPresetName, BaseURL: server.URL, Endpoint: "/down"},
				{ID: -102, Name: "Unused", BaseURL: server.URL, Endpoint: "/unused"},
			})
			require.NoError(t, err)
			assert.Equal(t, model.ReferencePricingRefresh{Updated: 2, Unchanged: 1, NotQuoted: 1, PendingReview: 4}, result.ReferencePricingRefresh)
			assert.Equal(t, []string{"models.dev 价格预设(-101)"}, result.FailedSources)
			assert.Zero(t, requested["/unused"], "a preset no saved price came from is not fetched")

			var stored model.Option
			require.NoError(t, model.DB.Where(&model.Option{Key: reference_pricing_setting.OptionKey}).First(&stored).Error)
			prices, err := reference_pricing_setting.ParseJSONString(stored.Value)
			require.NoError(t, err)
			assert.Equal(t, prices, reference_pricing_setting.GetCopy(), "the refresh is saved and loaded")
			assert.NotContains(t, prices, "preset-new", "a refresh never adds a model")
			changed := prices["preset-changed"]
			assert.Equal(t, 0.5, *changed.ModelRatio)
			assert.Equal(t, 8.0, *changed.CompletionRatio)
			assert.Equal(t, "官方倍率预设(-100)", changed.Source)
			assert.Equal(t, 0.02, *prices["preset-legacy"].ModelPrice)
			expr := prices["preset-expression"]
			require.NotNil(t, expr.Pending)
			assert.Equal(t, original["preset-expression"].ModelRatio, expr.ModelRatio)
			assert.Equal(t, int64(1), expr.UpdatedAt)
			assert.Equal(t, expression, expr.Pending.BillingExpr)
			require.NotNil(t, prices["preset-long"].Pending)
			assert.Equal(t, original["preset-long"].BillingExpr, prices["preset-long"].BillingExpr)
			jump := prices["preset-jump"]
			require.NotNil(t, jump.Pending)
			assert.Equal(t, 0.1, *jump.ModelPrice)
			assert.Equal(t, 0.16, *jump.Pending.ModelPrice)
			require.NotNil(t, prices["preset-free"].Pending)

			assert.Greater(t, prices["preset-same"].UpdatedAt, int64(1), "a confirmed price records the refresh time")
			for _, name := range []string{"preset-gone", "manual", "reseller", "renamed", "down-model"} {
				assert.Equal(t, original[name], prices[name], "%s keeps its saved price", name)
			}
			const path = "/api/option/model_reference_pricing"
			response := struct{ Success bool }{}
			modelManagementRequest(t, UpdateModelReferencePricing, http.MethodPatch, path, gin.H{"set": gin.H{
				"third-party": gin.H{"model_price": 1, "source": "OpenRouter(7)"}, "another-model": gin.H{"model_price": 2},
			}}, &response)
			assert.False(t, response.Success)
			assert.Equal(t, prices, reference_pricing_setting.GetCopy(), "an invalid batch must not partially apply")
			for _, review := range []struct {
				name   string
				accept bool
			}{
				{"preset-jump", true}, {"preset-expression", false},
			} {
				body := gin.H{"review": gin.H{"model": review.name, "quote": prices[review.name].Pending, "accept": review.accept}}
				modelManagementRequest(t, UpdateModelReferencePricing, http.MethodPatch, path, body, &response)
				require.True(t, response.Success)
				assert.Equal(t, http.StatusConflict, modelManagementRequest(t, UpdateModelReferencePricing, http.MethodPatch, path, body, nil).Code)
			}
			reviewed := reference_pricing_setting.GetCopy()
			assert.Equal(t, jump.Pending.ModelPrice, reviewed["preset-jump"].ModelPrice)
			assert.Equal(t, jump.Source, reviewed["preset-jump"].Source)
			assert.Empty(t, reviewed["preset-expression"].Source)
			assert.Equal(t, expr.ModelRatio, reviewed["preset-expression"].ModelRatio)
			assert.Nil(t, reviewed["preset-jump"].Pending)
			assert.Nil(t, reviewed["preset-expression"].Pending)
			// The free quote is withdrawn when the source returns to its saved price.
			_, err = model.RefreshImportedModelReferencePricing(map[string]map[string]reference_pricing_setting.Entry{
				officialRatioPresetName: {"preset-free": {ModelPrice: lo.ToPtr(1.0)}},
			})
			require.NoError(t, err)
			assert.Nil(t, reference_pricing_setting.GetCopy()["preset-free"].Pending)
		})
	}
}
