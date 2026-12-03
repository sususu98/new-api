package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/reference_pricing_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type listModelsResponse struct {
	Success bool               `json:"success"`
	Data    []dto.OpenAIModels `json:"data"`
	Object  string             `json:"object"`
}

type userModelsResponse struct {
	Success bool     `json:"success"`
	Data    []string `json:"data"`
}

func setupModelListControllerTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	initModelListColumnNames(t)

	gin.SetMode(gin.TestMode)
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	model.LOG_DB = db

	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Channel{}, &model.Ability{}, &model.Model{}, &model.Vendor{}))

	t.Cleanup(func() {
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})

	return db
}

func initModelListColumnNames(t *testing.T) {
	t.Helper()

	originalIsMasterNode := common.IsMasterNode
	originalSQLitePath := common.SQLitePath
	originalMainDatabaseType := common.MainDatabaseType()
	originalLogDatabaseType := common.LogDatabaseType()
	originalSQLDSN, hadSQLDSN := os.LookupEnv("SQL_DSN")
	defer func() {
		common.IsMasterNode = originalIsMasterNode
		common.SQLitePath = originalSQLitePath
		common.SetDatabaseTypes(originalMainDatabaseType, originalLogDatabaseType)
		if hadSQLDSN {
			require.NoError(t, os.Setenv("SQL_DSN", originalSQLDSN))
		} else {
			require.NoError(t, os.Unsetenv("SQL_DSN"))
		}
	}()

	common.IsMasterNode = false
	common.SQLitePath = fmt.Sprintf("file:%s_init?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, os.Setenv("SQL_DSN", "local"))

	require.NoError(t, model.InitDB())
	if model.DB != nil {
		sqlDB, err := model.DB.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	}
}

func withTieredBillingConfig(t *testing.T, modes map[string]string, exprs map[string]string) {
	t.Helper()

	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		if strings.HasPrefix(key, "billing_setting.") {
			saved[key] = value
		}
		return nil
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(saved))
		model.InvalidatePricingCache()
	})

	modeBytes, err := common.Marshal(modes)
	require.NoError(t, err)
	exprBytes, err := common.Marshal(exprs)
	require.NoError(t, err)

	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": string(modeBytes),
		"billing_setting.billing_expr": string(exprBytes),
	}))
	model.InvalidatePricingCache()
}

func withSelfUseModeDisabled(t *testing.T) {
	t.Helper()

	original := operation_setting.SelfUseModeEnabled
	operation_setting.SelfUseModeEnabled = false
	t.Cleanup(func() {
		operation_setting.SelfUseModeEnabled = original
	})
}

func withSelfUseModeEnabled(t *testing.T) {
	t.Helper()

	original := operation_setting.SelfUseModeEnabled
	operation_setting.SelfUseModeEnabled = true
	t.Cleanup(func() {
		operation_setting.SelfUseModeEnabled = original
	})
}

func decodeListModelsPayload(t *testing.T, recorder *httptest.ResponseRecorder) listModelsResponse {
	t.Helper()

	require.Equal(t, http.StatusOK, recorder.Code)
	var payload listModelsResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	require.Equal(t, "list", payload.Object)
	return payload
}

func decodeListModelsResponse(t *testing.T, recorder *httptest.ResponseRecorder) map[string]struct{} {
	t.Helper()

	payload := decodeListModelsPayload(t, recorder)
	ids := make(map[string]struct{}, len(payload.Data))
	for _, item := range payload.Data {
		ids[item.Id] = struct{}{}
	}
	return ids
}

func pricingByModelName(pricings []model.Pricing) map[string]model.Pricing {
	byName := make(map[string]model.Pricing, len(pricings))
	for _, pricing := range pricings {
		byName[pricing.ModelName] = pricing
	}
	return byName
}

