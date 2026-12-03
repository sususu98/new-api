// Package reference_pricing_setting stores the official reference prices that
// the model square compares site prices with. They are display data only and
// never take part in billing.
package reference_pricing_setting

import (
	"fmt"
	"maps"
	"math"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

const OptionKey = "ModelReferencePricing"

const (
	BillingModeRatio      = "ratio"
	BillingModeTieredExpr = "tiered_expr"
	maxSourceLength       = 128
)

// The built-in pricing presets, the only sources an official price may be
// imported from. Imports name the source "<name>(<id>)"; older ones "<name>".
const (
	OfficialPresetID    = -100
	OfficialPresetName  = "官方倍率预设"
	ModelsDevPresetID   = -101
	ModelsDevPresetName = "models.dev 价格预设"
)

// Public names of where an official price came from, safe to show anyone.
const (
	PublicSourceOfficialPreset = "official_preset"
	PublicSourceModelsDev      = "models_dev"
	PublicSourceManual         = "manual"
)

// PublicSource names the source of an official price without revealing a
// channel: a built-in preset, manual entry, or "" for anything else.
func PublicSource(source string) string {
	switch source {
	case "":
		return PublicSourceManual
	case OfficialPresetName, fmt.Sprintf("%s(%d)", OfficialPresetName, OfficialPresetID):
		return PublicSourceOfficialPreset
	case ModelsDevPresetName, fmt.Sprintf("%s(%d)", ModelsDevPresetName, ModelsDevPresetID):
		return PublicSourceModelsDev
	default:
		return ""
	}
}

// IsPresetSource reports whether an upstream can supply official references.
func IsPresetSource(source string) bool {
	label := PublicSource(source)
	return label == PublicSourceOfficialPreset || label == PublicSourceModelsDev
}

// Entry is one model's official price, using the pricing sync field names so an
// upstream quote can be stored as received. AliasOf reuses another model's
// entry instead of a price, for site models renamed from an official name.
type Entry struct {
	ModelRatio      *float64 `json:"model_ratio,omitempty"`
	CompletionRatio *float64 `json:"completion_ratio,omitempty"`
	CacheRatio      *float64 `json:"cache_ratio,omitempty"`
	ModelPrice      *float64 `json:"model_price,omitempty"`
	BillingMode     string   `json:"billing_mode,omitempty"`
	BillingExpr     string   `json:"billing_expr,omitempty"`
	AliasOf         string   `json:"alias_of,omitempty"`
	Source          string   `json:"source,omitempty"`
	UpdatedAt       int64    `json:"updated_at,omitempty"`
	// Pending is a quote a refresh found too far from the price to apply on
	// its own; it waits for an administrator to accept or reject it.
	Pending *Entry `json:"pending,omitempty"`
}

// SamePrice reports whether two entries hold the same price, whatever their
// source and update time.
func (entry Entry) SamePrice(other Entry) bool {
	for _, pair := range [][2]*float64{
		{entry.ModelRatio, other.ModelRatio},
		{entry.CompletionRatio, other.CompletionRatio},
		{entry.CacheRatio, other.CacheRatio},
		{entry.ModelPrice, other.ModelPrice},
	} {
		if (pair[0] == nil) != (pair[1] == nil) || pair[0] != nil && *pair[0] != *pair[1] {
			return false
		}
	}
	return entry.BillingMode == other.BillingMode && entry.BillingExpr == other.BillingExpr && entry.AliasOf == other.AliasOf
}

var (
	entries     = map[string]Entry{}
	entriesLock sync.RWMutex
)

// Validate checks one entry on its own. Alias targets are checked against the
// whole map by ValidateEntries.
func Validate(name string, entry Entry) error {
	if strings.TrimSpace(name) == "" {
		return common.NewMessage("Model name is required")
	}
	if len(entry.Source) > maxSourceLength {
		return common.NewMessage("Invalid reference price for {{model}}", map[string]any{"model": name})
	}
	if entry.AliasOf != "" {
		if entry.AliasOf == name || entry.ModelRatio != nil || entry.ModelPrice != nil || entry.BillingExpr != "" || entry.Pending != nil {
			return common.NewMessage("Invalid reference price for {{model}}", map[string]any{"model": name})
		}
		return nil
	}
	if entry.Pending != nil {
		if entry.Pending.Pending != nil || entry.Pending.AliasOf != "" {
			return common.NewMessage("Invalid reference price for {{model}}", map[string]any{"model": name})
		}
		if err := Validate(name, *entry.Pending); err != nil {
			return err
		}
	}
	for _, value := range []*float64{entry.ModelRatio, entry.CompletionRatio, entry.CacheRatio, entry.ModelPrice} {
		if value != nil && (math.IsNaN(*value) || math.IsInf(*value, 0) || *value < 0) {
			return common.NewMessage("Invalid reference price for {{model}}", map[string]any{"model": name})
		}
	}
	switch entry.BillingMode {
	case BillingModeTieredExpr:
		if strings.TrimSpace(entry.BillingExpr) == "" {
			return common.NewMessage("Invalid reference price for {{model}}", map[string]any{"model": name})
		}
		if _, err := billingexpr.CompileFromCache(entry.BillingExpr); err != nil {
			return common.NewMessage("Invalid reference price for {{model}}", map[string]any{"model": name})
		}
	case "", BillingModeRatio:
		if entry.ModelPrice == nil && entry.ModelRatio == nil {
			return common.NewMessage("Invalid reference price for {{model}}", map[string]any{"model": name})
		}
	default:
		return common.NewMessage("Invalid reference price for {{model}}", map[string]any{"model": name})
	}
	return nil
}

// ValidateEntries checks every entry and that each alias points at a priced
// entry, so an alias never chains or loops.
func ValidateEntries(values map[string]Entry) error {
	for name, entry := range values {
		if err := Validate(name, entry); err != nil {
			return err
		}
		if entry.AliasOf == "" {
			continue
		}
		if target, ok := values[entry.AliasOf]; !ok || target.AliasOf != "" {
			return common.NewMessage("Invalid reference price for {{model}}", map[string]any{"model": name})
		}
	}
	return nil
}

func ParseJSONString(value string) (map[string]Entry, error) {
	parsed := map[string]Entry{}
	if strings.TrimSpace(value) == "" {
		return parsed, nil
	}
	if err := common.UnmarshalJsonStr(value, &parsed); err != nil {
		return nil, common.NewMessage("Invalid reference price data")
	}
	if parsed == nil {
		parsed = map[string]Entry{}
	}
	if err := ValidateEntries(parsed); err != nil {
		return nil, err
	}
	return parsed, nil
}

func UpdateByJSONString(value string) error {
	parsed, err := ParseJSONString(value)
	if err != nil {
		return err
	}
	entriesLock.Lock()
	entries = parsed
	entriesLock.Unlock()
	return nil
}

func ToJSONString() string {
	entriesLock.RLock()
	defer entriesLock.RUnlock()
	encoded, err := common.Marshal(entries)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

func GetCopy() map[string]Entry {
	entriesLock.RLock()
	defer entriesLock.RUnlock()
	return maps.Clone(entries)
}

// Resolve returns the priced entry for a model, following one alias. The
// returned name is the model whose price was used.
func Resolve(name string) (Entry, string, bool) {
	entriesLock.RLock()
	defer entriesLock.RUnlock()
	return ResolveFrom(entries, name)
}

// ResolveFrom prefers a stored exact override to the gateway's normalized model
// name. Alias targets always name an explicitly stored price.
func ResolveFrom(prices map[string]Entry, name string) (Entry, string, bool) {
	entry, ok := prices[name]
	if !ok {
		name = ratio_setting.FormatMatchingModelName(name)
		entry, ok = prices[name]
	}
	if !ok {
		return Entry{}, "", false
	}
	if entry.AliasOf == "" {
		return entry, name, true
	}
	target, ok := prices[entry.AliasOf]
	if !ok || target.AliasOf != "" {
		return Entry{}, "", false
	}
	return target, entry.AliasOf, true
}
