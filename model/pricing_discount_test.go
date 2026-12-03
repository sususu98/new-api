package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/reference_pricing_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setDiscountTestPrices(t *testing.T, modelRatios string, references string) {
	t.Helper()
	previousRatios := ratio_setting.ModelRatio2JSONString()
	previousReferences := reference_pricing_setting.ToJSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousRatios))
		require.NoError(t, reference_pricing_setting.UpdateByJSONString(previousReferences))
	})
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(modelRatios))
	require.NoError(t, reference_pricing_setting.UpdateByJSONString(references))
}

func TestOfficialPricingDiscount(t *testing.T) {
	now := time.Date(2026, 12, 2, 2, 7, 0, 0, time.UTC)
	setDiscountTestPrices(t, `{"site-ratio-model": 0.5, "agy-official-model": 0.5, "token-vs-call-model": 0.5,"cache-model": 0.5}`, `{
		"site-ratio-model": {"model_ratio": 1.25, "completion_ratio": 4, "source": "官方倍率预设(-100)"},
		"site-call-model": {"model_price": 0.04},
		"site-free-model": {"model_price": 0.04},
		"site-unpriced-model": {"model_ratio": 1.25},
		"site-expr-model": {"model_ratio": 5, "completion_ratio": 5, "cache_ratio": 0.1},
		"cache-model": {"model_ratio": 1, "completion_ratio": 1, "cache_ratio": 0.1},
		"free-official-cache": {"model_ratio": 1, "cache_ratio": 0},
		"legacy-reseller": {"model_price": 1, "source":"Private reseller(5)"},
		"free-official-output": {"billing_mode":"tiered_expr","billing_expr":"tier(\"input\", p*2)"},
		"official-expression": {"billing_mode":"tiered_expr","billing_expr":"tier(\"official\", p * 2 + c * 2)"},
		"official-cache-write": {"billing_mode":"tiered_expr","billing_expr":"tier(\"official\", p * 10 + c * 50 + cr * 1 + cc * 12.5)"},
		"timed-reference": {"billing_mode":"tiered_expr","billing_expr":"minute(\"UTC\") == 7 ? tier(\"now\", fixed(0.2)) : tier(\"later\", fixed(0.1))"},
		"site-fixed-model": {"model_price": 0.0015},
		"site-task-model": {"model_price": 1},
		"token-vs-call-model": {"model_price": 0.04},
		"official-model": {"model_ratio": 1, "completion_ratio": 4, "source": "models.dev 价格预设(-101)"},
		"agy-official-model": {"alias_of": "official-model"}
	}`)
	longContextExpr := `len <= 272000 ? tier("standard", p * 5 + c * 25 + cr * 0.5) : tier("long_context", p * 10 + c * 37.5 + cr * 1)`

	tests := []struct {
		name           string
		pricing        Pricing
		wantRatio      float64
		wantComponents map[string]float64
		wantOfficial   map[string]float64
		wantSource     string
	}{
		{
			name:           "token price uses the larger of the input and output ratios",
			pricing:        Pricing{ModelName: "site-ratio-model", ModelRatio: 0.5, CompletionRatio: 5},
			wantRatio:      0.5,
			wantComponents: map[string]float64{"input": 0.4, "output": 0.5},
			wantOfficial:   map[string]float64{"input": 2.5, "output": 10},
			wantSource:     "official_preset",
		},
		{
			name:      "official expression bills cached tokens at the input price",
			pricing:   Pricing{ModelName: "official-expression", BillingMode: "tiered_expr", BillingExpr: `tier("site", p + c + cr * 4)`},
			wantRatio: 2, wantComponents: map[string]float64{"input": 0.5, "output": 0.5, "cache_read": 2},
			wantOfficial: map[string]float64{"input": 2, "output": 2, "cache_read": 2},
		},
		{
			name:      "matching cache write discount preserves the headline ratio",
			pricing:   Pricing{ModelName: "official-cache-write", BillingMode: "tiered_expr", BillingExpr: `tier("site", p * 5 + c * 25 + cr * 0.5 + cc * 6.25)`},
			wantRatio: 0.5, wantComponents: map[string]float64{"input": 0.5, "output": 0.5, "cache_read": 0.5},
			wantOfficial: map[string]float64{"input": 10, "output": 50, "cache_read": 1},
		},
		{
			name:      "cache write markup raises the conservative headline ratio",
			pricing:   Pricing{ModelName: "official-cache-write", BillingMode: "tiered_expr", BillingExpr: `tier("site", p * 5 + c * 25 + cr * 0.5 + cc * 25)`},
			wantRatio: 2, wantComponents: map[string]float64{"input": 0.5, "output": 0.5, "cache_read": 0.5},
			wantOfficial: map[string]float64{"input": 10, "output": 50, "cache_read": 1},
		},
		{
			name:      "manual or preset text reference compares text terms of a cache-write expression",
			pricing:   Pricing{ModelName: "site-expr-model", BillingMode: "tiered_expr", BillingExpr: `tier("site", p * 5 + c * 25 + cr * 0.5 + cc * 6.25)`},
			wantRatio: 0.5, wantComponents: map[string]float64{"input": 0.5, "output": 0.5, "cache_read": 0.5},
			wantOfficial: map[string]float64{"input": 10, "output": 50, "cache_read": 1},
		},
		{
			name:      "a single completion length can change all token rates",
			pricing:   Pricing{ModelName: "official-expression", BillingMode: "tiered_expr", BillingExpr: `2001 == c ? tier("peak", (p+c)*4) : tier("base", p+c)`},
			wantRatio: 2, wantComponents: map[string]float64{"input": 2, "output": 2, "cache_read": 2},
			wantOfficial: map[string]float64{"input": 2, "output": 2, "cache_read": 2},
		},
		{
			name:           "per-call price compares the request price",
			pricing:        Pricing{ModelName: "site-call-model", QuotaType: 1, ModelPrice: 0.02},
			wantRatio:      0.5,
			wantComponents: map[string]float64{"request": 0.5},
			wantOfficial:   map[string]float64{"request": 0.04},
		},
		{
			name:           "free site price is a zero ratio",
			pricing:        Pricing{ModelName: "site-free-model", QuotaType: 1, ModelPrice: 0},
			wantRatio:      0,
			wantComponents: map[string]float64{"request": 0},
			wantOfficial:   map[string]float64{"request": 0.04},
		},
		{
			name: "long context contributes the worst component price",
			pricing: Pricing{
				ModelName: "site-expr-model", BillingMode: billing_setting.BillingModeTieredExpr, BillingExpr: longContextExpr,
			},
			wantRatio:      1,
			wantComponents: map[string]float64{"input": 1, "output": 0.75, "cache_read": 1},
			wantOfficial:   map[string]float64{"input": 10, "output": 50, "cache_read": 1},
		},
		{
			name: "fixed expression price compares the request price",
			pricing: Pricing{
				ModelName: "site-fixed-model", BillingMode: billing_setting.BillingModeTieredExpr, BillingExpr: `tier("request", fixed(0.00075))`,
			},
			wantRatio:      0.5,
			wantComponents: map[string]float64{"request": 0.5},
			wantOfficial:   map[string]float64{"request": 0.0015},
		},
		{
			name:           "alias compares with the target model's reference",
			pricing:        Pricing{ModelName: "agy-official-model", ModelRatio: 0.5, CompletionRatio: 4},
			wantRatio:      0.5,
			wantComponents: map[string]float64{"input": 0.5, "output": 0.5},
			wantOfficial:   map[string]float64{"input": 2, "output": 8},
			wantSource:     "models_dev",
		},
		{
			name:      "unconfigured cache is billed as full input",
			pricing:   Pricing{ModelName: "cache-model", ModelRatio: 0.5, CompletionRatio: 1},
			wantRatio: 5, wantComponents: map[string]float64{"input": 0.5, "output": 0.5, "cache_read": 5},
			wantOfficial: map[string]float64{"input": 2, "output": 2, "cache_read": 0.2},
		},
		{
			name:      "expression without cache terms charges cached tokens as prompt",
			pricing:   Pricing{ModelName: "cache-model", BillingMode: billing_setting.BillingModeTieredExpr, BillingExpr: `tier("base", p + c)`},
			wantRatio: 5, wantComponents: map[string]float64{"input": 0.5, "output": 0.5, "cache_read": 5},
			wantOfficial: map[string]float64{"input": 2, "output": 2, "cache_read": 0.2},
		},
		{
			name:      "explicitly free cache does not reduce the headline",
			pricing:   Pricing{ModelName: "cache-model", ModelRatio: 0.5, CompletionRatio: 1, CacheRatio: new(0.0)},
			wantRatio: 0.5, wantComponents: map[string]float64{"input": 0.5, "output": 0.5, "cache_read": 0},
			wantOfficial: map[string]float64{"input": 2, "output": 2, "cache_read": 0.2},
		},
		{
			name: "night discount cannot conceal a higher daytime price",
			pricing: Pricing{ModelName: "site-expr-model", BillingMode: billing_setting.BillingModeTieredExpr,
				BillingExpr: `hour("UTC") < 8 ? tier("night", p + c + cr * 0.1) : tier("day", p * 8 + c * 20 + cr * 0.5)`},
			wantRatio: 0.8, wantComponents: map[string]float64{"input": 0.8, "output": 0.4, "cache_read": 0.5},
			wantOfficial: map[string]float64{"input": 10, "output": 50, "cache_read": 1},
		},
		{
			name: "an administrator's narrow context tier is sampled",
			pricing: Pricing{ModelName: "site-expr-model", BillingMode: billing_setting.BillingModeTieredExpr,
				BillingExpr: `12001 <= len && len <= 12003 ? tier("special", p * 9 + c + cr * 0.5) : tier("regular", p + c + cr * 0.1)`},
			wantRatio: 0.9, wantComponents: map[string]float64{"input": 0.9, "output": 0.02, "cache_read": 0.5},
			wantOfficial: map[string]float64{"input": 10, "output": 50, "cache_read": 1},
		},
		{
			name:      "the reference price uses the current minute while the headline uses the worst rate",
			pricing:   Pricing{ModelName: "timed-reference", QuotaType: 1, ModelPrice: 0.05},
			wantRatio: 0.5, wantComponents: map[string]float64{"request": 0.5}, wantOfficial: map[string]float64{"request": 0.2},
		},
		{
			name: "a one-minute peak at a specific hour affects the headline",
			pricing: Pricing{ModelName: "site-call-model", BillingMode: billing_setting.BillingModeTieredExpr,
				BillingExpr: `hour("UTC") == 14 && minute("UTC") == 7 ? tier("peak", fixed(0.04)) : tier("base", fixed(0.01))`},
			wantRatio: 1, wantComponents: map[string]float64{"request": 1}, wantOfficial: map[string]float64{"request": 0.04},
		},
		{
			name:      "a leap day outside the current year still affects the headline",
			pricing:   Pricing{ModelName: "site-call-model", BillingMode: "tiered_expr", BillingExpr: `month("Asia/Shanghai")==2 && day("Asia/Shanghai")==29 ? tier("peak",fixed(0.03)) : tier("regular",fixed(0.01))`},
			wantRatio: 0.75, wantComponents: map[string]float64{"request": 0.75}, wantOfficial: map[string]float64{"request": 0.04},
		},
		{
			name: "a daytime peak in a different month affects the headline",
			pricing: Pricing{ModelName: "site-call-model", BillingMode: billing_setting.BillingModeTieredExpr,
				BillingExpr: `month("UTC") == 6 && hour("UTC") == 14 ? tier("peak", fixed(0.03)) : tier("base", fixed(0.01))`},
			wantRatio: 0.75, wantComponents: map[string]float64{"request": 0.75}, wantOfficial: map[string]float64{"request": 0.04},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			discount := OfficialPricingDiscount(tt.pricing, now)
			require.NotNil(t, discount)
			assert.InDelta(t, tt.wantRatio, discount.Ratio, 1e-9)
			require.Len(t, discount.Components, len(tt.wantComponents))
			for component, ratio := range tt.wantComponents {
				assert.InDelta(t, ratio, discount.Components[component], 1e-9, component)
				assert.InDelta(t, tt.wantOfficial[component], discount.Official[component], 1e-9, component)
			}
			source := tt.wantSource
			if source == "" {
				source = "manual"
			}
			assert.Equal(t, source, discount.Source)
			wire, err := common.Marshal(discount)
			require.NoError(t, err)
			assert.NotContains(t, string(wire), "reference_model")
			assert.NotContains(t, string(wire), "official-model")
		})
	}

	noDiscount := []struct {
		name    string
		pricing Pricing
	}{
		{"old reseller price is kept private", Pricing{ModelName: "legacy-reseller", QuotaType: 1, ModelPrice: 0.1}},
		{"paid cache against free official cache", Pricing{ModelName: "free-official-cache", BillingMode: billing_setting.BillingModeTieredExpr, BillingExpr: `tier("base", p)`}},
		{"a long-context tier uses incompatible billing units", Pricing{ModelName: "site-expr-model", BillingMode: billing_setting.BillingModeTieredExpr, BillingExpr: `len < 200000 ? tier("short", p) : tier("long", fixed(1))`}},
		{"calendar and minute schedule exceeds the comparison budget", Pricing{ModelName: "site-call-model", BillingMode: billing_setting.BillingModeTieredExpr, BillingExpr: `day("UTC") == 25 && hour("UTC") == 14 && minute("UTC") == 7 ? tier("peak", fixed(0.5)) : tier("base", fixed(0.01))`}},
		{"model without a reference", Pricing{ModelName: "no-reference-model", QuotaType: 1, ModelPrice: 0.01}},
		{"fallback ratio of an unpriced model", Pricing{ModelName: "site-unpriced-model", ModelRatio: 37.5, CompletionRatio: 1}},
		{"token price against a per-call reference", Pricing{ModelName: "token-vs-call-model", ModelRatio: 0.5, CompletionRatio: 1}},
		{"task usage expression", Pricing{
			ModelName: "site-task-model", BillingMode: billing_setting.BillingModeTieredExpr, BillingExpr: `tier("task", u("seconds") * 0.1)`,
		}},
		{"request-dependent rate", Pricing{ModelName: "official-expression", BillingMode: "tiered_expr", BillingExpr: `tier("site", p+c) * (param("service_tier") == "fast" ? 4 : 1)`}},
		{"header-dependent rate", Pricing{ModelName: "official-expression", BillingMode: "tiered_expr", BillingExpr: `header("X-Speed") == "fast" ? tier("peak", (p+c)*4) : tier("base", p+c)`}},
		{"site charges for output omitted by the official expression", Pricing{ModelName: "free-official-output", BillingMode: "tiered_expr", BillingExpr: `tier("site",p+c)`}},
		{"site charges for cache write omitted by the official expression", Pricing{ModelName: "official-expression", BillingMode: "tiered_expr", BillingExpr: `tier("site", p + c + cc * 10)`}},
		{"site charges for image tokens without an official image quote", Pricing{ModelName: "official-expression", BillingMode: "tiered_expr", BillingExpr: `tier("site", p + c + img * 10)`}},
		{"correlated clocks in different zones cannot be compared safely", Pricing{ModelName: "official-expression", BillingMode: "tiered_expr", BillingExpr: `hour("Asia/Shanghai") == 1 && hour("UTC") == 17 ? tier("peak",(p+c)*4) : tier("base",p+c)`}},
		{"nonlinear output price", Pricing{ModelName: "official-expression", BillingMode: "tiered_expr", BillingExpr: `tier("site", p+c*c)`}},
		{"task plugin variants", Pricing{
			ModelName: "site-call-model", QuotaType: 1, ModelPrice: 0.02,
			BillingPluginVariants: []PricingPluginVariant{{PluginKey: "video"}},
		}},
	}
	for _, tt := range noDiscount {
		t.Run(tt.name, func(t *testing.T) {
			assert.Nil(t, OfficialPricingDiscount(tt.pricing, now))
		})
	}
}