func modelSquareData[T any](t *testing.T, handler gin.HandlerFunc, path, userGroup string) T {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, path, nil)
	if userGroup != "" {
		common.SetContextKey(ctx, constant.ContextKeyUserGroup, userGroup)
	}
	handler(ctx)
	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool `json:"success"`
		Data    T    `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	return response.Data
}

func TestModelSquareGroupVisibility(t *testing.T) {
	originalGroups := setting.UserUsableGroups2JSONString()
	originalRatios := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalGroups))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(originalRatios))
	})

	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			db := modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
			require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Public"}`))
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"internal":2}`))
			require.NoError(t, db.Create(&[]model.Ability{
				{Model: "shared", Group: "default", ChannelId: 1, Enabled: true},
				{Model: "shared", Group: "internal", ChannelId: 1, Enabled: true},
				{Model: "private-only", Group: "internal", ChannelId: 1, Enabled: true},
				{Model: "wildcard", Group: "all", ChannelId: 1, Enabled: true},
				{Model: "wildcard", Group: "internal", ChannelId: 1, Enabled: true},
			}).Error)
			model.InvalidatePricingCache()
			t.Cleanup(model.InvalidatePricingCache)

			guest := pricingByModelName(modelSquareData[[]model.Pricing](t, GetPricing, "/api/pricing", ""))
			assert.Equal(t, []string{"default"}, guest["shared"].EnableGroup)
			assert.Equal(t, []string{"all"}, guest["wildcard"].EnableGroup)
			assert.NotContains(t, guest, "private-only")
			member := pricingByModelName(modelSquareData[[]model.Pricing](t, GetPricing, "/api/pricing", "internal"))
			assert.ElementsMatch(t, []string{"default", "internal"}, member["shared"].EnableGroup)
			assert.Equal(t, []string{"internal"}, member["private-only"].EnableGroup)

			require.NoError(t, db.AutoMigrate(&model.PerfMetric{}))
			ts := time.Now().Add(-time.Hour).Unix()
			require.NoError(t, db.Create(&[]model.PerfMetric{
				{ModelName: "shared", Group: "default", BucketTs: ts, RequestCount: 1, SuccessCount: 1},
				{ModelName: "shared", Group: "internal", BucketTs: ts, RequestCount: 1},
				{ModelName: "private-only", Group: "internal", BucketTs: ts, RequestCount: 1},
			}).Error)
			const detailPath = "/api/perf-metrics?model=shared"
			const summaryPath = "/api/perf-metrics/summary?recent_model=private-only"
			detail := modelSquareData[perfmetrics.QueryResult](t, GetPerfMetrics, detailPath, "")
			require.Len(t, detail.Groups, 1)
			assert.Equal(t, "default", detail.Groups[0].Group)
			denied := modelSquareData[perfmetrics.QueryResult](t, GetPerfMetrics, detailPath+"&group=internal", "")
			assert.Empty(t, denied.Groups)
			summary := modelSquareData[perfmetrics.SummaryAllResult](t, GetPerfMetricsSummary, summaryPath, "")
			require.Len(t, summary.Models, 1)
			assert.Equal(t, "shared", summary.Models[0].ModelName)
			assert.Equal(t, 100.0, summary.Models[0].SuccessRate)
			assert.NotContains(t, summary.RecentSuccessSeries, "private-only")
			allowed := modelSquareData[perfmetrics.QueryResult](t, GetPerfMetrics, detailPath+"&group=internal", "internal")
			require.Len(t, allowed.Groups, 1)
			assert.Equal(t, "internal", allowed.Groups[0].Group)

			require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{}`))
			assert.Empty(t, modelSquareData[[]model.Pricing](t, GetPricing, "/api/pricing", ""))
			assert.Empty(t, modelSquareData[perfmetrics.QueryResult](t, GetPerfMetrics, detailPath, "").Groups)
			assert.Empty(t, modelSquareData[perfmetrics.SummaryAllResult](t, GetPerfMetricsSummary, summaryPath, "").Models)
			dashboard := modelSquareData[perfmetrics.SummaryAllResult](t, GetDashboardPerfMetricsSummary, "/api/data/perf-metrics/summary", "")
			assert.Len(t, dashboard.Models, 2)
			require.NotNil(t, dashboard.Summary)
			assert.Equal(t, 33.33, dashboard.Summary.SuccessRate)
		})
	}
}

func TestModelSquareOrderFollowsSavedSetting(t *testing.T) {
	originalGroups := setting.UserUsableGroups2JSONString()
	originalOrder := *operation_setting.GetModelSquareSetting()
	originalDataExport := common.DataExportEnabled
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalGroups))
		*operation_setting.GetModelSquareSetting() = originalOrder
		common.DataExportEnabled = originalDataExport
	})

	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			db := modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
			// The service caches usage across databases, so usage ordering is
			// covered in the service tests and the query is checked directly below.
			common.DataExportEnabled = false
			*operation_setting.GetModelSquareSetting() = operation_setting.ModelSquareSetting{SortMode: "manual", SortMetric: "tokens", SortDays: 7, SortModels: []string{}}
			require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Public"}`))
			vendor := model.Vendor{Name: "Acme", Icon: "Acme.Color"}
			require.NoError(t, db.Create(&vendor).Error)
			require.NoError(t, db.Create(&model.Model{ModelName: "vip-only", Icon: "Vip.Color", VendorID: vendor.Id, Status: 1}).Error)
			require.NoError(t, db.Create(&[]model.Ability{
				{Model: "alpha", Group: "default", ChannelId: 1, Enabled: true},
				{Model: "gamma", Group: "default", ChannelId: 1, Enabled: true},
				{Model: "vip-only", Group: "vip", ChannelId: 1, Enabled: true},
			}).Error)
			model.InvalidatePricingCache()
			t.Cleanup(model.InvalidatePricingCache)

			manual := []string{"gamma", "alpha"}
			for _, step := range []struct {
				key, value string
				rejected   bool
				want       []string
			}{
				{want: []string{}},
				{key: "model_square_setting.sort_models", value: `["gamma","vip-only","alpha","gamma"]`, want: manual},
				{key: "model_square_setting.sort_mode", value: "random", rejected: true, want: manual},
				{key: "model_square_setting.sort_metric", value: "cost", rejected: true, want: manual},
				{key: "model_square_setting.sort_days", value: "3", rejected: true, want: manual},
				{key: "model_square_setting.sort_models", value: `"gamma"`, rejected: true, want: manual},
			} {
				if step.key != "" {
					err := model.UpdateOption(step.key, step.value)
					if step.rejected {
						require.Error(t, err, step.key)
					} else {
						require.NoError(t, err, step.key)
					}
				}
				recorder := httptest.NewRecorder()
				ctx, _ := gin.CreateTestContext(recorder)
				ctx.Request = httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
				GetPricing(ctx)
				require.Equal(t, http.StatusOK, recorder.Code)
				var response struct {
					ModelOrder map[string][]string `json:"model_order"`
				}
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
				assert.Equal(t, map[string][]string{"recommended": step.want, "requests": {}, "tokens": {}}, response.ModelOrder, step.key)
			}

			// The admin preview offers the models of every group.
			assert.ElementsMatch(t, []modelSquareUsage{
				{ModelName: "alpha"},
				{ModelName: "gamma"},
				{ModelName: "vip-only", Icon: "Vip.Color", VendorName: "Acme", VendorIcon: "Acme.Color"},
			}, modelSquareData[[]modelSquareUsage](t, GetModelSquareUsage, "/api/models/square_usage?days=7", ""))

			require.NoError(t, db.AutoMigrate(&model.QuotaData{}))
			now := time.Now().Unix()
			require.NoError(t, db.Create(&[]model.QuotaData{
				{UserID: 1, Username: "a", ModelName: "alpha", CreatedAt: now - 3600, Count: 3, TokenUsed: 100},
				{UserID: 2, Username: "b", ModelName: "alpha", CreatedAt: now - 7200, Count: 2},
				{UserID: 1, Username: "a", ModelName: "vip-only", CreatedAt: now - 3600, Count: 1},
				{UserID: 1, Username: "a", ModelName: "gamma", CreatedAt: now - 8*24*3600, Count: 9, TokenUsed: 900},
				{UserID: 1, Username: "a", ModelName: "", CreatedAt: now - 3600, Count: 4, TokenUsed: 40},
			}).Error)
			totals, err := model.GetModelUsageTotals(now-7*24*3600, now)
			require.NoError(t, err)
			assert.ElementsMatch(t, []model.ModelUsageTotal{
				{ModelName: "alpha", Requests: 5, Tokens: 100},
				{ModelName: "vip-only", Requests: 1},
			}, totals)
		})
	}
}

