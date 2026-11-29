package relay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/channel/providerplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/MoeForge/moego/ojson"
	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
)

const (
	// Cap fallback output-text accumulation so huge streams without usage
	// cannot grow memory unbounded while still providing high-fidelity token
	// estimation (~250K tokens of text).
	interactionsMaxFallbackTextBytes = 1 << 20
	// Cap per-SSE-event data buffer used for JSON inspection on multi-line events.
	interactionsMaxSSEEventInspectBytes = 4 << 20
	// Avoid per-chunk SetWriteDeadline syscalls on small SSE chunks while still
	// advancing deadlines promptly on slow or large writes.
	interactionsDeadlineRefreshInterval = time.Second
	interactionsDeadlineLargeWriteBytes = 4 << 10
	interactionsMaxPingDuration         = 30 * time.Minute
)

var (
	interactionsNewlineBytes     = []byte{'\n'}
	interactionsSSEPingBytes     = []byte(": keep-alive\n\n")
	interactionsDataPrefixBytes  = []byte("data:")
	interactionsDonePayloadBytes = []byte("[DONE]")
	interactionsUsageMarkerLower = []byte("usage")
	interactionsUsageMarkerUpper = []byte("Usage")
	interactionsModelKeyMarker   = []byte(`"model"`)
	interactionsEventTypeMarker  = []byte(`"event_type"`)
	interactionsDeltaKeyMarker   = []byte(`"delta"`)
	interactionsStepKeyMarker    = []byte(`"step"`)
	interactionsContentKeyMarker = []byte(`"content"`)
)

// GeminiInteractionsHelper relays POST /v1beta/interactions in passthrough mode:
// the raw JSON request body is forwarded with unknown fields intact (rewriting
// only model/agent when channel model mapping applies), non-streaming JSON and
// streaming SSE frames are passed back verbatim, and token usage is extracted
// for quota settlement.
func GeminiInteractionsHelper(c *gin.Context, info *relaycommon.RelayInfo) (newAPIError *types.NewAPIError) {
	info.InitChannelMeta(c)

	switch info.ChannelType {
	case constant.ChannelTypeNewAPI,
		constant.ChannelTypeSub2API,
		constant.ChannelTypeGemini,
		constant.ChannelTypeAdvancedCustom:
	default:
		if info.ApiType != constant.APITypeProviderPlugin {
			// Allow retry onto another channel that supports /v1beta/interactions.
			return types.NewError(
				errors.New("channel does not support /v1beta/interactions"),
				types.ErrorCodeInvalidRequest,
			)
		}
	}

	baseReq, ok := info.Request.(*dto.GeminiInteractionsRequest)
	if !ok {
		return types.NewErrorWithStatusCode(
			fmt.Errorf("invalid request type, expected *dto.GeminiInteractionsRequest, got %T", info.Request),
			types.ErrorCodeInvalidRequest,
			http.StatusBadRequest,
			types.ErrOptionWithSkipRetry(),
		)
	}
	request := baseReq.CloneMeta()

	if err := helper.ModelMappedHelper(c, info, request); err != nil {
		return types.NewError(err, types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry())
	}
	if err := helper.ApplyReasoningModelSuffix(c, info, request); err != nil {
		return newConvertRequestFailedError(c, info, err)
	}

	rawBody := []byte(request.RawBody)
	if len(rawBody) == 0 {
		storage, err := common.GetBodyStorage(c)
		if err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		rawBody, err = storage.Bytes()
		if err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
	}

	jsonData, err := buildGeminiInteractionsRequestBody(rawBody, request, info.OriginModelName, info.UpstreamModelName)
	rawBody = nil
	if err != nil {
		return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}

	if jsonData, newAPIError = requestplugin.Outbound(c, info, jsonData); newAPIError != nil {
		return newAPIError
	}
	if len(info.ParamOverride) > 0 {
		jsonData, err = relaycommon.ApplyParamOverrideWithRelayInfo(jsonData, info)
		if err != nil {
			return newAPIErrorFromParamOverride(err)
		}
		if err := helper.ValidateGeminiInteractionsOutboundBody(jsonData); err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeChannelParamOverrideInvalid, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
	}
	if newAPIError = requestplugin.Egress(c, info, jsonData); newAPIError != nil {
		return newAPIError
	}

	logger.LogDebug(c, "requestBody: %s", jsonData)
	body, closer, err := relaycommon.NewOutboundJSONBody(jsonData)
	if err != nil {
		return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}
	defer closer.Close()
	jsonData = nil

	adaptor := GetAdaptor(info.ApiType)
	if adaptor == nil {
		return types.NewError(fmt.Errorf("invalid api type: %d", info.ApiType), types.ErrorCodeInvalidApiType, types.ErrOptionWithSkipRetry())
	}
	adaptor.Init(info)

	resp, err := adaptor.DoRequest(c, info, body)
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}

	statusCodeMappingStr := c.GetString("status_code_mapping")
	httpResp, ok := resp.(*http.Response)
	if !ok || httpResp == nil {
		return types.NewOpenAIError(errors.New("invalid http response"), types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}

	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		defer service.CloseResponseBodyGracefully(httpResp)
		newAPIError = service.RelayErrorHandler(c.Request.Context(), httpResp, false)
		service.ResetStatusCode(newAPIError, statusCodeMappingStr)
		return newAPIError
	}

	var onBeforeSettle func()
	if pp, ok := adaptor.(*providerplugin.Adaptor); ok {
		onBeforeSettle = func() {
			pp.ApplyBillableTools(info)
		}
	}

	contentType := strings.ToLower(strings.TrimSpace(httpResp.Header.Get("Content-Type")))
	if strings.HasPrefix(contentType, "text/event-stream") {
		info.IsStream = true
		return relayGeminiInteractionsStream(c, info, request, httpResp, onBeforeSettle)
	}
	return relayGeminiInteractionsNonStream(c, info, request, httpResp, onBeforeSettle)
}

