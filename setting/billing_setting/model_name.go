package billing_setting

import (
	kitreasoning "github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/reasoning"
)

// HasPriceOrRatioEntry checks configured prices after wildcard normalization.
// The self-use fallback is not an explicit model price.
func HasPriceOrRatioEntry(name string) bool {
	formatted := ratio_setting.FormatMatchingModelName(name)
	if _, ok := ratio_setting.GetModelPrice(formatted, false); ok {
		return true
	}
	return ratio_setting.HasConfiguredModelRatio(formatted) || GetBillingMode(formatted) == BillingModeTieredExpr
}

// ResolveBillingModelName selects the price for an ordinary relay request.
// Explicit reasoning modifiers use canonical order, while a configured
// literal legacy name takes precedence over its reasoning and base prices.
func ResolveBillingModelName(origin string) string {
	if !kitreasoning.ParseModelModifiers(origin).HasModifiers() && HasPriceOrRatioEntry(origin) {
		return origin
	}
	for _, name := range reasoning.CanonicalBillingModelNames(origin) {
		if HasPriceOrRatioEntry(name) {
			return name
		}
	}
	base := reasoning.BaseModelName(origin)
	if deepSeekBase, _, _, ok := kitreasoning.ParseDeepSeekV4ThinkingSuffix(base); ok && !model_setting.ShouldPreserveThinkingSuffix(base) && HasPriceOrRatioEntry(deepSeekBase) {
		return deepSeekBase
	}
	if base == "" {
		return origin
	}
	return base
}