func decodeUserModelsResponse(t *testing.T, recorder *httptest.ResponseRecorder) []string {
	t.Helper()

	require.Equal(t, http.StatusOK, recorder.Code)
	var payload userModelsResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	return payload.Data
}

func TestGetUserModelsFiltersByRequestedGroup(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&model.User{
		Id:       1002,
		Username: "playground-model-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "zz-default-only-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-disabled-model", ChannelId: 1, Enabled: false},
	}).Error)

	defaultRecorder := httptest.NewRecorder()
	defaultContext, _ := gin.CreateTestContext(defaultRecorder)
	defaultContext.Request = httptest.NewRequest(http.MethodGet, "/api/user/models?group=default", nil)
	defaultContext.Set("id", 1002)

	GetUserModels(defaultContext)

	defaultModels := decodeUserModelsResponse(t, defaultRecorder)
	require.ElementsMatch(t, []string{"zz-default-only-model"}, defaultModels)

	vipRecorder := httptest.NewRecorder()
	vipContext, _ := gin.CreateTestContext(vipRecorder)
	vipContext.Request = httptest.NewRequest(http.MethodGet, "/api/user/models?group=vip", nil)
	vipContext.Set("id", 1002)

	GetUserModels(vipContext)

	require.Empty(t, decodeUserModelsResponse(t, vipRecorder))
}

func TestGetUserModelsExpandsAutoGroupsInConfiguredOrder(t *testing.T) {
	originalAutoGroups := setting.AutoGroups2JsonString()
	originalUsableGroups := setting.UserUsableGroups2JSONString()
	originalSpecialGroups := ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup.ReadAll()
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateAutoGroupsByJsonString(originalAutoGroups))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalUsableGroups))
		specialGroups := ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup
		specialGroups.Clear()
		specialGroups.AddAll(originalSpecialGroups)
	})

	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["vip","default","unavailable"]`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"auto":"自动分组","default":"默认分组","unavailable":"不可用分组"}`))
	specialGroups := ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup
	specialGroups.Clear()
	specialGroups.Set("default", map[string]string{
		"+:vip":         "VIP 分组",
		"-:unavailable": "",
	})

	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&model.User{
		Id:       1003,
		Username: "playground-auto-model-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "vip", Model: "zz-vip-model", ChannelId: 1, Enabled: true},
		{Group: "vip", Model: "zz-shared-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-default-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-shared-model", ChannelId: 2, Enabled: true},
		{Group: "unavailable", Model: "zz-unavailable-model", ChannelId: 1, Enabled: true},
	}).Error)

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/user/models?group=auto", nil)
	context.Set("id", 1003)

	GetUserModels(context)

	models := decodeUserModelsResponse(t, recorder)
	require.Len(t, models, 3)
	assert.ElementsMatch(t, []string{"zz-vip-model", "zz-shared-model"}, models[:2])
	assert.Equal(t, "zz-default-model", models[2])
}