func TestReferencePricingValidation(t *testing.T) {
	tests := []struct {
		name  string
		value string
		valid bool
	}{
		{"ratio price", `{"a": {"model_ratio": 1, "completion_ratio": 4, "cache_ratio": 0.1}}`, true},
		{"expression price", `{"a": {"billing_mode": "tiered_expr", "billing_expr": "tier(\"base\", p * 2 + c * 8)"}}`, true},
		{"alias of a priced model", `{"a": {"model_price": 0.1}, "b": {"alias_of": "a"}}`, true},
		{"negative ratio", `{"a": {"model_ratio": -1}}`, false},
		{"no price", `{"a": {"completion_ratio": 4}}`, false},
		{"invalid expression", `{"a": {"billing_mode": "tiered_expr", "billing_expr": "p *"}}`, false},
		{"alias of a missing model", `{"b": {"alias_of": "a"}}`, false},
		{"alias of an alias", `{"a": {"model_price": 0.1}, "b": {"alias_of": "a"}, "c": {"alias_of": "b"}}`, false},
		{"alias of itself", `{"a": {"alias_of": "a"}}`, false},
		{"alias with a price", `{"a": {"model_price": 0.1}, "b": {"alias_of": "a", "model_price": 0.2}}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := reference_pricing_setting.ParseJSONString(tt.value)
			if tt.valid {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

func TestModelSquareDiscountBadgeOptionValidation(t *testing.T) {
	tests := []struct {
		key   string
		value string
		valid bool
	}{
		{"model_square_setting.discount_badge_enabled", "true", true},
		{"model_square_setting.discount_badge_enabled", "yes", false},
		{"model_square_setting.discount_badge_threshold", "1", true},
		{"model_square_setting.discount_badge_threshold", "0.95", true},
		{"model_square_setting.discount_badge_threshold", "0", false},
		{"model_square_setting.discount_badge_threshold", "1.5", false},
		{"model_square_setting.discount_badge_threshold", "NaN", false},
		{"model_square_setting.official_price_auto_refresh", "false", true},
		{"model_square_setting.official_price_auto_refresh", "1", false},
		{"model_square_setting.promotion_ends_at", `{"gpt-x":1790000000}`, true},
		{"model_square_setting.promotion_ends_at", `{}`, true},
		{"model_square_setting.promotion_ends_at", `{"gpt-x":0}`, false},
		{"model_square_setting.promotion_ends_at", `{" ":1790000000}`, false},
		{"model_square_setting.promotion_ends_at", `{"gpt-x":"tomorrow"}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.key+"="+tt.value, func(t *testing.T) {
			err := operation_setting.ValidateModelSquareOption(tt.key, tt.value)
			if tt.valid {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

func TestUpdateModelReferencePricing(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&Option{}))
	previousOptions := common.OptionMap
	previousReferences := reference_pricing_setting.ToJSONString()
	common.OptionMap = map[string]string{}
	t.Cleanup(func() {
		DB.Exec("DELETE FROM options")
		common.OptionMap = previousOptions
		require.NoError(t, reference_pricing_setting.UpdateByJSONString(previousReferences))
	})

	require.NoError(t, UpdateModelReferencePricing(map[string]reference_pricing_setting.Entry{
		"official-model":     {ModelRatio: new(1.0), Source: reference_pricing_setting.ModelsDevPresetName, UpdatedAt: 1},
		"agy-official-model": {AliasOf: "official-model"},
	}, nil))
	saved := reference_pricing_setting.GetCopy()
	require.Len(t, saved, 2)
	assert.Equal(t, reference_pricing_setting.ModelsDevPresetName, saved["official-model"].Source)
	assert.Greater(t, saved["official-model"].UpdatedAt, int64(1), "the save time replaces the client time")
	var stored Option
	require.NoError(t, DB.Where(commonKeyCol+" = ?", reference_pricing_setting.OptionKey).First(&stored).Error)
	assert.Contains(t, stored.Value, `"alias_of":"official-model"`)

	err := UpdateModelReferencePricing(map[string]reference_pricing_setting.Entry{
		"broken-model": {ModelRatio: new(-1.0)},
	}, nil)
	require.Error(t, err)
	assert.Len(t, reference_pricing_setting.GetCopy(), 2, "a rejected change leaves the saved prices")

	require.NoError(t, UpdateModelReferencePricing(nil, []string{"official-model"}))
	assert.Empty(t, reference_pricing_setting.GetCopy(), "removing a price removes its aliases")
}

func TestOfficialPriceReviewAtOutputBoundaries(t *testing.T) {
	price := func(expression string) reference_pricing_setting.Entry {
		return reference_pricing_setting.Entry{BillingMode: "tiered_expr", BillingExpr: expression}
	}
	old := price(`tier("base", (p+c)*2)`)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		expr   string
		review bool
	}{
		{`c > 2000 ? tier("long", (p+c)*8) : tier("short", (p+c)*2)`, true},
		{`c == 2001 ? tier("boundary", (p+c)*3) : tier("short", (p+c)*2)`, false},
		{`c > 2000 ? tier("long", (p+c)*2.5) : tier("short", (p+c)*2)`, false},
		{`tier("base", (p+c)*2) * (param("service_tier") == "fast" ? 4 : 1)`, true},
	} {
		assert.Equal(t, tc.review, officialPriceNeedsReview(old, price(tc.expr), now), tc.expr)
	}
}

func TestOfficialReferenceModelMatching(t *testing.T) {
	setDiscountTestPrices(t, "{}", `{
		"gpt-4o-gizmo-*":{"alias_of":"official"}, "official":{"model_price":1}, "gpt-4o-gizmo-exact":{"model_price":2},
		"gemini-2.5-pro-thinking-*":{"model_price":3}
	}`)
	for _, tc := range []struct {
		name, target string
		amount       float64
	}{
		{"gpt-4o-gizmo-exact", "gpt-4o-gizmo-exact", 2}, {"gpt-4o-gizmo-demo", "official", 1},
		{"gemini-2.5-pro-thinking-4096", "gemini-2.5-pro-thinking-*", 3},
	} {
		entry, target, ok := reference_pricing_setting.Resolve(tc.name)
		require.True(t, ok, tc.name)
		require.NotNil(t, entry.ModelPrice)
		assert.Equal(t, tc.amount, *entry.ModelPrice)
		assert.Equal(t, tc.target, target)
	}
	_, _, ok := reference_pricing_setting.Resolve("gpt-4o")
	assert.False(t, ok)
}
