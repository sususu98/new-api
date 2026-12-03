package controller

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/reference_pricing_setting"
	"github.com/gin-gonic/gin"
)

func GetModelPricingConfig(c *gin.Context) {
	snapshot, err := model.GetModelPricingSnapshot(c.QueryArray("model"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, snapshot)
}

func GetModelPricingIssues(c *gin.Context) {
	issues, err := model.GetModelPricingIssues("")
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, issues)
}

func PreviewModelPricingConversion(c *gin.Context) {
	var request struct {
		ModelName string              `json:"model_name"`
		Pricing   model.PricingValues `json:"pricing"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	preview, err := model.PreviewModelPricingConversion(request.ModelName, request.Pricing)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, preview)
}

func PreviewModelPricing(c *gin.Context) {
	var request struct {
		ModelName string              `json:"model_name"`
		Pricing   model.PricingValues `json:"pricing"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	preview, err := model.PreviewModelPricing(request.ModelName, request.Pricing)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, model.ModelPricingDescription{
		Effective:      preview,
		CacheWriteMode: model.ResolveCacheWriteMode(request.ModelName, request.Pricing),
		BillingDetails: model.ResolveLegacyBillingDetails(request.ModelName, preview, request.Pricing),
	})
}

func UpdateModelPricingConfig(c *gin.Context) {
	var request struct {
		Changes []model.ModelPricingChange `json:"changes"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err := model.UpdateModelPricing(request.Changes); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, model.ErrModelPricingConflict) {
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	names := make([]string, 0, len(request.Changes))
	for _, change := range request.Changes {
		names = append(names, change.ModelName)
	}
	recordManageAudit(c, "model.pricing.update", map[string]any{"models": names})
	common.ApiSuccess(c, gin.H{"updated_models": names})
}

func GetModelReferencePricing(c *gin.Context) {
	prices := reference_pricing_setting.GetCopy()
	previews, err := model.ModelReferencePricePreviews(prices)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": prices, "previews": previews})
}

// UpdateModelReferencePricing saves the official reference prices the model
// square compares with. They never change what a request is charged.
func UpdateModelReferencePricing(c *gin.Context) {
	var request struct {
		Set    map[string]reference_pricing_setting.Entry `json:"set"`
		Delete []string                                   `json:"delete"`
		Review *struct {
			Model  string                          `json:"model"`
			Quote  reference_pricing_setting.Entry `json:"quote"`
			Accept *bool                           `json:"accept"`
		} `json:"review"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid request parameter format"))
		return
	}
	if review := request.Review; review != nil {
		if review.Model == "" || review.Accept == nil || len(request.Set)+len(request.Delete) != 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid request parameter format"))
			return
		}
		if err := model.ReviewModelReferencePrice(review.Model, review.Quote, *review.Accept); err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, model.ErrReferencePriceReviewChanged) {
				status = http.StatusConflict
			}
			common.ApiErrorStatus(c, status, err)
			return
		}
		recordManageAudit(c, "model.reference_pricing.review", map[string]any{"model": review.Model, "accepted": *review.Accept})
		common.ApiSuccess(c, reference_pricing_setting.GetCopy())
		return
	}
	if len(request.Set)+len(request.Delete) == 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid request parameter format"))
		return
	}
	if err := model.UpdateModelReferencePricing(request.Set, request.Delete); err != nil {
		status := http.StatusInternalServerError
		var msg *common.Message
		if errors.As(err, &msg) {
			status = http.StatusBadRequest
		}
		common.ApiErrorStatus(c, status, err)
		return
	}
	names := make([]string, 0, len(request.Set))
	for name := range request.Set {
		names = append(names, name)
	}
	recordManageAudit(c, "model.reference_pricing.update", map[string]any{"models": names, "removed": request.Delete})
	common.ApiSuccess(c, reference_pricing_setting.GetCopy())
}

// RefreshModelReferencePricing replaces the official prices imported from the
// built-in pricing presets with their current quotes.
func RefreshModelReferencePricing(c *gin.Context) {
	result, err := refreshOfficialReferencePrices(c.Request.Context(), officialPricePresets)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, err)
		return
	}
	recordManageAudit(c, "model.reference_pricing.refresh", map[string]any{
		"updated":        result.Updated,
		"unchanged":      result.Unchanged,
		"not_quoted":     result.NotQuoted,
		"pending_review": result.PendingReview,
		"failed_sources": result.FailedSources,
	})
	common.ApiSuccess(c, result)
}
