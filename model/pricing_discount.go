package model

import (
	"maps"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/reference_pricing_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Compared price components: token prices are USD per million tokens, the
// request price is USD per call.
const (
	DiscountComponentInput     = "input"
	DiscountComponentOutput    = "output"
	DiscountComponentCacheRead = "cache_read"
	DiscountComponentRequest   = "request"
)

// Use a short request for the official prices shown beside the badge.
const discountSampleTokens = 1000

// PricingDiscount compares a model's site price with its official reference
// price. Ratios are site price / official price before the viewer's group
// ratio and recharge rate, which the model square applies on display. Each
// component ratio is the largest over the context lengths and time slots
// compared, and Ratio is the conservative headline: the largest of the input,
// output, cache read and request ratios. Official holds the official prices
// of a short request at the current time.
type PricingDiscount struct {
	Ratio      float64            `json:"ratio"`
	Components map[string]float64 `json:"components"`
	Official   map[string]float64 `json:"official"`
	Sampled    bool               `json:"sampled,omitempty"`
	// Source is the public label for the manual price or pricing preset.
	Source    string `json:"source,omitempty"`
	UpdatedAt int64  `json:"updated_at,omitempty"`
}

// pricingTerms is one price in any of the forms a model can be priced with.
type pricingTerms struct {
	perCall         bool
	modelPrice      float64
	inputPrice      float64 // USD per million input tokens
	completionRatio *float64
	cacheRatio      *float64
	billingExpr     string
	comparison      *billingexpr.PriceComparison
	// cacheAtInputPrice prices cached input at the input price when the price
	// sets no cache price of its own, as billing charges a site price.
	cacheAtInputPrice bool
}

// priceSample is one request a price is read at: its context length and the
// time an expression's time functions read.
type priceSample struct {
	usage billingexpr.TokenParams
	at    time.Time
}

// Integer quantities immediately before, at and after each literal cover
// open, closed, fractional and single-token tiers.
func priceTierQuantities(bounds []float64) []float64 {
	quantities := []float64{discountSampleTokens}
	for _, bound := range bounds {
		n := math.Floor(bound)
		quantities = append(quantities, max(0, n-1), max(0, n), max(0, n+1))
	}
	slices.Sort(quantities)
	return slices.Compact(quantities)
}

func discountSamples(now time.Time, terms ...pricingTerms) []priceSample {
	var inputBounds, promptBounds, outputBounds []float64
	var separatesCache, otherTokenKinds, separateOutput bool
	var clockLocation *time.Location
	var hourly, minutes, weekly, calendar bool
	for _, term := range terms {
		if term.billingExpr == "" {
			continue
		}
		price := term.comparison
		if price == nil {
			return nil
		}
		inputBounds = append(inputBounds, price.ContextBounds...)
		inputBounds = append(inputBounds, price.PromptBounds...)
		promptBounds = append(promptBounds, price.PromptBounds...)
		outputBounds = append(outputBounds, price.CompletionBounds...)
		if location := price.ClockLocation; location != nil {
			if clockLocation != nil && clockLocation.String() != location.String() {
				return nil
			}
			clockLocation = location
		}
		separateOutput = separateOutput || price.Uses("ao") || price.Uses("img_o")
		separatesCache = separatesCache || price.Uses("cr")
		for _, name := range []string{"cc", "cc1h", "cc12h", "img", "img_o", "img_cr", "ai", "ao"} {
			otherTokenKinds = otherTokenKinds || price.Uses(name)
		}
		hourly = hourly || price.Uses("hour")
		minutes = minutes || price.Uses("minute")
		weekly = weekly || price.Uses("weekday")
		calendar = calendar || price.Uses("month") || price.Uses("day")
	}
	// Different multimodal exclusions can put the two prices in different
	// prompt tiers. Calendar and weekday combinations can span several years.
	if (len(promptBounds) > 0 && otherTokenKinds) || (len(outputBounds) > 0 && separateOutput) || (calendar && weekly) {
		return nil
	}
	lengths, outputs := priceTierQuantities(inputBounds), priceTierQuantities(outputBounds)
	var uncached []float64
	if separatesCache && len(promptBounds) > 0 {
		uncached = priceTierQuantities(append(promptBounds, 0))
	}
	step, span := 24*time.Hour, time.Duration(0)
	if hourly {
		step, span = time.Hour, 24*time.Hour
	}
	if minutes {
		step, span = time.Minute, max(time.Hour, span)
	}
	if weekly {
		span = 7 * 24 * time.Hour
	}
	if calendar {
		span = 366 * 24 * time.Hour
	}
	slots := int(span / step)
	const limit = 16_384
	if len(lengths) > limit/(slots+1)/len(outputs) {
		return nil
	}
	if clockLocation != nil {
		now = now.In(clockLocation)
	}
	current := billingexpr.TokenParams{P: discountSampleTokens, Len: discountSampleTokens, C: discountSampleTokens}
	samples := []priceSample{{usage: current, at: now}}
	// A complete leap year contains every month/day pair. Enumerating civil
	// time also covers a local hour skipped by a DST transition in one year.
	start := time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC)
	for _, length := range lengths {
		before, _ := slices.BinarySearch(uncached, length)
		prompts := append([]float64{length}, uncached[:before]...)
		for _, prompt := range prompts {
			for _, output := range outputs {
				usage := billingexpr.TokenParams{P: prompt, Len: length, C: output}
				if usage != current {
					samples = append(samples, priceSample{usage: usage, at: now})
				}
				if len(samples)+slots > limit {
					return nil
				}
				for i := range slots {
					at := start.Add(time.Duration(i) * step)
					samples = append(samples, priceSample{usage: usage, at: at})
				}
			}
		}
	}
	return samples
}