// buildGeminiInteractionsRequestBody returns rawBody unchanged unless the
// channel mapped the model to a different upstream name or model modifiers /
// request plugins updated generation controls, in which case only the affected
// members are rewritten while unknown fields remain intact.
func buildGeminiInteractionsRequestBody(rawBody []byte, req *dto.GeminiInteractionsRequest, originModel, upstreamModel string) ([]byte, error) {
	if len(rawBody) == 0 {
		return nil, errors.New("empty interactions request body")
	}
	controlsModified := req != nil && req.ControlsModified && req.GenerationConfig != nil
	needModelRewrite := upstreamModel != "" && upstreamModel != originModel
	if !needModelRewrite && !controlsModified {
		return rawBody, nil
	}
	if !ojson.ValidBytes(rawBody) || !ojson.GetBytesNoCopy(rawBody, "@this").IsObject() {
		return nil, errors.New("interactions request body must be a JSON object")
	}
	doc := ojson.NewDoc(rawBody)
	if needModelRewrite {
		targetField := "model"
		if !ojson.GetBytesNoCopy(rawBody, "model").Exists() && ojson.GetBytesNoCopy(rawBody, "agent").Exists() {
			targetField = "agent"
		}
		if err := relaycommon.SetJSONMember(doc, "", targetField, upstreamModel); err != nil {
			return nil, err
		}
	}
	if controlsModified {
		if !doc.Get("generation_config").IsObject() {
			if err := relaycommon.SetJSONMember(doc, "", "generation_config", map[string]any{}); err != nil {
				return nil, err
			}
		}
		cfg := req.GenerationConfig
		if cfg.ThinkingLevel != "" {
			if err := relaycommon.SetJSONMember(doc, "generation_config", "thinking_level", cfg.ThinkingLevel); err != nil {
				return nil, err
			}
		}
		if cfg.Temperature != nil {
			if err := relaycommon.SetJSONMember(doc, "generation_config", "temperature", *cfg.Temperature); err != nil {
				return nil, err
			}
		}
		if cfg.TopP != nil {
			if err := relaycommon.SetJSONMember(doc, "generation_config", "top_p", *cfg.TopP); err != nil {
				return nil, err
			}
		}
	}
	return doc.Bytes(), nil
}

func resolveInteractionsFallbackPromptTokens(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiInteractionsRequest) int {
	if tokens := info.GetEstimatePromptTokens(); tokens > 0 {
		return tokens
	}
	if request == nil {
		return 0
	}
	meta := request.GetTokenCountMeta()
	if meta == nil || (meta.CombineText == "" && len(meta.Files) == 0) {
		return 0
	}
	counted, err := service.CountRequestToken(c, meta, info)
	if err != nil || counted <= 0 {
		return 0
	}
	return counted
}

func finalizeInteractionsUsage(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiInteractionsRequest, usage *dto.Usage, outputText string, receivedResponse bool) *dto.Usage {
	if usage == nil {
		if !receivedResponse && outputText == "" {
			return nil
		}
		fallbackPrompt := resolveInteractionsFallbackPromptTokens(c, info, request)
		if outputText == "" && fallbackPrompt <= 0 {
			return nil
		}
		return service.ResponseText2Usage(c, outputText, info.UpstreamModelName, fallbackPrompt)
	}

	upstreamTotal := usage.TotalTokens
	promptUpdated := false
	if usage.PromptTokens <= 0 {
		if fallbackPrompt := resolveInteractionsFallbackPromptTokens(c, info, request); fallbackPrompt > 0 {
			usage.PromptTokens = fallbackPrompt
			usage.InputTokens = fallbackPrompt
			promptUpdated = true
		}
	}
	cacheTotal := clampSumTokens(usage.PromptTokensDetails.CachedTokens, usage.PromptTokensDetails.CacheCreationTokensTotal())
	if usage.PromptTokens < usage.PromptTokensDetails.CachedTokens {
		usage.PromptTokens = usage.PromptTokensDetails.CachedTokens
		usage.InputTokens = usage.PromptTokens
		promptUpdated = true
	}
	hiddenOutput := 0
	if usage.PromptTokens > 0 {
		accountedInput := max(usage.PromptTokens, cacheTotal)
		if accounted := clampSumTokens(accountedInput, usage.CompletionTokens); upstreamTotal > accounted {
			hiddenOutput = upstreamTotal - accounted
			completion := clampSumTokens(usage.CompletionTokens, hiddenOutput)
			usage.CompletionTokens = completion
			usage.OutputTokens = completion
			if usage.CompletionTokenDetails.ReasoningTokens == 0 {
				usage.CompletionTokenDetails.ReasoningTokens = hiddenOutput
			}
		}
	}
	if usage.BillingUsage != nil && (promptUpdated || hiddenOutput > 0) {
		// Keep BillingUsage.GeminiUsageMetadata synchronized so settlement's
		// effectiveBillingUsage never discards fallback prompt or hidden tokens.
		cloned := dto.CloneBillingUsage(usage.BillingUsage)
		if cloned != nil && cloned.GeminiUsageMetadata != nil {
			meta := cloned.GeminiUsageMetadata
			if promptUpdated && meta.PromptTokenCount+meta.ToolUsePromptTokenCount < usage.PromptTokens {
				meta.PromptTokenCount = usage.PromptTokens - meta.ToolUsePromptTokenCount
			}
			if hiddenOutput > 0 {
				meta.ThoughtsTokenCount = clampSumTokens(meta.ThoughtsTokenCount, hiddenOutput)
			}
			meta.TotalTokenCount = max(meta.TotalTokenCount, clampSumTokens(usage.PromptTokens, usage.CompletionTokens))
			usage.BillingUsage = cloned
		}
	}
	if usage.CompletionTokens <= 0 && outputText != "" {
		estimated := service.ResponseText2Usage(c, outputText, info.UpstreamModelName, usage.PromptTokens)
		usage.CompletionTokens = estimated.CompletionTokens
		usage.OutputTokens = estimated.CompletionTokens
		if usage.BillingUsage != nil {
			usage.BillingUsage = dto.CloneBillingUsageWithEstimatedCompletion(usage.BillingUsage, usage.CompletionTokens)
		}
	}
	usage.TotalTokens = clampSumTokens(usage.PromptTokens, usage.CompletionTokens)
	return usage
}

