package controller

import (
	"context"
	"fmt"
	"html"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// RegisterScheduledSystemTasks wires the periodic channel test, balance update,
// upstream model update, async task polling (Midjourney / Suno / video) and
// task history cleanup jobs into the system task framework so a DB lease
// dedups execution across multiple master instances and each run is recorded
// as one task row. Call this before service.StartSystemTaskRunner.
func RegisterScheduledSystemTasks() {
	service.RegisterSystemTaskHandler(channelTestHandler{})
	service.RegisterSystemTaskHandler(channelBalanceHandler{})
	service.RegisterSystemTaskHandler(modelUpdateHandler{})
	service.RegisterSystemTaskHandler(midjourneyPollHandler{})
	service.RegisterSystemTaskHandler(asyncTaskPollHandler{})
	service.RegisterSystemTaskHandler(systemTaskCleanupHandler{})
	service.RegisterSystemTaskHandler(officialPriceRefreshHandler{})
	service.RegisterSystemTaskHandler(promotionEndNoticeHandler{})
}

// officialPriceRefreshHandler refreshes, once a day, the official prices
// imported from the built-in pricing presets. A run that could not fetch a
// preset fails after saving what the other presets quoted.
type officialPriceRefreshHandler struct{}

func (officialPriceRefreshHandler) Type() string { return model.SystemTaskTypeOfficialPrices }

func (officialPriceRefreshHandler) Enabled() bool {
	return operation_setting.ModelSquareSnapshot().OfficialPriceAutoRefresh
}

func (officialPriceRefreshHandler) Interval() time.Duration { return 24 * time.Hour }

func (officialPriceRefreshHandler) NewPayload() any { return nil }

func (officialPriceRefreshHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	result, err := refreshOfficialReferencePrices(ctx, officialPricePresets)
	if err == nil && len(result.FailedSources) > 0 {
		err = fmt.Errorf("failed to fetch %s", strings.Join(result.FailedSources, ", "))
	}
	status := model.SystemTaskStatusSucceeded
	if err != nil {
		status = model.SystemTaskStatusFailed
	}
	finishSystemTaskHandler(task, runnerID, status, result, err)
}

type promotionEndNoticeHandler struct{}

func (promotionEndNoticeHandler) Type() string            { return model.SystemTaskTypePromotionNotice }
func (promotionEndNoticeHandler) Interval() time.Duration { return 5 * time.Minute }
func (promotionEndNoticeHandler) NewPayload() any         { return nil }
func (promotionEndNoticeHandler) Enabled() bool {
	square := operation_setting.ModelSquareSnapshot()
	now := common.GetTimestamp()
	for name, end := range square.PromotionEndsAt {
		if end <= now && square.PromotionEndNotified[name] != end {
			return true
		}
	}
	return false
}

func (promotionEndNoticeHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	names, err := notifyEndedModelPromotions(ctx, common.GetTimestamp(), service.NotifyRootUsers)
	status := model.SystemTaskStatusSucceeded
	if err != nil {
		status = model.SystemTaskStatusFailed
	}
	finishSystemTaskHandler(task, runnerID, status, map[string]any{"models": names}, err)
}

// The scheduler holds the task lease. Read the saved deadlines and receipts
// so a different master can take the next run before its option cache syncs.
func notifyEndedModelPromotions(ctx context.Context, now int64, notify func(string, func(string) (string, string)) int) ([]string, error) {
	var rows []model.Option
	query := model.DB.WithContext(ctx).Where(&model.Option{Key: operation_setting.PromotionEndsAtKey}).
		Or(&model.Option{Key: operation_setting.PromotionEndNotifiedKey})
	if err := query.Find(&rows).Error; err != nil {
		return nil, err
	}
	var ends, notified map[string]int64
	for _, row := range rows {
		if strings.TrimSpace(row.Value) == "" {
			continue
		}
		target := &ends
		if row.Key == operation_setting.PromotionEndNotifiedKey {
			target = &notified
		}
		if err := common.UnmarshalJsonStr(row.Value, target); err != nil {
			return nil, err
		}
	}
	receipts := make(map[string]int64)
	var ended []string
	for modelName, end := range ends {
		if end > now {
			continue
		}
		receipts[modelName] = end
		if notified[modelName] != end {
			ended = append(ended, modelName)
		}
	}
	if len(ended) == 0 {
		return nil, nil
	}
	slices.Sort(ended)
	var belowOfficial []string
	for _, price := range model.GetPricing() {
		if price.OfficialDiscount != nil && price.OfficialDiscount.Ratio < 1 {
			if _, found := slices.BinarySearch(ended, price.ModelName); found {
				belowOfficial = append(belowOfficial, price.ModelName)
			}
		}
	}
	slices.Sort(belowOfficial)
	sent := notify(model.SystemTaskTypePromotionNotice, func(lang string) (string, string) {
		body := i18n.Translate(lang, i18n.MsgPromotionEnded, map[string]any{"Models": html.EscapeString(strings.Join(ended, ", "))})
		if len(belowOfficial) > 0 {
			body += " " + i18n.Translate(lang, i18n.MsgPromotionStillDiscounted, map[string]any{"Models": html.EscapeString(strings.Join(belowOfficial, ", "))})
		}
		return i18n.Translate(lang, i18n.MsgPromotionEndedSubject), body
	})
	if sent == 0 {
		return ended, fmt.Errorf("no root user received the model promotion end notice")
	}
	data, err := common.Marshal(receipts)
	if err != nil {
		return ended, err
	}
	return ended, model.UpdateOptionsBulk(map[string]string{operation_setting.PromotionEndNotifiedKey: string(data)})
}

// systemTaskCleanupHandler deletes, once a day, the finished system tasks
// older than the configured retention.
type systemTaskCleanupHandler struct{}

func (systemTaskCleanupHandler) Type() string { return model.SystemTaskTypeCleanup }

func (systemTaskCleanupHandler) Enabled() bool { return true }

func (systemTaskCleanupHandler) Interval() time.Duration { return 24 * time.Hour }

func (systemTaskCleanupHandler) NewPayload() any { return nil }

func (systemTaskCleanupHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	days := max(operation_setting.GetSystemTaskSetting().RetentionDays, 1)
	deleted, err := model.DeleteFinishedSystemTasks(ctx, common.GetTimestamp()-int64(days)*24*60*60)
	status := model.SystemTaskStatusSucceeded
	if err != nil {
		status = model.SystemTaskStatusFailed
	}
	finishSystemTaskHandler(task, runnerID, status, map[string]int64{"deleted_count": deleted}, err)
}

// channelTestHandler runs the scheduled "test all channels" job. Enablement and
// cadence still come from the monitor settings; only the execution path moved
// into the system task runner.
type channelTestHandler struct{}

func (channelTestHandler) Type() string { return model.SystemTaskTypeChannelTest }

func (channelTestHandler) Enabled() bool {
	return operation_setting.GetMonitorSetting().AutoTestChannelEnabled
}

func (channelTestHandler) Interval() time.Duration {
	minutes := operation_setting.GetMonitorSetting().AutoTestChannelMinutes
	if minutes <= 0 {
		minutes = 10
	}
	return time.Duration(minutes * float64(time.Minute))
}

func (channelTestHandler) NewPayload() any { return nil }

// channelTestTaskPayload controls one channel_test run. A nil/empty payload is a
// scheduled run, which uses the configured monitor ChannelTestMode and does not
// notify. A manual "test all channels" trigger sets Mode=scheduled_all and
// Notify=true to reproduce the legacy manual behavior (test every channel and
// notify root on completion).
type channelTestTaskPayload struct {
	Mode   string `json:"mode,omitempty"`
	Notify bool   `json:"notify,omitempty"`
}

func (channelTestHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	payload := channelTestTaskPayload{}
	if err := task.DecodePayload(&payload); err != nil {
		finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, nil, err)
		return
	}
	summary, err := runChannelTestTask(ctx, payload.Mode, payload.Notify, service.NewSystemTaskProgressReporter(task, runnerID))
	if err != nil {
		finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, nil, err)
		return
	}
	finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusSucceeded, summary, nil)
}