var extraTokenComponents = []struct {
	variable string
	unit     billingexpr.TokenParams
}{
	{"cc", billingexpr.TokenParams{CC: 1}},
	{"cc1h", billingexpr.TokenParams{CC1h: 1}},
	{"cc12h", billingexpr.TokenParams{CC12h: 1}},
	{"img", billingexpr.TokenParams{Img: 1}},
	{"img_o", billingexpr.TokenParams{ImgO: 1}},
	{"img_cr", billingexpr.TokenParams{ImgCR: 1}},
	{"ai", billingexpr.TokenParams{AI: 1}},
	{"ao", billingexpr.TokenParams{AO: 1}},
}

// samplePrices returns the USD price of each text/request component a price
// defines for one request, plus any separately priced cache-write or multimodal
// token components in an expression, or false when it cannot be compared.
func samplePrices(terms pricingTerms, sample priceSample) (map[string]float64, map[string]float64, bool) {
	if terms.billingExpr == "" {
		if terms.perCall {
			return map[string]float64{DiscountComponentRequest: terms.modelPrice}, nil, true
		}
		input := terms.inputPrice
		prices := map[string]float64{DiscountComponentInput: input}
		if terms.completionRatio != nil {
			prices[DiscountComponentOutput] = input * *terms.completionRatio
		}
		if terms.cacheRatio != nil {
			prices[DiscountComponentCacheRead] = input * *terms.cacheRatio
		} else if terms.cacheAtInputPrice {
			prices[DiscountComponentCacheRead] = input
		}
		for _, price := range prices {
			if price < 0 || math.IsNaN(price) || math.IsInf(price, 0) {
				return nil, nil, false
			}
		}
		return prices, nil, true
	}
	if terms.comparison == nil {
		return nil, nil, false
	}
	usage := sample.usage
	if !terms.comparison.Uses("cr") {
		usage.P = usage.Len
	}
	// Each unit is priced with the same request quantities in its tier guards,
	// even when the tier applies to a single exact completion length.
	cost, trace, err := terms.comparison.Run(billingexpr.TokenParams{P: 1}, usage, sample.at)
	if err != nil || math.IsNaN(cost) || math.IsInf(cost, 0) || cost < 0 {
		return nil, nil, false
	}
	if trace.BillingUnit == billingexpr.BillingUnitRequest {
		return map[string]float64{DiscountComponentRequest: cost / 1_000_000}, nil, true
	}
	// For a complete token expression an omitted token term contributes zero.
	// With no dedicated cache term the gateway bills cache reads as input.
	prices := map[string]float64{
		DiscountComponentInput:     cost,
		DiscountComponentOutput:    0,
		DiscountComponentCacheRead: cost,
	}
	for _, component := range []struct {
		variable, key string
		unit          billingexpr.TokenParams
	}{
		{"c", DiscountComponentOutput, billingexpr.TokenParams{C: 1}},
		{"cr", DiscountComponentCacheRead, billingexpr.TokenParams{CR: 1}},
	} {
		if !terms.comparison.Uses(component.variable) {
			continue
		}
		unit, _, err := terms.comparison.Run(component.unit, usage, sample.at)
		if err != nil || math.IsNaN(unit) || math.IsInf(unit, 0) || unit < 0 {
			return nil, nil, false
		}
		prices[component.key] = unit
	}
	var extra map[string]float64
	for _, component := range extraTokenComponents {
		if !terms.comparison.Uses(component.variable) {
			continue
		}
		unit, _, err := terms.comparison.Run(component.unit, usage, sample.at)
		if err != nil || math.IsNaN(unit) || math.IsInf(unit, 0) || unit < 0 {
			return nil, nil, false
		}
		if extra == nil {
			extra = make(map[string]float64)
		}
		extra[component.variable] = unit
	}
	return prices, extra, true
}