func relayGeminiInteractionsNonStream(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiInteractionsRequest, httpResp *http.Response, onBeforeSettle func()) *types.NewAPIError {
	defer service.CloseResponseBodyGracefully(httpResp)

	responseBody, err := io.ReadAll(httpResp.Body)
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError, types.ErrOptionWithSkipRetry())
	}
	info.SetFirstResponseTime()
	info.ReceivedResponseCount++
	info.SendResponseCount++

	var usageAcc interactionsUsageAccumulator
	if len(responseBody) > 0 && ojson.ValidBytes(responseBody) {
		model, usageNode := findInteractionsModelAndUsageNode(responseBody, info.ResponseModel == nil, hasInteractionsUsageMarker(responseBody))
		if model != "" {
			info.ObserveResponseModel(model)
		}
		if usageNode.Exists() {
			usageAcc.observeNode(usageNode)
		}
	}
	usageAcc.commitBillableTools(info)
	usage := usageAcc.toUsage()

	var outputText string
	if usage == nil || usage.CompletionTokens <= 0 {
		outputText = extractInteractionsResponseText(responseBody)
	}
	usage = finalizeInteractionsUsage(c, info, request, usage, outputText, len(responseBody) > 0)

	if !c.Writer.Written() && httpResp.Header.Get("Content-Type") == "" {
		c.Writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
	service.IOCopyBytesGracefully(c, httpResp, responseBody)
	if onBeforeSettle != nil {
		onBeforeSettle()
	}
	service.PostTextConsumeQuota(c, info, usage, nil)
	return nil
}