// channelBalanceHandler runs an update of all balances, queued by an
// administrator or every CHANNEL_UPDATE_FREQUENCY minutes when that is set.
// Its progress is the task's state, so every node can show it.
type channelBalanceHandler struct{}

func (channelBalanceHandler) Type() string { return model.SystemTaskTypeChannelBalance }

func (channelBalanceHandler) Enabled() bool {
	return common.GetEnvOrDefault("CHANNEL_UPDATE_FREQUENCY", 0) > 0
}

func (channelBalanceHandler) Interval() time.Duration {
	return time.Duration(common.GetEnvOrDefault("CHANNEL_UPDATE_FREQUENCY", 0)) * time.Minute
}

func (channelBalanceHandler) NewPayload() any { return nil }

func (channelBalanceHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	summary, err := updateAllChannelsBalance(ctx, service.NewSystemTaskProgressReporter(task, runnerID))
	if err != nil {
		finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, summary, err)
		return
	}
	finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusSucceeded, summary, nil)
}

// modelUpdateHandler runs the scheduled upstream model update detection job.
type modelUpdateHandler struct{}

func (modelUpdateHandler) Type() string { return model.SystemTaskTypeModelUpdate }

func (modelUpdateHandler) Enabled() bool {
	return common.GetEnvOrDefaultBool("CHANNEL_UPSTREAM_MODEL_UPDATE_TASK_ENABLED", true)
}