func TestListModelsIncludesTieredBillingModel(t *testing.T) {
	withSelfUseModeDisabled(t)
	const inherited = "zz-tiered-visible-model@effort:high"
	const rawOnly = "zz-unpriced-model@thinking:on@effort:high"
	prices, ratios := ratio_setting.ModelPrice2JSONString(), ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(prices))
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(ratios))
	})
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"zz-tiered-empty-expr-model":0.1}`))
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"zz-tiered-missing-expr-model":0.5}`))
	withTieredBillingConfig(t, map[string]string{
		rawOnly:                        "tiered_expr",
		"zz-tiered-visible-model":      "tiered_expr",
		"zz-tiered-empty-expr-model":   "tiered_expr",
		"zz-tiered-missing-expr-model": "tiered_expr",
	}, map[string]string{
		rawOnly:                      `tier("unused", p + c)`,
		"zz-tiered-visible-model":    `tier("base", p * 1 + c * 2)`,
		"zz-tiered-empty-expr-model": "   ",
	})

	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&model.User{
		Id:       1001,
		Username: "model-list-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: inherited, ChannelId: 1, Enabled: true},
		{Group: "default", Model: rawOnly, ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-tiered-visible-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-tiered-empty-expr-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-tiered-missing-expr-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-unpriced-model", ChannelId: 1, Enabled: true},
	}).Error)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	ctx.Set("id", 1001)

	ListModels(ctx, constant.ChannelTypeOpenAI)

	ids := decodeListModelsResponse(t, recorder)
	assert.Contains(t, ids, inherited)
	assert.NotContains(t, ids, rawOnly)
	require.Contains(t, ids, "zz-tiered-visible-model")
	require.NotContains(t, ids, "zz-tiered-empty-expr-model")
	require.NotContains(t, ids, "zz-tiered-missing-expr-model")
	require.NotContains(t, ids, "zz-unpriced-model")

	pricingByName := pricingByModelName(model.GetPricing())
	visiblePricing, ok := pricingByName["zz-tiered-visible-model"]
	require.True(t, ok)
	require.Equal(t, "tiered_expr", visiblePricing.BillingMode)
	require.NotEmpty(t, visiblePricing.BillingExpr)

	emptyExprPricing, ok := pricingByName["zz-tiered-empty-expr-model"]
	require.True(t, ok)
	require.Equal(t, "tiered_expr", emptyExprPricing.BillingMode)
	require.Empty(t, emptyExprPricing.BillingExpr)

	missingExprPricing, ok := pricingByName["zz-tiered-missing-expr-model"]
	require.True(t, ok)
	require.Equal(t, "tiered_expr", missingExprPricing.BillingMode)
	require.Empty(t, missingExprPricing.BillingExpr)
}

func TestListModelsUsesAdvancedCustomEndpointTypesFromPricingCache(t *testing.T) {
	withSelfUseModeEnabled(t)
	db := setupModelListControllerTestDB(t)

	originalMemoryCacheEnabled := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	t.Cleanup(func() {
		common.MemoryCacheEnabled = originalMemoryCacheEnabled
		model.InvalidatePricingCache()
	})

	require.NoError(t, db.Create(&model.User{
		Id:       1003,
		Username: "advanced-custom-model-list-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)

	channel := &model.Channel{
		Id:     701,
		Type:   constant.ChannelTypeAdvancedCustom,
		Key:    "advanced-custom-key",
		Status: common.ChannelStatusEnabled,
		Name:   "advanced-custom-channel",
		Group:  "default",
		Models: "gemini-3.5-flash",
	}
	channel.SetOtherSettings(dto.ChannelOtherSettings{
		AdvancedCustom: &dto.AdvancedCustomConfig{
			Routes: []dto.AdvancedCustomRoute{
				{
					IncomingPath: "/v1/chat/completions",
					UpstreamPath: "/v1/chat/completions",
				},
				{
					IncomingPath: "/v1/responses",
					UpstreamPath: "/v1beta/models/{model}:generateContent",
					Converter:    "openai_responses_to_gemini_generate_content",
					Models:       []string{"re:^gemini-"},
				},
			},
		},
	})
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group:     "default",
		Model:     "gemini-3.5-flash",
		ChannelId: 701,
		Enabled:   true,
	}).Error)

	model.InitChannelCache()
	model.GetPricing()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	ctx.Set("id", 1003)

	ListModels(ctx, constant.ChannelTypeOpenAI)

	payload := decodeListModelsPayload(t, recorder)
	require.Len(t, payload.Data, 1)
	require.Equal(t, "gemini-3.5-flash", payload.Data[0].Id)
	require.Equal(t, []constant.EndpointType{
		constant.EndpointTypeOpenAI,
		constant.EndpointTypeOpenAIResponse,
	}, payload.Data[0].SupportedEndpointTypes)
}

func TestListModelsTokenLimitIncludesTieredBillingModel(t *testing.T) {
	withSelfUseModeDisabled(t)
	withTieredBillingConfig(t, map[string]string{
		"zz-token-tiered-visible-model":      "tiered_expr",
		"zz-token-tiered-empty-expr-model":   "tiered_expr",
		"zz-token-tiered-missing-expr-model": "tiered_expr",
	}, map[string]string{
		"zz-token-tiered-visible-model":    `tier("base", p * 1 + c * 2)`,
		"zz-token-tiered-empty-expr-model": "",
	})
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "zz-token-tiered-visible-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-token-tiered-empty-expr-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-token-tiered-missing-expr-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-token-unpriced-model", ChannelId: 1, Enabled: true},
	}).Error)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenModelLimitEnabled, true)
	common.SetContextKey(ctx, constant.ContextKeyTokenModelLimit, map[string]bool{
		"zz-token-tiered-visible-model":      true,
		"zz-token-tiered-empty-expr-model":   true,
		"zz-token-tiered-missing-expr-model": true,
		"zz-token-unpriced-model":            true,
	})

	ListModels(ctx, constant.ChannelTypeOpenAI)

	ids := decodeListModelsResponse(t, recorder)
	require.Contains(t, ids, "zz-token-tiered-visible-model")
	require.NotContains(t, ids, "zz-token-tiered-empty-expr-model")
	require.NotContains(t, ids, "zz-token-tiered-missing-expr-model")
	require.NotContains(t, ids, "zz-token-unpriced-model")
}