// referenceTerms returns the price an official reference entry defines for a
// model, or false when it defines none.
func referenceTerms(reference reference_pricing_setting.Entry) (pricingTerms, bool) {
	terms := pricingTerms{cacheRatio: reference.CacheRatio}
	switch {
	case reference.BillingMode == reference_pricing_setting.BillingModeTieredExpr:
		terms.billingExpr = reference.BillingExpr
		terms.comparison = billingexpr.CompilePriceComparison(reference.BillingExpr)
	case reference.ModelPrice != nil:
		terms.perCall = true
		terms.modelPrice = *reference.ModelPrice
	case reference.ModelRatio != nil:
		// Official presets and manual references store USD per million divided by two.
		terms.inputPrice = *reference.ModelRatio * 2
		terms.completionRatio = reference.CompletionRatio
	default:
		return pricingTerms{}, false
	}
	return terms, true
}

// OfficialPricingDiscount compares a model square entry with the official
// reference price imported for it. It returns nil when the model has no
// reference, its site price is not configured, or a separately billed text
// component has no comparable official price.
func OfficialPricingDiscount(pricing Pricing, now time.Time) *PricingDiscount {
	reference, _, ok := reference_pricing_setting.Resolve(pricing.ModelName)
	if !ok {
		return nil
	}
	siteModel := CatalogBillingModelName(jsplugin.DefaultRegistry.Generation(), pricing.ModelName)
	return discountForReference(pricing, siteModel, reference, now, pricingQuotaPerUnit())
}