func relayGeminiInteractionsStream(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiInteractionsRequest, httpResp *http.Response, onBeforeSettle func()) *types.NewAPIError {
	info.StreamStatus = relaycommon.NewStreamStatus()
	info.StreamStatus.RequireTerminal()
	common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, info.StreamStatus)

	ctx, cancel := context.WithCancel(context.Background())
	streamingTimeout := time.Duration(constant.StreamingTimeout) * time.Second
	if streamingTimeout <= 0 {
		streamingTimeout = 300 * time.Second
	}
	scanner := helper.NewStreamScanner(httpResp.Body)
	ticker := time.NewTicker(streamingTimeout)
	stopChan := make(chan struct{})

	generalSettings := operation_setting.GetGeneralSetting()
	pingEnabled := generalSettings.PingIntervalEnabled && !info.DisablePing
	var pingTicker *time.Ticker
	if pingEnabled {
		pingInterval := time.Duration(generalSettings.PingIntervalSeconds) * time.Second
		if pingInterval <= 0 {
			pingInterval = helper.DefaultPingInterval
		}
		pingTicker = time.NewTicker(pingInterval)
	}

	var (
		cleanupOnce sync.Once
		stopOnce    sync.Once
		wg          sync.WaitGroup
		writeMu     sync.Mutex
		inEvent     bool
		writeBudget helper.StreamWriteBudget
		usageAcc    interactionsUsageAccumulator
		outputText  strings.Builder
	)

	stop := func() {
		stopOnce.Do(func() {
			close(stopChan)
		})
	}
	cleanup := func() {
		cleanupOnce.Do(func() {
			cancel()
			stop()
			if httpResp.Body != nil {
				_ = httpResp.Body.Close()
			}
			ticker.Stop()
			if pingTicker != nil {
				pingTicker.Stop()
			}
			wg.Wait()
		})
	}
	defer cleanup()

	// DoApiRequest may already have committed SSE headers via StartStreamKeepAlive.
	if !c.Writer.Written() {
		copyInteractionsSSEHeaders(c, httpResp)
		helper.SetEventStreamHeaders(c)
		c.Writer.WriteHeader(httpResp.StatusCode)
	}

	if pingEnabled && pingTicker != nil {
		wg.Add(1)
		gopool.Go(func() {
			defer func() {
				if r := recover(); r != nil {
					logger.LogError(c, common.LogText("interactions ping goroutine panic: %v", r))
					info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonPanic, fmt.Errorf("ping panic: %v", r))
					stop()
				}
				wg.Done()
			}()
			pingTimeout := time.NewTimer(interactionsMaxPingDuration)
			defer pingTimeout.Stop()
			rc := http.NewResponseController(c.Writer)
			for {
				select {
				case <-pingTicker.C:
					writeMu.Lock()
					if inEvent {
						// Never inject a comment frame between event:/id:/data: lines.
						writeMu.Unlock()
						continue
					}
					_ = rc.SetWriteDeadline(writeBudget.Deadline(time.Now(), len(interactionsSSEPingBytes)))
					_, err := c.Writer.Write(interactionsSSEPingBytes)
					if err == nil {
						c.Writer.Flush()
					}
					writeMu.Unlock()
					if err != nil {
						info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonPingFail, err)
						stop()
						return
					}
				case <-ctx.Done():
					return
				case <-stopChan:
					return
				case <-c.Request.Context().Done():
					return
				case <-pingTimeout.C:
					return
				}
			}
		})
	}

	wg.Add(1)
	gopool.Go(func() {
		defer func() {
			if r := recover(); r != nil {
				logger.LogError(c, common.LogText("interactions stream scanner panic: %v", r))
				info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonPanic, fmt.Errorf("scanner panic: %v", r))
			}
			stop()
			wg.Done()
		}()

		rc := http.NewResponseController(c.Writer)
		var lastDeadlineSet time.Time
		var eventDataBuf bytes.Buffer
		var eventDataOverflow bool
		var eventHasData bool

		inspectEventPayload := func() {
			if !eventHasData {
				return
			}
			defer func() {
				eventDataBuf.Reset()
				eventDataOverflow = false
				eventHasData = false
			}()
			if eventDataOverflow {
				info.ReceivedResponseCount++
				info.SendResponseCount++
				return
			}
			dataPayload := bytes.TrimSpace(eventDataBuf.Bytes())
			if len(dataPayload) == 0 {
				return
			}
			if bytes.Equal(dataPayload, interactionsDonePayloadBytes) {
				info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonDone, nil)
				return
			}
			info.ReceivedResponseCount++
			info.SendResponseCount++

			hasModel := info.ResponseModel == nil && bytes.Contains(dataPayload, interactionsModelKeyMarker)
			hasEvent := bytes.Contains(dataPayload, interactionsEventTypeMarker)
			hasUsage := hasInteractionsUsageMarker(dataPayload)
			needFallbackText := outputText.Len() < interactionsMaxFallbackTextBytes &&
				!usageAcc.hasOutputTokens() &&
				(bytes.Contains(dataPayload, interactionsDeltaKeyMarker) ||
					bytes.Contains(dataPayload, interactionsStepKeyMarker) ||
					bytes.Contains(dataPayload, interactionsContentKeyMarker))

			if !hasModel && !hasEvent && !hasUsage && !needFallbackText {
				return
			}
			if !ojson.ValidBytes(dataPayload) {
				return
			}

			if hasModel || hasUsage {
				model, usageNode := findInteractionsModelAndUsageNode(dataPayload, hasModel, hasUsage)
				if model != "" {
					info.ObserveResponseModel(model)
				}
				if usageNode.Exists() {
					usageAcc.observeNode(usageNode)
				}
			}
			if hasEvent {
				observeInteractionsStreamEvent(info, dataPayload)
			}
			if needFallbackText {
				appendInteractionsStreamDeltaText(&outputText, dataPayload, interactionsMaxFallbackTextBytes)
			}
		}

		for scanner.Scan() {
			select {
			case <-stopChan:
				return
			case <-ctx.Done():
				return
			default:
			}

			ticker.Reset(streamingTimeout)
			raw := scanner.Bytes()
			if len(raw) > 0 {
				info.SetFirstResponseTime()
			}

			trimmedLine := bytes.TrimSuffix(raw, []byte{'\r'})
			dataPayload, isDataLine := bytes.CutPrefix(trimmedLine, interactionsDataPrefixBytes)
			writeLen := len(raw) + 1
			now := time.Now()

			writeMu.Lock()
			deadline := writeBudget.Deadline(now, writeLen)
			if lastDeadlineSet.IsZero() || writeLen >= interactionsDeadlineLargeWriteBytes || now.Sub(lastDeadlineSet) >= interactionsDeadlineRefreshInterval {
				_ = rc.SetWriteDeadline(deadline)
				lastDeadlineSet = now
			}
			var writeErr error
			if len(raw) > 0 {
				_, writeErr = c.Writer.Write(raw)
			}
			if writeErr == nil {
				_, writeErr = c.Writer.Write(interactionsNewlineBytes)
			}
			if writeErr == nil && (len(trimmedLine) == 0 || isDataLine) {
				c.Writer.Flush()
			}
			inEvent = len(trimmedLine) > 0
			writeMu.Unlock()
			if writeErr != nil {
				info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, writeErr)
				return
			}

			if len(trimmedLine) == 0 {
				inspectEventPayload()
				continue
			}
			if !isDataLine {
				continue
			}
			dataPayload, _ = bytes.CutPrefix(dataPayload, []byte{' '})
			if eventHasData && !eventDataOverflow {
				if eventDataBuf.Len()+1+len(dataPayload) <= interactionsMaxSSEEventInspectBytes {
					eventDataBuf.WriteByte('\n')
					eventDataBuf.Write(dataPayload)
				} else {
					eventDataOverflow = true
				}
			} else if !eventDataOverflow {
				if len(dataPayload) <= interactionsMaxSSEEventInspectBytes {
					eventDataBuf.Write(dataPayload)
				} else {
					eventDataOverflow = true
				}
			}
			eventHasData = true
		}

		inspectEventPayload()

		if ctx.Err() != nil {
			return
		}
		if err := scanner.Err(); err != nil && !errors.Is(err, io.EOF) {
			logger.LogError(c, common.LogText("interactions stream scanner error: %s", err.Error()))
			info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonScannerErr, err)
			return
		}
		info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonEOF, nil)
	})

	select {
	case <-ticker.C:
		info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonTimeout, nil)
	case <-stopChan:
	case <-c.Request.Context().Done():
		info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, c.Request.Context().Err())
	}

	// cleanup joins all stream goroutines, establishing happens-before for
	// usageAcc and outputText without per-chunk usage locking.
	cleanup()

	if info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeCompleted) &&
		info.StreamStatus.EndReason == relaycommon.StreamEndReasonClientGone &&
		errors.Is(info.StreamStatus.EndError, context.Canceled) && !info.StreamStatus.HasErrors() {
		info.StreamStatus.EndReason = relaycommon.StreamEndReasonDone
		info.StreamStatus.EndError = nil
	}
	if info.StreamStatus.IsNormalEnd() && !info.StreamStatus.HasErrors() {
		logger.LogInfo(c, common.LogText("stream ended: %s", info.StreamStatus.Summary()))
	} else {
		logger.LogError(c, common.LogText("stream ended: %s, received=%d", info.StreamStatus.Summary(), info.ReceivedResponseCount))
	}

	usageAcc.commitBillableTools(info)
	if onBeforeSettle != nil {
		onBeforeSettle()
	}
	usage := finalizeInteractionsUsage(c, info, request, usageAcc.toUsage(), outputText.String(), info.ReceivedResponseCount > 0)
	service.PostTextConsumeQuota(c, info, usage, nil)
	return nil
}

func copyInteractionsSSEHeaders(c *gin.Context, resp *http.Response) {
	if c == nil || c.Writer == nil || resp == nil {
		return
	}
	for k, values := range resp.Header {
		switch strings.ToLower(k) {
		case "content-type", "content-length", "transfer-encoding", "connection", "cache-control":
			continue
		}
		if !service.ShouldCopyUpstreamHeader(c, k, values) {
			continue
		}
		for _, v := range values {
			c.Writer.Header().Add(k, v)
		}
	}
}

func hasInteractionsUsageMarker(payload []byte) bool {
	return bytes.Contains(payload, interactionsUsageMarkerLower) || bytes.Contains(payload, interactionsUsageMarkerUpper)
}