func TestListModelsTokenLimitUsesResolvedCustomAutoGroups(t *testing.T) {
	withSelfUseModeEnabled(t)
	originalMax := setting.GetMaxTokenAutoGroups()
	originalUsableGroups := setting.UserUsableGroups2JSONString()
	originalRatios := ratio_setting.GroupRatio2JSONString()
	require.NoError(t, setting.UpdateMaxTokenAutoGroups("5"))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateMaxTokenAutoGroups(fmt.Sprintf("%d", originalMax)))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalUsableGroups))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(originalRatios))
	})

	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "vip", Model: "zz-vip-allowed", ChannelId: 1, Enabled: true},
		{Group: "vip", Model: "zz-vip-denied", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-default-outside-snapshot", ChannelId: 1, Enabled: true},
	}).Error)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "auto")
	common.SetContextKey(ctx, constant.ContextKeyTokenAutoGroups, []string{"vip"})
	common.SetContextKey(ctx, constant.ContextKeyTokenModelLimitEnabled, true)
	common.SetContextKey(ctx, constant.ContextKeyTokenModelLimit, map[string]bool{
		"zz-vip-allowed":              true,
		"zz-default-outside-snapshot": true,
		"zz-not-enabled":              true,
	})

	ListModels(ctx, constant.ChannelTypeOpenAI)
	ids := decodeListModelsResponse(t, recorder)
	require.Equal(t, map[string]struct{}{"zz-vip-allowed": {}}, ids)

	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default"}`))
	emptyRecorder := httptest.NewRecorder()
	emptyCtx, _ := gin.CreateTestContext(emptyRecorder)
	emptyCtx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	common.SetContextKey(emptyCtx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(emptyCtx, constant.ContextKeyTokenGroup, "auto")
	common.SetContextKey(emptyCtx, constant.ContextKeyTokenAutoGroups, []string{"vip"})
	common.SetContextKey(emptyCtx, constant.ContextKeyTokenModelLimitEnabled, true)
	common.SetContextKey(emptyCtx, constant.ContextKeyTokenModelLimit, map[string]bool{"zz-vip-allowed": true})

	require.NotPanics(t, func() {
		ListModels(emptyCtx, constant.ChannelTypeAnthropic)
	})
	var anthropicResponse struct {
		Data    []dto.AnthropicModel `json:"data"`
		FirstID string               `json:"first_id"`
		LastID  string               `json:"last_id"`
	}
	require.NoError(t, common.Unmarshal(emptyRecorder.Body.Bytes(), &anthropicResponse))
	require.Empty(t, anthropicResponse.Data)
	require.Empty(t, anthropicResponse.FirstID)
	require.Empty(t, anthropicResponse.LastID)
}

func TestSetupLoginDoesNotTouchPasswordWhenPasswordFieldOmitted(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.AuditLog{}, &model.UserSession{}, &model.TwoFA{}, &model.PasskeyCredential{}))

	hashedPassword, err := common.Password2Hash("CurrentPassword123")
	require.NoError(t, err)
	user := &model.User{
		Username: "twofa-user",
		Password: hashedPassword,
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
	}
	require.NoError(t, db.Create(user).Error)

	router := gin.New()
	router.GET("/", func(c *gin.Context) {
		setupLogin(&model.User{
			Id:          user.Id,
			AuthVersion: user.AuthVersion,
			Username:    user.Username,
			Role:        user.Role,
			Status:      user.Status,
			Group:       user.Group,
		}, nil, c)
	})

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	router.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code)
	var stored model.User
	require.NoError(t, db.First(&stored, user.Id).Error)
	assert.Equal(t, hashedPassword, stored.Password)
}

func TestPricingShowsLimitedTimeOffersOnlyBesideActiveDiscounts(t *testing.T) {
	now := common.GetTimestamp()
	discount := &model.PricingDiscount{Ratio: 0.5}
	pricing := []model.Pricing{
		{ModelName: "on-offer", EnableGroup: []string{"default"}, OfficialDiscount: discount},
		{ModelName: "offer-ended", EnableGroup: []string{"default"}, OfficialDiscount: discount},
		{ModelName: "no-discount", EnableGroup: []string{"default"}},
	}
	square := &operation_setting.ModelSquareSetting{
		DiscountBadgeEnabled: true,
		PromotionEndsAt:      map[string]int64{"on-offer": now + 3600, "offer-ended": now - 1, "no-discount": now + 3600},
	}
	usable := map[string]string{"default": "Default"}

	shown := filterPricingByUsableGroups(pricing, usable, square)
	require.Len(t, shown, 3)
	assert.Equal(t, now+3600, shown[0].PromotionEndsAt)
	assert.Zero(t, shown[1].PromotionEndsAt, "an ended offer is not sent")
	assert.Zero(t, shown[2].PromotionEndsAt, "an offer only labels a discount badge")

	square.DiscountBadgeEnabled = false
	hidden := filterPricingByUsableGroups(pricing, usable, square)
	assert.Nil(t, hidden[0].OfficialDiscount)
	assert.Zero(t, hidden[0].PromotionEndsAt, "no offer is sent while discount badges are off")
	assert.Same(t, discount, pricing[0].OfficialDiscount, "the shared pricing cache is not changed")
}