func discountForReference(pricing Pricing, siteModel string, reference reference_pricing_setting.Entry, now time.Time, quotaPerUnit float64) *PricingDiscount {
	source := reference_pricing_setting.PublicSource(reference.Source)
	if len(pricing.BillingPluginVariants) > 0 || source == "" {
		return nil
	}
	// Billing charges cached input at the input price when the site sets no
	// cache price.
	site := pricingTerms{
		perCall:           pricing.QuotaType == 1,
		modelPrice:        pricing.ModelPrice,
		completionRatio:   &pricing.CompletionRatio,
		cacheRatio:        pricing.CacheRatio,
		cacheAtInputPrice: true,
	}
	separateCachePrice := site.cacheRatio != nil
	if pricing.BillingMode == billing_setting.BillingModeTieredExpr {
		if pricing.BillingExpr == "" {
			return nil
		}
		site.billingExpr = pricing.BillingExpr
		site.comparison = billingexpr.CompilePriceComparison(pricing.BillingExpr)
		if site.comparison == nil {
			return nil
		}
		separateCachePrice = site.comparison.Uses("cr")
	} else if !site.perCall {
		if !ratio_setting.HasConfiguredModelRatio(siteModel) {
			return nil
		}
		input, err := legacyInputPricePerMillion(pricing.ModelRatio, quotaPerUnit)
		if err != nil || input.IsZero() && pricing.ModelRatio > 0 {
			return nil
		}
		site.inputPrice = input.InexactFloat64()
	}
	official, ok := referenceTerms(reference)
	if !ok {
		return nil
	}
	discount := &PricingDiscount{
		Ratio:      -1,
		Components: make(map[string]float64),
		Official:   make(map[string]float64),
		Source:     source,
		UpdatedAt:  reference.UpdatedAt,
	}
	samples := discountSamples(now, site, official)
	discount.Sampled = len(samples) > 1
	extraWorstRatio := -1.0
	for i, sample := range samples {
		sitePrices, siteExtra, ok := samplePrices(site, sample)
		if !ok {
			return nil
		}
		officialPrices, officialExtra, ok := samplePrices(official, sample)
		if !ok {
			return nil
		}
		_, sitePerCall := sitePrices[DiscountComponentRequest]
		_, officialPerCall := officialPrices[DiscountComponentRequest]
		if sitePerCall != officialPerCall {
			return nil
		}
		for component, sitePrice := range sitePrices {
			officialPrice, quoted := officialPrices[component]
			if !quoted {
				// The input comparison covers cache billed as ordinary input.
				// A separately charged component needs its own official quote.
				if sitePrice > 0 && (component != DiscountComponentCacheRead || separateCachePrice) {
					return nil
				}
				continue
			}
			if officialPrice == 0 && sitePrice == 0 {
				continue
			}
			ratio := sitePrice / officialPrice
			if officialPrice <= 0 || sitePrice < 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
				return nil
			}
			if current, seen := discount.Components[component]; !seen || ratio > current {
				discount.Components[component] = ratio
			}
			if i == 0 {
				discount.Official[component] = officialPrice
			}
		}
		// When the official reference is also a billing expression, compare any
		// separately priced cache-write or multimodal token term too so markups
		// there cannot hide behind text discounts. Legacy text references (manual
		// or models.dev presets) only carry input/output/cache_read prices.
		if official.billingExpr != "" {
			for component, sitePrice := range siteExtra {
				officialPrice, quoted := officialExtra[component]
				if !quoted {
					if sitePrice > 0 {
						return nil
					}
					continue
				}
				if officialPrice == 0 && sitePrice == 0 {
					continue
				}
				ratio := sitePrice / officialPrice
				if officialPrice <= 0 || sitePrice < 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
					return nil
				}
				extraWorstRatio = max(extraWorstRatio, ratio)
			}
		}
	}
	for _, ratio := range discount.Components {
		discount.Ratio = max(discount.Ratio, ratio)
	}
	if discount.Ratio >= 0 && extraWorstRatio > discount.Ratio {
		discount.Ratio = extraWorstRatio
	}
	if discount.Ratio < 0 {
		return nil
	}
	return discount
}

// ReferencePricePreview describes the effective reference of a model for the
// root editor. A missing ratio means there is no comparable site price.
type ReferencePricePreview struct {
	ReferenceModel string   `json:"reference_model"`
	Source         string   `json:"source"`
	BaseRatio      *float64 `json:"base_ratio,omitempty"`
}