// findInteractionsModelAndUsageNode locates the response model and usage object
// in a single top-level JSON pass so multi-megabyte responses are scanned once.
func findInteractionsModelAndUsageNode(payload []byte, wantModel, wantUsage bool) (string, ojson.Result) {
	root := ojson.ParseBytes(payload)
	if !root.IsObject() {
		return "", ojson.Result{}
	}
	var (
		topModel      string
		nestedModel   string
		usageDirect   ojson.Result
		totalUsage    ojson.Result
		usageMeta     ojson.Result
		metaNode      ojson.Result
		interactionNd ojson.Result
	)
	root.ForEach(func(key, val ojson.Result) bool {
		switch key.String() {
		case "model":
			if wantModel && topModel == "" && val.Type == ojson.String {
				topModel = strings.TrimSpace(val.String())
			}
		case "usage":
			if wantUsage && !usageDirect.Exists() && isNonEmptyJSONObject(val) {
				usageDirect = val
			}
		case "total_usage":
			if wantUsage && !totalUsage.Exists() && isNonEmptyJSONObject(val) {
				totalUsage = val
			}
		case "usageMetadata", "usage_metadata":
			if wantUsage && !usageMeta.Exists() && isNonEmptyJSONObject(val) {
				usageMeta = val
			}
		case "metadata":
			if wantUsage && !metaNode.Exists() && isNonEmptyJSONObject(val) {
				metaNode = val
			}
		case "interaction":
			if (wantModel || wantUsage) && !interactionNd.Exists() && val.IsObject() {
				interactionNd = val
			}
		}
		return true
	})

	var interactionUsage ojson.Result
	if interactionNd.Exists() {
		var iTotal, iMeta, iUsageMeta ojson.Result
		interactionNd.ForEach(func(key, val ojson.Result) bool {
			switch key.String() {
			case "model":
				if wantModel && nestedModel == "" && val.Type == ojson.String {
					nestedModel = strings.TrimSpace(val.String())
				}
			case "usage":
				if wantUsage && !interactionUsage.Exists() && isNonEmptyJSONObject(val) {
					interactionUsage = val
				}
			case "total_usage":
				if wantUsage && !iTotal.Exists() && isNonEmptyJSONObject(val) {
					iTotal = val
				}
			case "usageMetadata", "usage_metadata":
				if wantUsage && !iUsageMeta.Exists() && isNonEmptyJSONObject(val) {
					iUsageMeta = val
				}
			case "metadata":
				if wantUsage && !iMeta.Exists() && isNonEmptyJSONObject(val) {
					iMeta = val
				}
			}
			return true
		})
		if !interactionUsage.Exists() {
			if iTotal.Exists() {
				interactionUsage = iTotal
			} else if iUsageMeta.Exists() {
				interactionUsage = iUsageMeta
			} else if iMeta.Exists() {
				if mu := firstExistingJSONNode(iMeta, "total_usage", "usage"); isNonEmptyJSONObject(mu) {
					interactionUsage = mu
				}
			}
		}
	}

	model := nestedModel
	if model == "" {
		model = topModel
	}
	if !wantUsage {
		return model, ojson.Result{}
	}
	if usageDirect.Exists() {
		return model, usageDirect
	}
	if totalUsage.Exists() {
		return model, totalUsage
	}
	if metaNode.Exists() {
		if mu := firstExistingJSONNode(metaNode, "total_usage", "usage"); isNonEmptyJSONObject(mu) {
			return model, mu
		}
	}
	if usageMeta.Exists() {
		return model, usageMeta
	}
	return model, interactionUsage
}

func observeInteractionsStreamEvent(info *relaycommon.RelayInfo, payload []byte) {
	if info == nil || info.StreamStatus == nil {
		return
	}
	eventType := strings.ToLower(strings.TrimSpace(ojson.GetBytesNoCopy(payload, "event_type").String()))
	switch eventType {
	case "interaction.completed", "interaction.complete", "finish":
		status := strings.ToLower(strings.TrimSpace(ojson.GetBytesNoCopy(payload, "interaction.status").String()))
		if status == "" {
			status = strings.ToLower(strings.TrimSpace(ojson.GetBytesNoCopy(payload, "status").String()))
		}
		applyInteractionsStatus(info.StreamStatus, status, true, payload)
	case "interaction.status_update":
		status := strings.ToLower(strings.TrimSpace(ojson.GetBytesNoCopy(payload, "status").String()))
		applyInteractionsStatus(info.StreamStatus, status, false, payload)
	case "interaction.failed", "error", "failed":
		code := strings.TrimSpace(ojson.GetBytesNoCopy(payload, "error.code").String())
		errType := strings.TrimSpace(ojson.GetBytesNoCopy(payload, "error.type").String())
		info.StreamStatus.MarkFailed(code, errType, 0)
	case "interaction.incomplete":
		info.StreamStatus.MarkIncomplete("incomplete")
	case "interaction.cancelled", "interaction.canceled":
		info.StreamStatus.MarkCancelled()
	}
}

func applyInteractionsStatus(streamStatus *relaycommon.StreamStatus, status string, defaultCompleted bool, payload []byte) {
	switch status {
	case "completed", "requires_action", "requires_continuation":
		streamStatus.MarkCompleted()
	case "incomplete", "budget_exceeded":
		streamStatus.MarkIncomplete(status)
	case "cancelled", "canceled":
		streamStatus.MarkCancelled()
	case "failed":
		code := strings.TrimSpace(ojson.GetBytesNoCopy(payload, "error.code").String())
		errType := strings.TrimSpace(ojson.GetBytesNoCopy(payload, "error.type").String())
		streamStatus.MarkFailed(code, errType, 0)
	default:
		if defaultCompleted {
			streamStatus.MarkCompleted()
		}
	}
}

func writeBoundedText(b *strings.Builder, s string, limit int) {
	if s == "" || b.Len() >= limit {
		return
	}
	remaining := limit - b.Len()
	if len(s) > remaining {
		s = s[:remaining]
	}
	b.WriteString(s)
}