func TestModelPromotionEndNotice(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			db := modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
			require.NoError(t, db.AutoMigrate(&model.SystemTask{}))
			square := operation_setting.GetModelSquareSetting()
			previous := *square
			refs := reference_pricing_setting.ToJSONString()
			t.Cleanup(func() {
				*square = previous
				require.NoError(t, reference_pricing_setting.UpdateByJSONString(refs))
				model.InvalidatePricingCache()
			})
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"expired-model":0.5}`))
			require.NoError(t, reference_pricing_setting.UpdateByJSONString(`{"expired-model":{"model_price":1}}`))
			require.NoError(t, db.Create(&model.Ability{Model: "expired-model", Group: "default", ChannelId: 1, Enabled: true}).Error)
			model.InvalidatePricingCache()
			require.NoError(t, db.Save(&model.Option{Key: operation_setting.PromotionEndNotifiedKey, Value: ""}).Error)
			require.NoError(t, model.UpdateOptionsBulk(map[string]string{operation_setting.PromotionEndsAtKey: `{"expired-model":100,"future-model":200}`}))
			calls := 0
			delivered := 0
			notify := func(kind string, render func(string) (string, string)) int {
				calls++
				assert.Equal(t, model.SystemTaskTypePromotionNotice, kind)
				title, body := render("en")
				assert.Equal(t, "Model offers have ended", title)
				assert.Contains(t, body, "base price is still below the official price for expired-model")
				assert.NotContains(t, body, "future-model")
				return delivered
			}
			ctx := t.Context()
			_, err := notifyEndedModelPromotions(ctx, 99, notify)
			require.NoError(t, err)
			_, err = notifyEndedModelPromotions(ctx, 100, notify)
			require.Error(t, err)
			delivered = 1
			names, err := notifyEndedModelPromotions(ctx, 101, notify)
			require.NoError(t, err)
			assert.Equal(t, []string{"expired-model"}, names)
			names, err = notifyEndedModelPromotions(ctx, 102, notify)
			require.NoError(t, err)
			assert.Empty(t, names)
			require.NoError(t, model.UpdateOptionsBulk(map[string]string{operation_setting.PromotionEndsAtKey: `{"expired-model":150,"future-model":200}`}))
			names, err = notifyEndedModelPromotions(ctx, 150, notify)
			require.NoError(t, err)
			assert.Equal(t, []string{"expired-model"}, names)
			assert.Equal(t, 3, calls)
			assert.Equal(t, 0.5, pricingByModelName(model.GetPricing())["expired-model"].ModelPrice)
		})
	}
}

func TestModelReferencePricingAdminPreview(t *testing.T) {
	savedRefs, savedPrices := reference_pricing_setting.ToJSONString(), ratio_setting.ModelPrice2JSONString()
	settings := operation_setting.GetModelSquareSetting()
	badges := settings.DiscountBadgeEnabled
	t.Cleanup(func() {
		settings.DiscountBadgeEnabled = badges
		require.NoError(t, reference_pricing_setting.UpdateByJSONString(savedRefs))
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(savedPrices))
		model.InvalidatePricingCache()
	})
	settings.DiscountBadgeEnabled = false
	require.NoError(t, reference_pricing_setting.UpdateByJSONString(`{"gpt-4o-gizmo-*":{"alias_of":"official"},"official":{"model_price":2,"source":"models.dev 价格预设(-101)"},"free":{"model_price":1},"unlisted":{"model_price":4}}`))
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			db := modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"gpt-4o-gizmo-*":2.5,"free":0,"unlisted":1}`))
			require.NoError(t, db.Create(&[]model.Ability{{Model: "gpt-4o-gizmo-demo", Group: "default", ChannelId: 1, Enabled: true}, {Model: "free", Group: "default", ChannelId: 1, Enabled: true}}).Error)
			model.InvalidatePricingCache()
			var res struct {
				Success  bool
				Data     map[string]reference_pricing_setting.Entry
				Previews map[string]struct {
					ReferenceModel string   `json:"reference_model"`
					Source         string   `json:"source"`
					BaseRatio      *float64 `json:"base_ratio"`
				}
			}
			modelManagementRequest(t, GetModelReferencePricing, http.MethodGet, "/api/option/model_reference_pricing", nil, &res)
			require.True(t, res.Success)
			assert.NotContains(t, res.Data, "gpt-4o-gizmo-demo")
			for name, ratio := range map[string]float64{"gpt-4o-gizmo-demo": 1.25, "free": 0, "unlisted": 0.25} {
				require.NotNil(t, res.Previews[name].BaseRatio, name)
				assert.Equal(t, ratio, *res.Previews[name].BaseRatio)
			}
			assert.Equal(t, "official", res.Previews["gpt-4o-gizmo-demo"].ReferenceModel)
			assert.Equal(t, reference_pricing_setting.ModelsDevPresetName+"(-101)", res.Previews["gpt-4o-gizmo-demo"].Source)
			assert.Contains(t, res.Previews, "official")
			assert.Nil(t, res.Previews["official"].BaseRatio)
			public := pricingByModelName(modelSquareData[[]model.Pricing](t, GetPricing, "/api/pricing", ""))
			require.Contains(t, public, "gpt-4o-gizmo-demo")
			assert.Nil(t, public["gpt-4o-gizmo-demo"].OfficialDiscount)
			assert.NotContains(t, public, "unlisted")
		})
	}
}