// ModelReferencePricePreviews resolves the same site rates used in the model
// square against one snapshot of the administrator's stored references.
func ModelReferencePricePreviews(references map[string]reference_pricing_setting.Entry) (map[string]ReferencePricePreview, error) {
	previews := make(map[string]ReferencePricePreview)
	if len(references) == 0 {
		return previews, nil
	}
	names, err := enabledModels()
	if err != nil {
		return nil, err
	}
	// Include saved references and configured site prices before a channel
	// is enabled, including model names which inherit a normalized rule.
	names = slices.AppendSeq(names, maps.Keys(references))
	names = slices.AppendSeq(names, maps.Keys(ratio_setting.GetModelPriceCopy()))
	names = slices.AppendSeq(names, maps.Keys(ratio_setting.GetModelRatioCopy()))
	names = slices.AppendSeq(names, maps.Keys(billing_setting.GetBillingModeCopy()))
	slices.Sort(names)
	generation := jsplugin.DefaultRegistry.Generation()
	now := time.Now()
	quotaPerUnit := pricingQuotaPerUnit()
	for _, name := range slices.Compact(names) {
		reference, target, ok := reference_pricing_setting.ResolveFrom(references, name)
		if !ok {
			continue
		}
		pricing := Pricing{ModelName: name}
		siteModel := CatalogBillingModelName(generation, name)
		pricing.loadBillingDetails(siteModel, generation, false)
		preview := ReferencePricePreview{ReferenceModel: target, Source: reference.Source}
		if discount := discountForReference(pricing, siteModel, reference, now, quotaPerUnit); discount != nil {
			preview.BaseRatio = &discount.Ratio
		}
		previews[name] = preview
	}
	return previews, nil
}

var modelReferencePricingMu sync.Mutex

// editModelReferencePricing changes the saved official reference prices under
// a lock. It reads the saved value rather than memory, which another node may
// have changed since the last option sync. edit returns false to save nothing.
func editModelReferencePricing(edit func(values map[string]reference_pricing_setting.Entry, now int64) (bool, error)) error {
	modelReferencePricingMu.Lock()
	defer modelReferencePricingMu.Unlock()
	var encoded []byte
	err := DB.Transaction(func(tx *gorm.DB) error {
		row := Option{Key: reference_pricing_setting.OptionKey, Value: "{}"}
		// Create the first row safely and acquire SQLite's writer lock before reading.
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
			return err
		}
		if err := lockForUpdate(tx).First(&row, &Option{Key: reference_pricing_setting.OptionKey}).Error; err != nil {
			return err
		}
		values, err := reference_pricing_setting.ParseJSONString(row.Value)
		if err != nil {
			return err
		}
		changed, err := edit(values, common.GetTimestamp())
		if err != nil || !changed {
			return err
		}
		if err := reference_pricing_setting.ValidateEntries(values); err != nil {
			return err
		}
		encoded, err = common.Marshal(values)
		if err != nil {
			return err
		}
		return tx.Model(&row).Update("value", string(encoded)).Error
	})
	if err != nil || encoded == nil {
		return err
	}
	BumpSyncTopic(SyncTopicOptions)
	if err := updateOptionMap(reference_pricing_setting.OptionKey, string(encoded)); err != nil {
		return err
	}
	RefreshPricing()
	return nil
}

// UpdateModelReferencePricing saves official reference prices and removes
// others; removing a price also removes the aliases that point at it. Set
// entries are stamped with the save time.
func UpdateModelReferencePricing(set map[string]reference_pricing_setting.Entry, remove []string) error {
	return editModelReferencePricing(func(values map[string]reference_pricing_setting.Entry, now int64) (bool, error) {
		for name, entry := range values {
			if slices.Contains(remove, name) || entry.AliasOf != "" && slices.Contains(remove, entry.AliasOf) {
				delete(values, name)
			}
		}
		for name, entry := range set {
			if reference_pricing_setting.PublicSource(entry.Source) == "" {
				return false, common.NewMessage("Official prices can only be imported from the official pricing presets")
			}
			entry.Pending = nil
			entry.UpdatedAt = now
			values[name] = entry
		}
		return true, nil
	})
}

var ErrReferencePriceReviewChanged = common.NewMessage("The pending official price has changed. Refresh and review it again.")