func appendInteractionsStreamDeltaText(b *strings.Builder, payload []byte, limit int) {
	if b.Len() >= limit {
		return
	}
	if delta := ojson.GetBytesNoCopy(payload, "delta"); delta.Exists() && delta.IsObject() {
		delta.ForEach(func(key, val ojson.Result) bool {
			switch key.String() {
			case "text", "thought", "arguments", "partial_json", "name":
				if val.Type == ojson.String {
					writeBoundedText(b, val.String(), limit)
				}
			case "content":
				// Official ThoughtSummaryDelta encodes delta.content as a Content object.
				appendInteractionsOutputTextBounded(b, val, limit)
			}
			return b.Len() < limit
		})
		return
	}
	if step := ojson.GetBytesNoCopy(payload, "step"); step.Exists() && step.IsObject() {
		appendInteractionsOutputTextBounded(b, step, limit)
		return
	}
	if content := ojson.GetBytesNoCopy(payload, "content"); content.Exists() {
		appendInteractionsOutputTextBounded(b, content, limit)
	}
}

func extractInteractionsResponseText(payload []byte) string {
	if len(payload) == 0 || !ojson.ValidBytes(payload) {
		return ""
	}
	root := ojson.ParseBytes(payload)
	var b strings.Builder
	for _, arrayPath := range []string{"outputs", "steps", "interaction.outputs", "interaction.steps"} {
		arr := root.Get(arrayPath)
		if !arr.Exists() || !arr.IsArray() {
			continue
		}
		arr.ForEach(func(_, item ojson.Result) bool {
			appendInteractionsOutputTextBounded(&b, item, interactionsMaxFallbackTextBytes)
			return b.Len() < interactionsMaxFallbackTextBytes
		})
	}
	return b.String()
}

func appendInteractionsOutputTextBounded(b *strings.Builder, node ojson.Result, limit int) {
	if !node.Exists() || b.Len() >= limit {
		return
	}
	switch node.Type {
	case ojson.String:
		writeBoundedText(b, node.String(), limit)
	case ojson.JSON:
		if node.IsArray() {
			node.ForEach(func(_, item ojson.Result) bool {
				appendInteractionsOutputTextBounded(b, item, limit)
				return b.Len() < limit
			})
			return
		}
		if node.IsObject() {
			node.ForEach(func(key, val ojson.Result) bool {
				switch key.String() {
				case "text", "thought", "summary", "content", "parts", "name", "arguments":
					appendInteractionsOutputTextBounded(b, val, limit)
				}
				return b.Len() < limit
			})
		}
	}
}

func isNonEmptyJSONObject(node ojson.Result) bool {
	if !node.Exists() || !node.IsObject() {
		return false
	}
	hasKey := false
	node.ForEach(func(_, _ ojson.Result) bool {
		hasKey = true
		return false
	})
	return hasKey
}

func firstExistingJSONNode(root ojson.Result, paths ...string) ojson.Result {
	for _, path := range paths {
		node := root.Get(path)
		if node.Exists() {
			return node
		}
	}
	return ojson.Result{}
}

func clampNonNegTokenInt(v int64) int {
	if v <= 0 {
		return 0
	}
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	return int(v)
}

func clampSumTokens(values ...int) int {
	var total int64
	for _, v := range values {
		if v > 0 {
			total += int64(v)
		}
	}
	return clampNonNegTokenInt(total)
}

// interactionsUsageAccumulator tracks underlying Interactions token counters
// monotonically across SSE frames so partial frames (for example input+cache
// early, thought mid-stream, output at completion) never clobber each other.
type interactionsUsageAccumulator struct {
	seen                  bool
	geminiMeta            *dto.GeminiUsageMetadata
	baseInput             int
	toolUse               int
	rawOutput             int
	thought               int
	total                 int
	cached                int
	cacheWrite            int
	outputIncludesThought bool
	inputText             int
	inputImage            int
	inputAudio            int
	outputText            int
	outputImage           int
	outputAudio           int
	cachedText            *int
	cachedImage           *int
	cachedAudio           *int
	googleSearchCount     int
	googleMapsCount       int
}

func (a *interactionsUsageAccumulator) hasOutputTokens() bool {
	if a.geminiMeta != nil && (a.geminiMeta.CandidatesTokenCount > 0 || a.geminiMeta.ThoughtsTokenCount > 0) {
		return true
	}
	return a.rawOutput > 0 || a.thought > 0
}

func mergeOptionalTokenPtr(dst, src *int) *int {
	if src == nil {
		return dst
	}
	if dst == nil {
		v := *src
		return &v
	}
	v := max(*dst, *src)
	return &v
}