func TestTextPricingDiscountAgreesWithActiveBilling(t *testing.T) {
	settings := operation_setting.GetModelSquareSetting()
	savedBadges, savedRefs, savedUnit := settings.DiscountBadgeEnabled, reference_pricing_setting.ToJSONString(), common.QuotaPerUnit
	t.Cleanup(func() {
		settings.DiscountBadgeEnabled, common.QuotaPerUnit = savedBadges, savedUnit
		require.NoError(t, reference_pricing_setting.UpdateByJSONString(savedRefs))
		model.InvalidatePricingCache()
	})
	settings.DiscountBadgeEnabled = true
	require.NoError(t, reference_pricing_setting.UpdateByJSONString(`{
		"text-ratio":{"model_ratio":1,"completion_ratio":2,"cache_ratio":0.25},
		"text-ratio@effort:high":{"alias_of":"text-ratio"},
		"text-ratio@thinking:off":{"model_ratio":1,"completion_ratio":2},
		"text-call@effort:high":{"model_price":1},
		"text-expression":{"alias_of":"text-ratio"},
		"text-missing":{"alias_of":"text-ratio"},
		"text-blank":{"model_price":1}
	}`))
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			db := modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
			require.NoError(t, db.AutoMigrate(&model.QuotaData{}, &model.SystemTask{}))
			require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"text-ratio":0.5,"text-missing":0.5}`))
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"text-blank":0.5,"text-call":0.25}`))
			require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"text-ratio":2}`))
			require.NoError(t, ratio_setting.UpdateCacheRatioByJSONString(`{"text-ratio":0.25}`))
			withTieredBillingConfig(t, map[string]string{"text-expression": "tiered_expr", "text-missing": "tiered_expr", "text-blank": "tiered_expr"},
				map[string]string{"text-expression": `tier("site", p + c*2 + cr*0.25)`, "text-blank": "  "})
			for _, name := range []string{"text-ratio", "text-ratio@effort:high", "text-ratio@thinking:off", "text-call@effort:high", "text-expression", "text-missing", "text-blank"} {
				require.NoError(t, db.Create(&model.Ability{Model: name, Group: "default", ChannelId: 1, Enabled: true}).Error)
			}
			for _, tc := range []struct {
				unit  int
				ratio float64
			}{{500000, 0.5}, {250000, 1}} {
				require.NoError(t, model.UpdateOption("QuotaPerUnit", fmt.Sprint(tc.unit)))
				var catalog struct {
					QuotaPerUnit float64 `json:"quota_per_unit"`
					Data         []model.Pricing
				}
				modelManagementRequest(t, GetPricing, http.MethodGet, "/api/pricing", nil, &catalog)
				assert.EqualValues(t, tc.unit, catalog.QuotaPerUnit)
				public := pricingByModelName(catalog.Data)
				var admin struct {
					Previews map[string]model.ReferencePricePreview
				}
				modelManagementRequest(t, GetModelReferencePricing, http.MethodGet, "/api/option/model_reference_pricing", nil, &admin)
				for name, want := range map[string]float64{"text-ratio": tc.ratio, "text-ratio@effort:high": tc.ratio, "text-expression": 0.5} {
					discount := public[name].OfficialDiscount
					require.NotNil(t, discount, name)
					assert.Equal(t, want, discount.Ratio, name)
					assert.Equal(t, map[string]float64{"input": want, "output": want, "cache_read": want}, discount.Components, name)
					assert.Equal(t, map[string]float64{"input": 2, "output": 4, "cache_read": 0.5}, discount.Official, name)
					require.NotNil(t, admin.Previews[name].BaseRatio, name)
					assert.Equal(t, want, *admin.Previews[name].BaseRatio, name)
				}
				call := public["text-call@effort:high"]
				assert.Equal(t, 1, call.QuotaType)
				assert.Equal(t, 0.25, call.ModelPrice)
				require.NotNil(t, call.OfficialDiscount)
				assert.Equal(t, 0.25, call.OfficialDiscount.Ratio)
				require.NotNil(t, admin.Previews[call.ModelName].BaseRatio)
				assert.Equal(t, 0.25, *admin.Previews[call.ModelName].BaseRatio)
				partial := public["text-ratio@thinking:off"]
				require.NotNil(t, partial.CacheRatio)
				assert.Equal(t, 0.25, *partial.CacheRatio)
				assert.Nil(t, partial.OfficialDiscount)
				require.Contains(t, admin.Previews, partial.ModelName)
				assert.Nil(t, admin.Previews[partial.ModelName].BaseRatio)
				for _, name := range []string{"text-missing", "text-blank"} {
					require.Contains(t, public, name)
					assert.Equal(t, "tiered_expr", public[name].BillingMode, name)
					assert.Empty(t, public[name].BillingExpr, name)
					assert.Nil(t, public[name].OfficialDiscount, name)
					require.Contains(t, admin.Previews, name)
					assert.Nil(t, admin.Previews[name].BaseRatio, name)
				}
			}
		})
	}
}

func TestTextDiscountMatchesSettledUsage(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}))
	square := operation_setting.GetModelSquareSetting()
	global := model_setting.GetGlobalSettings()
	previousBlacklist := global.ThinkingModelBlacklist
	previousBadges, previousReferences := square.DiscountBadgeEnabled, reference_pricing_setting.ToJSONString()
	previousUnit, previousGroups := common.QuotaPerUnit, ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		global.ThinkingModelBlacklist = previousBlacklist
		square.DiscountBadgeEnabled, common.QuotaPerUnit = previousBadges, previousUnit
		require.NoError(t, reference_pricing_setting.UpdateByJSONString(previousReferences))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousGroups))
		model.InvalidatePricingCache()
	})
	global.ThinkingModelBlacklist = nil
	square.DiscountBadgeEnabled, common.QuotaPerUnit = true, 500000
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	const requested = "qwen3-max@thinking:on@effort:high"
	const canonical = "qwen3-max@effort:high@thinking:on"
	expressions := map[string]string{
		requested:     `tier("requested", p + c)`,
		canonical:     `tier("canonical", p * 2 + c * 2)`,
		"text-cache":  `len > 2000 ? tier("long", cr * 5) : tier("short", p * 0)`,
		"text-output": `tier("text", c * 3)`,
		"text-free":   `tier("free", p * 0 + c * 0)`,
	}
	modes := map[string]string{}
	for name := range expressions {
		modes[name] = "tiered_expr"
	}
	withTieredBillingConfig(t, modes, expressions)
	require.NoError(t, reference_pricing_setting.UpdateByJSONString(`{
		"qwen3-max@thinking:on@effort:high":{"alias_of":"quoted-text"},
		"qwen3-max@effort:high@thinking:on":{"model_ratio":4,"completion_ratio":1},
		"quoted-text":{"model_ratio":1,"completion_ratio":1},
		"text-cache":{"alias_of":"quoted-text"},
		"text-free":{"alias_of":"quoted-text"},
		"text-output":{"model_ratio":1}
	}`))
	for _, name := range []string{requested, "text-cache", "text-output", "text-free"} {
		require.NoError(t, db.Create(&model.Ability{Model: name, Group: "default", ChannelId: 1, Enabled: true}).Error)
	}
	catalogue := pricingByModelName(modelSquareData[[]model.Pricing](t, GetPricing, "/api/pricing", ""))
	var admin struct {
		Previews map[string]model.ReferencePricePreview
	}
	modelManagementRequest(t, GetModelReferencePricing, http.MethodGet, "/api/option/model_reference_pricing", nil, &admin)
	assert.Equal(t, "quoted-text", admin.Previews[requested].ReferenceModel)

	cached := dto.Usage{PromptTokens: 1_000_000, TotalTokens: 1_000_000}
	cached.PromptTokensDetails.CachedTokens = cached.PromptTokens
	for _, tc := range []struct {
		name  string
		usage dto.Usage
		usd   float64
		ratio *float64
	}{
		{requested, dto.Usage{PromptTokens: 1_000_000, TotalTokens: 1_000_000}, 2, new(1.0)},
		{"text-cache", cached, 5, nil},
		{"text-output", dto.Usage{CompletionTokens: 1_000_000, TotalTokens: 1_000_000}, 3, nil},
		{"text-free", cached, 0, new(0.0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			info := &relaycommon.RelayInfo{OriginModelName: tc.name, UsingGroup: "default"}
			_, err := helper.ModelPriceHelper(ctx, info, tc.usage.PromptTokens, &types.TokenCountMeta{})
			require.NoError(t, err)
			require.NotNil(t, info.TieredBillingSnapshot)
			expr := info.TieredBillingSnapshot.ExprString
			params := service.BuildTieredTokenParams(&tc.usage, false, billingexpr.UsedVars(expr))
			settled, quota, result := service.TryTieredSettle(info, params)
			require.True(t, settled)
			require.NotNil(t, result)
			assert.Equal(t, tc.usd, float64(quota)/common.QuotaPerUnit)
			require.Contains(t, catalogue, tc.name)
			assert.Equal(t, expr, catalogue[tc.name].BillingExpr)
			require.Contains(t, admin.Previews, tc.name)
			assert.Equal(t, tc.ratio, admin.Previews[tc.name].BaseRatio)
			discount := catalogue[tc.name].OfficialDiscount
			if tc.ratio == nil {
				assert.Nil(t, discount)
				return
			}
			require.NotNil(t, discount)
			assert.Equal(t, *tc.ratio, discount.Ratio)
		})
	}

	t.Run("changing a reasoning exemption refreshes the published price", func(t *testing.T) {
		require.NoError(t, model.UpdateOption("global.thinking_model_blacklist", fmt.Sprintf("[%q]", requested)))
		updated := pricingByModelName(modelSquareData[[]model.Pricing](t, GetPricing, "/api/pricing", ""))[requested]
		assert.Equal(t, expressions[requested], updated.BillingExpr)
		require.NotNil(t, updated.OfficialDiscount)
		assert.Equal(t, 0.5, updated.OfficialDiscount.Ratio)
		modelManagementRequest(t, GetModelReferencePricing, http.MethodGet, "/api/option/model_reference_pricing", nil, &admin)
		require.NotNil(t, admin.Previews[requested].BaseRatio)
		assert.Equal(t, 0.5, *admin.Previews[requested].BaseRatio)
	})
}