// ReviewModelReferencePrice applies the quote the administrator saw, or keeps
// the existing price as a manual entry. A stale review cannot undo a later edit.
func ReviewModelReferencePrice(name string, quote reference_pricing_setting.Entry, accept bool) error {
	return editModelReferencePricing(func(values map[string]reference_pricing_setting.Entry, now int64) (bool, error) {
		entry := values[name]
		if entry.Pending == nil || entry.Source != quote.Source || !entry.Pending.SamePrice(quote) {
			return false, ErrReferencePriceReviewChanged
		}
		if accept {
			entry = *entry.Pending
		} else {
			entry.Source = ""
		}
		entry.Pending = nil
		entry.UpdatedAt = now
		values[name] = entry
		return true, nil
	})
}

// A change of units, an uncomparable price, or a move outside 50–150% of
// any previous component requires an administrator's decision.
func officialPriceNeedsReview(previous, quote reference_pricing_setting.Entry, now time.Time) bool {
	oldTerms, oldOK := referenceTerms(previous)
	newTerms, newOK := referenceTerms(quote)
	if !oldOK || !newOK {
		return true
	}
	// A change to a request-specific or multimodal expression can be large
	// even when its ordinary text price is identical.
	if oldTerms.billingExpr != newTerms.billingExpr {
		for _, expression := range []string{oldTerms.billingExpr, newTerms.billingExpr} {
			if expression == "" {
				continue
			}
			used := billingexpr.UsedVars(expression)
			for _, variable := range []string{"header", "param", "u", "image_count", "img", "img_o", "img_cr", "ai", "ao", "cc", "cc1h", "cc12h"} {
				if used[variable] {
					return true
				}
			}
		}
	}
	samples := discountSamples(now, oldTerms, newTerms)
	if len(samples) == 0 {
		return true
	}
	for _, sample := range samples {
		oldPrices, _, oldOK := samplePrices(oldTerms, sample)
		newPrices, _, newOK := samplePrices(newTerms, sample)
		if !oldOK || !newOK || len(oldPrices) != len(newPrices) {
			return true
		}
		for component, oldPrice := range oldPrices {
			newPrice, ok := newPrices[component]
			if !ok || newPrice < oldPrice*0.5 || newPrice > oldPrice*1.5 {
				return true
			}
		}
	}
	return false
}

// ReferencePricingRefresh counts the imported official prices a refresh
// confirmed. NotQuoted prices are no longer quoted by their source and keep
// their last price.
type ReferencePricingRefresh struct {
	Updated       int `json:"updated"`
	Unchanged     int `json:"unchanged"`
	NotQuoted     int `json:"not_quoted"`
	PendingReview int `json:"pending_review"`
}

// RefreshImportedModelReferencePricing replaces each imported official price
// with its source's current quote. quotes maps a source name to the prices it
// quotes now. Prices from other sources, manual prices and aliases stay as
// they are, and no model is added. Every confirmed price is stamped with the
// refresh time.
func RefreshImportedModelReferencePricing(quotes map[string]map[string]reference_pricing_setting.Entry) (ReferencePricingRefresh, error) {
	var result ReferencePricingRefresh
	err := editModelReferencePricing(func(values map[string]reference_pricing_setting.Entry, now int64) (bool, error) {
		changed := false
		for name, entry := range values {
			sourceQuotes, ok := quotes[entry.Source]
			if entry.AliasOf != "" || entry.Source == "" || !ok {
				continue
			}
			quote, ok := sourceQuotes[name]
			if !ok {
				result.NotQuoted++
				if entry.Pending != nil {
					entry.Pending = nil
					values[name] = entry
					changed = true
				}
				continue
			}
			quote.Source = entry.Source
			quote.UpdatedAt = now
			if quote.SamePrice(entry) {
				result.Unchanged++
			} else if officialPriceNeedsReview(entry, quote, time.Unix(now, 0)) {
				entry.Pending = &quote
				values[name] = entry
				result.PendingReview++
				changed = true
				continue
			} else {
				result.Updated++
			}
			values[name] = quote
			changed = true
		}
		return changed, nil
	})
	return result, err
}