func (a *interactionsUsageAccumulator) observeNode(node ojson.Result) {
	if !node.Exists() || !node.IsObject() {
		return
	}
	if node.Get("promptTokenCount").Exists() || node.Get("candidatesTokenCount").Exists() {
		var meta dto.GeminiUsageMetadata
		if err := common.Unmarshal([]byte(node.Raw), &meta); err != nil {
			return
		}
		meta.PromptTokenCount = clampNonNegTokenInt(int64(meta.PromptTokenCount))
		meta.ToolUsePromptTokenCount = clampNonNegTokenInt(int64(meta.ToolUsePromptTokenCount))
		meta.CandidatesTokenCount = clampNonNegTokenInt(int64(meta.CandidatesTokenCount))
		meta.ThoughtsTokenCount = clampNonNegTokenInt(int64(meta.ThoughtsTokenCount))
		meta.CachedContentTokenCount = clampNonNegTokenInt(int64(meta.CachedContentTokenCount))
		meta.TotalTokenCount = clampNonNegTokenInt(int64(meta.TotalTokenCount))
		if !dto.HasGeminiUsageMetadataTokens(&meta) {
			return
		}
		a.seen = true
		if a.geminiMeta == nil {
			a.geminiMeta = &meta
			return
		}
		a.geminiMeta.PromptTokenCount = max(a.geminiMeta.PromptTokenCount, meta.PromptTokenCount)
		a.geminiMeta.ToolUsePromptTokenCount = max(a.geminiMeta.ToolUsePromptTokenCount, meta.ToolUsePromptTokenCount)
		a.geminiMeta.CandidatesTokenCount = max(a.geminiMeta.CandidatesTokenCount, meta.CandidatesTokenCount)
		a.geminiMeta.ThoughtsTokenCount = max(a.geminiMeta.ThoughtsTokenCount, meta.ThoughtsTokenCount)
		a.geminiMeta.CachedContentTokenCount = max(a.geminiMeta.CachedContentTokenCount, meta.CachedContentTokenCount)
		a.geminiMeta.TotalTokenCount = max(a.geminiMeta.TotalTokenCount, meta.TotalTokenCount)
		if len(meta.PromptTokensDetails) > 0 {
			a.geminiMeta.PromptTokensDetails = meta.PromptTokensDetails
		}
		if len(meta.ToolUsePromptTokensDetails) > 0 {
			a.geminiMeta.ToolUsePromptTokensDetails = meta.ToolUsePromptTokensDetails
		}
		if len(meta.CandidatesTokensDetails) > 0 {
			a.geminiMeta.CandidatesTokensDetails = meta.CandidatesTokensDetails
		}
		return
	}

	baseInput := clampNonNegTokenInt(firstExistingJSONNode(node, "total_input_tokens", "input_tokens", "prompt_tokens").Int())
	toolUse := clampNonNegTokenInt(firstExistingJSONNode(node, "total_tool_use_tokens", "tool_use_tokens", "totalToolUseTokens", "toolUseTokens").Int())
	rawOutput := clampNonNegTokenInt(firstExistingJSONNode(node, "total_output_tokens", "output_tokens", "completion_tokens").Int())
	thought := clampNonNegTokenInt(firstExistingJSONNode(node, "total_thought_tokens", "reasoning_tokens", "thoughtsTokenCount").Int())
	total := clampNonNegTokenInt(firstExistingJSONNode(node, "total_tokens", "totalTokenCount").Int())
	cached := clampNonNegTokenInt(firstExistingJSONNode(node, "total_cached_tokens", "cache_read_tokens", "cached_tokens", "cacheReadTokens", "cachedContentTokenCount").Int())
	cacheWrite := clampNonNegTokenInt(firstExistingJSONNode(node, "cache_write_tokens", "cache_creation_tokens", "cacheWriteTokens", "cacheCreationTokens").Int())

	if baseInput == 0 && toolUse == 0 && rawOutput == 0 && thought == 0 && total == 0 && cached == 0 && cacheWrite == 0 {
		return
	}

	a.seen = true
	a.baseInput = max(a.baseInput, baseInput)
	a.toolUse = max(a.toolUse, toolUse)
	a.rawOutput = max(a.rawOutput, rawOutput)
	a.thought = max(a.thought, thought)
	a.total = max(a.total, total)
	a.cached = max(a.cached, cached)
	a.cacheWrite = max(a.cacheWrite, cacheWrite)

	// Detect OpenAI-style semantics where output_tokens already includes reasoning_tokens:
	// total_tokens == input + output while reasoning_tokens > 0.
	framePrompt := clampSumTokens(baseInput, toolUse)
	if framePrompt == 0 {
		framePrompt = max(clampSumTokens(a.baseInput, a.toolUse), a.cached)
	}
	if thought > 0 && rawOutput >= thought && total > 0 && clampSumTokens(framePrompt, rawOutput) == total {
		a.outputIncludesThought = true
	} else if thought > 0 && total > 0 && clampSumTokens(framePrompt, rawOutput, thought) == total {
		a.outputIncludesThought = false
	}

	var inText, inImage, inAudio int
	collectInputModality := func(modality string, count int) {
		switch modality {
		case "TEXT":
			inText = clampSumTokens(inText, count)
		case "IMAGE":
			inImage = clampSumTokens(inImage, count)
		case "AUDIO":
			inAudio = clampSumTokens(inAudio, count)
		}
	}
	applyInteractionsModalityTokens(firstExistingJSONNode(node, "input_tokens_by_modality", "inputTokensByModality"), collectInputModality)
	applyInteractionsModalityTokens(firstExistingJSONNode(node, "tool_use_tokens_by_modality", "toolUseTokensByModality"), collectInputModality)
	a.inputText = max(a.inputText, inText)
	a.inputImage = max(a.inputImage, inImage)
	a.inputAudio = max(a.inputAudio, inAudio)

	if groundingArr := firstExistingJSONNode(node, "grounding_tool_count", "groundingToolCount"); groundingArr.Exists() && groundingArr.IsArray() {
		var searchCount, mapsCount int
		groundingArr.ForEach(func(_, entry ojson.Result) bool {
			toolType := strings.ToLower(strings.TrimSpace(entry.Get("type").String()))
			cnt := clampNonNegTokenInt(entry.Get("count").Int())
			switch toolType {
			case "google_search":
				searchCount = clampSumTokens(searchCount, cnt)
			case "google_maps":
				mapsCount = clampSumTokens(mapsCount, cnt)
			}
			return true
		})
		a.googleSearchCount = max(a.googleSearchCount, searchCount)
		a.googleMapsCount = max(a.googleMapsCount, mapsCount)
	}

	var outText, outImage, outAudio int
	applyInteractionsModalityTokens(
		firstExistingJSONNode(node, "output_tokens_by_modality", "outputTokensByModality"),
		func(modality string, count int) {
			switch modality {
			case "TEXT":
				outText = clampSumTokens(outText, count)
			case "IMAGE":
				outImage = clampSumTokens(outImage, count)
			case "AUDIO":
				outAudio = clampSumTokens(outAudio, count)
			}
		},
	)
	a.outputText = max(a.outputText, outText)
	a.outputImage = max(a.outputImage, outImage)
	a.outputAudio = max(a.outputAudio, outAudio)

	if cacheMod := firstExistingJSONNode(node, "cached_tokens_by_modality", "cachedTokensByModality"); cacheMod.Exists() && cacheMod.IsArray() {
		var cText, cImg, cAudio int
		var hasText, hasImg, hasAudio bool
		applyInteractionsModalityTokens(cacheMod, func(modality string, count int) {
			switch modality {
			case "TEXT":
				cText = clampSumTokens(cText, count)
				hasText = true
			case "IMAGE":
				cImg = clampSumTokens(cImg, count)
				hasImg = true
			case "AUDIO":
				cAudio = clampSumTokens(cAudio, count)
				hasAudio = true
			}
		})
		if hasText {
			a.cachedText = mergeOptionalTokenPtr(a.cachedText, &cText)
		}
		if hasImg {
			a.cachedImage = mergeOptionalTokenPtr(a.cachedImage, &cImg)
		}
		if hasAudio {
			a.cachedAudio = mergeOptionalTokenPtr(a.cachedAudio, &cAudio)
		}
	}
}