func (modelUpdateHandler) Interval() time.Duration {
	intervalMinutes := common.GetEnvOrDefault(
		"CHANNEL_UPSTREAM_MODEL_UPDATE_TASK_INTERVAL_MINUTES",
		channelUpstreamModelUpdateTaskDefaultIntervalMinutes,
	)
	if intervalMinutes < 1 {
		intervalMinutes = channelUpstreamModelUpdateTaskDefaultIntervalMinutes
	}
	return time.Duration(intervalMinutes) * time.Minute
}

func (modelUpdateHandler) NewPayload() any { return nil }

// modelUpdateTaskPayload controls one model_update run. A scheduled run
// (Manual=false) respects the per-channel minimum check interval and may
// auto-apply detected models when a channel has auto-sync enabled. A manual
// "detect all" trigger sets Manual=true to reproduce the legacy detect-all
// semantics: force a re-check regardless of the interval and never auto-apply,
// so the admin reviews and applies changes explicitly.
type modelUpdateTaskPayload struct {
	Manual bool `json:"manual,omitempty"`
}

func (modelUpdateHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	payload := modelUpdateTaskPayload{}
	if err := task.DecodePayload(&payload); err != nil {
		finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, nil, err)
		return
	}
	summary := runChannelUpstreamModelUpdateTaskOnce(ctx, payload.Manual, !payload.Manual, service.NewSystemTaskProgressReporter(task, runnerID))
	finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusSucceeded, summary, nil)
}

// midjourneyPollHandler runs one Midjourney polling pass per scheduled run.
// Enabled() folds the "are there unfinished tasks?" check into enablement so the
// scheduler creates no row when the system is idle; only when at least one
// Midjourney task is in progress does a row get scheduled.
type midjourneyPollHandler struct{}

func (midjourneyPollHandler) Type() string { return model.SystemTaskTypeMidjourneyPoll }

func (midjourneyPollHandler) Enabled() bool {
	return constant.UpdateTask && model.HasUnfinishedMidjourneyTasks()
}

func (midjourneyPollHandler) Interval() time.Duration { return 15 * time.Second }

func (midjourneyPollHandler) NewPayload() any { return nil }

func (midjourneyPollHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	summary := runMidjourneyTaskUpdateOnce(ctx, service.NewSystemTaskProgressReporter(task, runnerID))
	finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusSucceeded, summary, nil)
}

// asyncTaskPollHandler runs one async-task (Suno/video) polling pass per
// scheduled run. Like midjourneyPollHandler, Enabled() folds in the unfinished
// task existence check so an idle system schedules no rows.
type asyncTaskPollHandler struct{}

func (asyncTaskPollHandler) Type() string { return model.SystemTaskTypeAsyncTaskPoll }

func (asyncTaskPollHandler) Enabled() bool {
	return constant.UpdateTask && model.HasUnfinishedSyncTasks()
}

func (asyncTaskPollHandler) Interval() time.Duration { return 15 * time.Second }

func (asyncTaskPollHandler) NewPayload() any { return nil }

func (asyncTaskPollHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	summary := service.RunTaskPollingOnce(ctx, service.NewSystemTaskProgressReporter(task, runnerID))
	finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusSucceeded, summary, nil)
}

func finishSystemTaskHandler(task *model.SystemTask, runnerID string, status model.SystemTaskStatus, result any, runErr error) {
	errorMessage := ""
	if runErr != nil {
		errorMessage = runErr.Error()
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, status, result, errorMessage); err != nil {
		common.SysLog(common.LogText("system task %s failed to persist result: %v", task.TaskID, err))
	}
}
