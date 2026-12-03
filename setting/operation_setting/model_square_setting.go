package operation_setting

import (
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	ModelSquareSortManual = "manual"
	ModelSquareSortUsage  = "usage"
	ModelSquareSortMixed  = "mixed"

	ModelSquareMetricRequests = "requests"
	ModelSquareMetricTokens   = "tokens"
)

// ModelSquareSetting holds the Recommended order of the model square and its
// official price discount badge.
type ModelSquareSetting struct {
	SortMode   string   `json:"sort_mode"`   // manual, usage or mixed
	SortMetric string   `json:"sort_metric"` // usage metric: requests or tokens
	SortDays   int      `json:"sort_days"`   // usage period in days: 1, 7 or 30
	SortModels []string `json:"sort_models"` // manual order, or the pinned models in mixed mode
	// DiscountBadgeEnabled shows how the displayed price compares with the
	// imported official reference price.
	DiscountBadgeEnabled bool `json:"discount_badge_enabled"`
	// DiscountBadgeThreshold is the largest price/official ratio that still
	// shows a badge.
	DiscountBadgeThreshold float64 `json:"discount_badge_threshold"`
	// OfficialPriceAutoRefresh replaces, once a day, the official prices
	// imported from the built-in pricing presets with their current quotes.
	OfficialPriceAutoRefresh bool `json:"official_price_auto_refresh"`
	// PromotionEndsAt maps a model to the Unix time its limited-time offer
	// ends. The model square counts down beside the discount badge until then;
	// the price itself never changes with it.
	PromotionEndsAt      map[string]int64 `json:"promotion_ends_at"`
	PromotionEndNotified map[string]int64 `json:"promotion_end_notified"`
}

const DefaultDiscountBadgeThreshold = 0.95
const PromotionEndsAtKey = "model_square_setting.promotion_ends_at"
const PromotionEndNotifiedKey = "model_square_setting.promotion_end_notified"

// An empty manual list keeps the model square in name order.
var modelSquareSetting = ModelSquareSetting{
	SortMode:               ModelSquareSortManual,
	SortMetric:             ModelSquareMetricTokens,
	SortDays:               7,
	SortModels:             []string{},
	DiscountBadgeThreshold: DefaultDiscountBadgeThreshold,
	PromotionEndsAt:        map[string]int64{},
	PromotionEndNotified:   map[string]int64{},
}

func init() {
	config.GlobalConfig.Register("model_square_setting", &modelSquareSetting)
}

func GetModelSquareSetting() *ModelSquareSetting {
	return &modelSquareSetting
}

// ModelSquareSnapshot keeps a request on one set of options during a refresh.
// Map options are replaced wholesale. The sort list can be updated in place.
func ModelSquareSnapshot() ModelSquareSetting {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	settings := modelSquareSetting
	settings.SortModels = slices.Clone(settings.SortModels)
	return settings
}

// ValidateModelSquareOption rejects model square values the square cannot use.
func ValidateModelSquareOption(key, value string) error {
	setting, ok := strings.CutPrefix(key, "model_square_setting.")
	if !ok {
		return nil
	}
	valid := false
	switch setting {
	case "sort_mode":
		valid = slices.Contains([]string{ModelSquareSortManual, ModelSquareSortUsage, ModelSquareSortMixed}, value)
	case "sort_metric":
		valid = value == ModelSquareMetricRequests || value == ModelSquareMetricTokens
	case "sort_days":
		valid = slices.Contains([]string{"1", "7", "30"}, value)
	case "sort_models":
		var names []string
		valid = common.UnmarshalJsonStr(value, &names) == nil
	case "discount_badge_enabled", "official_price_auto_refresh":
		if value != "true" && value != "false" {
			return common.NewMessage("Invalid model square discount badge setting")
		}
		return nil
	case "discount_badge_threshold":
		threshold, err := strconv.ParseFloat(value, 64)
		if err != nil || !(threshold > 0 && threshold <= 1) {
			return common.NewMessage("Invalid model square discount badge setting")
		}
		return nil
	case "promotion_ends_at", "promotion_end_notified":
		var endsAt map[string]int64
		if common.UnmarshalJsonStr(value, &endsAt) != nil {
			return common.NewMessage("Invalid limited-time offer setting")
		}
		for name, end := range endsAt {
			if strings.TrimSpace(name) == "" || end <= 0 {
				return common.NewMessage("Invalid limited-time offer setting")
			}
		}
		return nil
	}
	if !valid {
		return common.NewMessage("Invalid model square order setting")
	}
	return nil
}