func (a *interactionsUsageAccumulator) toUsage() *dto.Usage {
	if !a.seen {
		return nil
	}
	if a.geminiMeta != nil {
		return relayconvert.UsageFromGeminiMetadata(a.geminiMeta, 0)
	}

	rawPrompt := clampSumTokens(a.baseInput, a.toolUse)
	cacheTotal := clampSumTokens(a.cached, a.cacheWrite)

	completionTokens := a.rawOutput
	reasoningTokens := a.thought
	if a.thought > 0 && !a.outputIncludesThought {
		completionTokens = clampSumTokens(a.rawOutput, a.thought)
	}

	promptTokens := rawPrompt
	if rawPrompt == 0 && cacheTotal > 0 {
		promptTokens = cacheTotal
	} else if rawPrompt < cacheTotal {
		// Upstream reported uncached input separately from cache read/write
		// (Anthropic-derived usage) when total_tokens covers rawPrompt + cacheTotal + output;
		// otherwise it is OpenAI prefix-overlap cache-write accounting.
		if a.total >= clampSumTokens(rawPrompt, cacheTotal, completionTokens) {
			promptTokens = clampSumTokens(rawPrompt, cacheTotal)
		} else if promptTokens < a.cached {
			promptTokens = a.cached
		}
	}

	// Official Interactions Usage defines total_tokens as
	// "prompt + responses + other internal tokens" and can omit
	// total_thought_tokens while including those thought tokens in total_tokens
	// (e.g. total_input_tokens=8, total_output_tokens=12, total_tokens=197).
	// Only attribute the excess here when promptTokens > 0; if upstream
	// omitted input tokens (promptTokens == 0), finalizeInteractionsUsage
	// first restores fallbackPrompt before attributing any remaining excess.
	if promptTokens > 0 {
		accountedInput := max(promptTokens, cacheTotal)
		if accounted := clampSumTokens(accountedInput, completionTokens); a.total > accounted {
			hiddenOutput := a.total - accounted
			completionTokens = clampSumTokens(completionTokens, hiddenOutput)
			if reasoningTokens == 0 {
				reasoningTokens = hiddenOutput
			}
		}
	}
	totalTokens := max(a.total, clampSumTokens(promptTokens, completionTokens))

	usage := &dto.Usage{
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		TotalTokens:      totalTokens,
		InputTokens:      promptTokens,
		OutputTokens:     completionTokens,
		UsageSource:      "gemini_interactions",
		UsageSemantic:    dto.BillingUsageSemanticOpenAI,
	}
	usage.PromptTokensDetails.CachedTokens = a.cached
	usage.PromptTokensDetails.CacheWriteTokens = a.cacheWrite
	usage.PromptTokensDetails.TextTokens = a.inputText
	usage.PromptTokensDetails.ImageTokens = a.inputImage
	usage.PromptTokensDetails.AudioTokens = a.inputAudio
	usage.CompletionTokenDetails.ReasoningTokens = reasoningTokens
	usage.CompletionTokenDetails.TextTokens = a.outputText
	usage.CompletionTokenDetails.ImageTokens = a.outputImage
	usage.CompletionTokenDetails.AudioTokens = a.outputAudio
	if a.cachedText != nil || a.cachedImage != nil || a.cachedAudio != nil {
		usage.PromptTokensDetails.CachedTokensDetails = &dto.CachedTokenDetails{
			TextTokens:  a.cachedText,
			ImageTokens: a.cachedImage,
			AudioTokens: a.cachedAudio,
		}
	}
	return usage
}

func (a *interactionsUsageAccumulator) commitBillableTools(info *relaycommon.RelayInfo) {
	if info == nil {
		return
	}
	if a.googleSearchCount > 0 {
		info.SetBillableToolCount(dto.BuildInToolGoogleSearch, a.googleSearchCount)
		info.SetBillableToolCount(relaycommon.GoogleSearchGroundedPromptTool, 1)
	}
	if a.googleMapsCount > 0 {
		info.SetBillableToolCount("google_maps", a.googleMapsCount)
	}
}

// parseInteractionsUsage extracts token usage from a Gemini Interactions JSON
// response or SSE event payload. Returns nil when no non-zero usage is present.
func parseInteractionsUsage(payload []byte) *dto.Usage {
	if len(payload) == 0 || !hasInteractionsUsageMarker(payload) || !ojson.ValidBytes(payload) {
		return nil
	}
	_, usageNode := findInteractionsModelAndUsageNode(payload, false, true)
	if !usageNode.Exists() {
		return nil
	}
	var acc interactionsUsageAccumulator
	acc.observeNode(usageNode)
	return acc.toUsage()
}

func applyInteractionsModalityTokens(arr ojson.Result, fn func(modality string, count int)) {
	if !arr.Exists() || !arr.IsArray() {
		return
	}
	arr.ForEach(func(_, entry ojson.Result) bool {
		modality := strings.ToUpper(strings.TrimSpace(entry.Get("modality").String()))
		if modality == "" {
			return true
		}
		cntNode := firstExistingJSONNode(entry, "tokens", "tokenCount", "token_count")
		if cntNode.Type == ojson.Number {
			fn(modality, clampNonNegTokenInt(cntNode.Int()))
		}
		return true
	})
}
