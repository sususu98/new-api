package requestplugin

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// SyntheticResponse is a short-circuit reply produced by an ingress request
// plugin (action: "respond") and rendered directly by the gateway without
// selecting or calling any upstream channel.
type SyntheticResponse struct {
	Instance  string `json:"instance"`
	RuleID    string `json:"rule_id,omitempty"`
	Text      string `json:"text"`
	Reasoning string `json:"reasoning,omitempty"`
	Status    int    `json:"status"`
}

// CanWriteSyntheticResponse reports whether format and path accept a synthetic
// chat/generation reply. Uses a strict allowlist so legacy /v1/completions,
// embeddings, count_tokens, moderations, tasks, and non-generation endpoints
// are never served a mismatched chat response shape.
func CanWriteSyntheticResponse(format types.RelayFormat, path string) bool {
	lowerPath := strings.ToLower(strings.TrimRight(path, "/"))
	switch format {
	case types.RelayFormatOpenAI:
		return strings.HasSuffix(lowerPath, "/chat/completions")
	case types.RelayFormatOpenAIResponses:
		return strings.HasSuffix(lowerPath, "/responses")
	case types.RelayFormatClaude:
		return strings.HasSuffix(lowerPath, "/messages")
	case types.RelayFormatGemini:
		if strings.Contains(lowerPath, "embed") ||
			strings.Contains(lowerPath, "counttokens") ||
			strings.Contains(lowerPath, "predictlongrunning") {
			return false
		}
		return strings.HasSuffix(lowerPath, ":generatecontent") || strings.HasSuffix(lowerPath, ":streamgeneratecontent")
	default:
		return false
	}
}

// SyntheticFormatForRequest infers the generation RelayFormat for routes that
// support pre-distribution ingress short-circuiting.
func SyntheticFormatForRequest(method, path string) (types.RelayFormat, bool) {
	if method != http.MethodPost {
		return "", false
	}
	lowerPath := strings.ToLower(strings.TrimRight(path, "/"))
	// Exclude /pg/* playground routes because controller.Playground performs
	// access-token rejection and user/temp-token setup AFTER middleware.Distribute.
	if strings.HasPrefix(lowerPath, "/pg/") {
		return "", false
	}
	switch {
	case lowerPath == "/v1/chat/completions":
		return types.RelayFormatOpenAI, true
	case lowerPath == "/v1/responses":
		return types.RelayFormatOpenAIResponses, true
	case lowerPath == "/v1/messages":
		return types.RelayFormatClaude, true
	case (strings.HasPrefix(lowerPath, "/v1beta/models/") || strings.HasPrefix(lowerPath, "/v1/models/")) &&
		CanWriteSyntheticResponse(types.RelayFormatGemini, lowerPath):
		return types.RelayFormatGemini, true
	default:
		return "", false
	}
}

// PreDistributeIngress runs primary request-plugin ingress after auth & token
// model permission checks, BEFORE channel selection in middleware.Distribute().
// When a plugin rejects or returns a synthetic response (action: "respond"),
// it writes the response, records audit/report hooks, aborts the gin chain, and
// returns true so no channel is selected or recorded in affinity.
// When ingress continues normally, its Plan and results are cached on c so
// controller.Relay's subsequent requestplugin.Ingress call reuses them without
// re-running already-executed instances.
func PreDistributeIngress(c *gin.Context, model string) bool {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return false
	}
	format, ok := SyntheticFormatForRequest(c.Request.Method, c.Request.URL.Path)
	if !ok {
		return false
	}
	plan := NewPlan()
	if plan == nil {
		return false
	}
	if model != "" && common.GetContextKeyString(c, constant.ContextKeyOriginalModel) == "" {
		common.SetContextKey(c, constant.ContextKeyOriginalModel, model)
	}
	_, steps, record, apiErr := plan.ingress(c, format, model)
	plan.ingressDone = true
	plan.ingressFormat = format
	plan.ingressGroup = requestGroup(c)
	plan.ingressSteps = steps
	plan.ingressRecord = record
	plan.ingressErr = apiErr

	if apiErr != nil {
		ingressInfo := &relaycommon.RelayInfo{}
		ingressInfo.SetRequestPluginIngress(steps, record)
		service.RecordRelayErrorLog(c, 0, apiErr, ingressInfo)
		writePreDistributeError(c, format, apiErr)
		Report(c, format, nil, record, apiErr)
		c.Abort()
		return true
	}
	if plan.responded != nil && WriteSyntheticResponse(c, format) {
		Report(c, format, nil, record, nil)
		c.Abort()
		return true
	}
	return false
}

func writePreDistributeError(c *gin.Context, format types.RelayFormat, apiErr *types.NewAPIError) {
	requestId := c.GetString(common.RequestIdKey)
	service.RecordRequestPolicyTermination(c, apiErr)
	logger.LogError(c, common.LogText("relay error: %s", common.LocalLogPreview(apiErr.Error())))
	apiErr.SetMessage(common.MessageWithRequestId(apiErr.Error(), requestId))
	upstreamURLs := common.UpstreamAddresses(c)
	c.Header("Content-Type", "application/json; charset=utf-8")
	switch format {
	case types.RelayFormatClaude:
		c.JSON(apiErr.StatusCode, gin.H{
			"type":  "error",
			"error": apiErr.ToClaudeError(upstreamURLs...),
		})
	default:
		c.JSON(apiErr.StatusCode, gin.H{
			"error": apiErr.ToOpenAIError(upstreamURLs...),
		})
	}
}

// WriteSyntheticResponse checks whether ingress short-circuited the request
// with action "respond". When it did (and the request's format/path supports
// synthetic generation replies), it writes the protocol-compliant JSON or SSE
// response directly to c.Writer and returns true.
func WriteSyntheticResponse(c *gin.Context, format types.RelayFormat) bool {
	plan := planOf(c)
	if plan == nil || plan.responded == nil {
		return false
	}
	path := ""
	if c.Request != nil && c.Request.URL != nil {
		path = c.Request.URL.Path
	}
	if !CanWriteSyntheticResponse(format, path) {
		return false
	}

	resp := plan.responded
	model := plan.respondedModel
	if model == "" {
		model = common.GetContextKeyString(c, constant.ContextKeyOriginalModel)
	}
	if model == "" {
		model = "synthetic"
	}
	status := resp.Status
	if status < 200 || status > 299 {
		status = http.StatusOK
	}

	rawBody := plan.respondedBody
	isStream := detectSyntheticStream(format, path, rawBody)
	includeUsage := gjson.GetBytes(rawBody, "stream_options.include_usage").Bool()

	promptTokens := estimateSyntheticTokens(len(rawBody))
	reasoningTokens := estimateSyntheticTokens(len(resp.Reasoning))
	textTokens := estimateSyntheticTokens(len(resp.Text))
	completionTokens := textTokens + reasoningTokens
	if completionTokens < 1 {
		completionTokens = 1
	}

	reqID := strings.TrimSpace(c.GetString(common.RequestIdKey))
	if reqID == "" {
		reqID = fmt.Sprintf("%d", time.Now().UnixNano())
	}

	switch format {
	case types.RelayFormatGemini:
		writeSyntheticGemini(c, status, model, resp, isStream, promptTokens, textTokens, reasoningTokens)
	case types.RelayFormatClaude:
		writeSyntheticClaude(c, status, reqID, model, resp, isStream, promptTokens, completionTokens)
	case types.RelayFormatOpenAIResponses:
		writeSyntheticResponses(c, status, reqID, model, resp, isStream, promptTokens, completionTokens, reasoningTokens)
	case types.RelayFormatOpenAI:
		writeSyntheticOpenAI(c, status, reqID, model, resp, isStream, includeUsage, promptTokens, completionTokens, reasoningTokens)
	default:
		return false
	}

	logger.LogInfo(c, common.LogText("request plugin synthetic response: instance=%s rule=%s format=%s model=%s stream=%t", resp.Instance, resp.RuleID, string(format), model, isStream))
	return true
}

func detectSyntheticStream(format types.RelayFormat, path string, rawBody []byte) bool {
	if format == types.RelayFormatGemini {
		return strings.Contains(strings.ToLower(path), "streamgeneratecontent")
	}
	return gjson.GetBytes(rawBody, "stream").Bool()
}

func estimateSyntheticTokens(byteLen int) int {
	if byteLen <= 0 {
		return 0
	}
	n := (byteLen + 3) / 4
	if n < 1 {
		return 1
	}
	return n
}

func writeJSONBytes(c *gin.Context, status int, payload any) {
	encoded, err := common.Marshal(payload)
	if err != nil {
		return
	}
	c.Data(status, "application/json; charset=utf-8", encoded)
}

func setSSEHeaders(c *gin.Context, status int) {
	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(status)
}

func writeSSEData(c *gin.Context, event string, payload any) {
	encoded, err := common.Marshal(payload)
	if err != nil {
		return
	}
	if event != "" {
		_, _ = c.Writer.WriteString("event: " + event + "\n")
	}
	_, _ = c.Writer.WriteString("data: ")
	_, _ = c.Writer.Write(encoded)
	_, _ = c.Writer.WriteString("\n\n")
	c.Writer.Flush()
}

func writeSyntheticGemini(c *gin.Context, status int, model string, resp *SyntheticResponse, isStream bool, promptTokens, textTokens, reasoningTokens int) {
	usage := gin.H{
		"promptTokenCount":     promptTokens,
		"candidatesTokenCount": textTokens,
		"totalTokenCount":      promptTokens + textTokens + reasoningTokens,
	}
	if reasoningTokens > 0 {
		usage["thoughtsTokenCount"] = reasoningTokens
	}

	parts := make([]gin.H, 0, 2)
	if resp.Reasoning != "" {
		parts = append(parts, gin.H{"text": resp.Reasoning, "thought": true})
	}
	parts = append(parts, gin.H{"text": resp.Text})

	finalChunk := gin.H{
		"candidates": []gin.H{
			{
				"content": gin.H{
					"role":  "model",
					"parts": parts,
				},
				"finishReason": "STOP",
				"index":        0,
			},
		},
		"usageMetadata": usage,
		"modelVersion":  model,
	}

	if !isStream {
		writeJSONBytes(c, status, finalChunk)
		return
	}

	// Gemini streamGenerateContent defaults to JSON array unless alt=sse is requested.
	if !strings.EqualFold(c.Query("alt"), "sse") {
		writeJSONBytes(c, status, []gin.H{finalChunk})
		return
	}

	setSSEHeaders(c, status)
	if resp.Reasoning != "" {
		writeSSEData(c, "", gin.H{
			"candidates": []gin.H{
				{
					"content": gin.H{
						"role":  "model",
						"parts": []gin.H{{"text": resp.Reasoning, "thought": true}},
					},
					"index": 0,
				},
			},
			"modelVersion": model,
		})
	}
	writeSSEData(c, "", gin.H{
		"candidates": []gin.H{
			{
				"content": gin.H{
					"role":  "model",
					"parts": []gin.H{{"text": resp.Text}},
				},
				"finishReason": "STOP",
				"index":        0,
			},
		},
		"usageMetadata": usage,
		"modelVersion":  model,
	})
}

func writeSyntheticOpenAI(c *gin.Context, status int, reqID, model string, resp *SyntheticResponse, isStream, includeUsage bool, promptTokens, completionTokens, reasoningTokens int) {
	now := time.Now().Unix()
	cmplID := "chatcmpl-" + reqID
	usage := gin.H{
		"prompt_tokens":     promptTokens,
		"completion_tokens": completionTokens,
		"total_tokens":      promptTokens + completionTokens,
	}
	if reasoningTokens > 0 {
		usage["completion_tokens_details"] = gin.H{"reasoning_tokens": reasoningTokens}
	}

	if !isStream {
		msg := gin.H{
			"role":    "assistant",
			"content": resp.Text,
		}
		if resp.Reasoning != "" {
			msg["reasoning_content"] = resp.Reasoning
		}
		writeJSONBytes(c, status, gin.H{
			"id":      cmplID,
			"object":  "chat.completion",
			"created": now,
			"model":   model,
			"choices": []gin.H{
				{
					"index":         0,
					"message":       msg,
					"finish_reason": "stop",
				},
			},
			"usage": usage,
		})
		return
	}

	setSSEHeaders(c, status)
	if resp.Reasoning != "" {
		writeSSEData(c, "", gin.H{
			"id":      cmplID,
			"object":  "chat.completion.chunk",
			"created": now,
			"model":   model,
			"choices": []gin.H{
				{
					"index":         0,
					"delta":         gin.H{"role": "assistant", "reasoning_content": resp.Reasoning},
					"finish_reason": nil,
				},
			},
		})
		writeSSEData(c, "", gin.H{
			"id":      cmplID,
			"object":  "chat.completion.chunk",
			"created": now,
			"model":   model,
			"choices": []gin.H{
				{
					"index":         0,
					"delta":         gin.H{"content": resp.Text},
					"finish_reason": nil,
				},
			},
		})
	} else {
		writeSSEData(c, "", gin.H{
			"id":      cmplID,
			"object":  "chat.completion.chunk",
			"created": now,
			"model":   model,
			"choices": []gin.H{
				{
					"index":         0,
					"delta":         gin.H{"role": "assistant", "content": resp.Text},
					"finish_reason": nil,
				},
			},
		})
	}
	writeSSEData(c, "", gin.H{
		"id":      cmplID,
		"object":  "chat.completion.chunk",
		"created": now,
		"model":   model,
		"choices": []gin.H{
			{
				"index":         0,
				"delta":         gin.H{},
				"finish_reason": "stop",
			},
		},
	})
	if includeUsage {
		writeSSEData(c, "", gin.H{
			"id":      cmplID,
			"object":  "chat.completion.chunk",
			"created": now,
			"model":   model,
			"choices": []gin.H{},
			"usage":   usage,
		})
	}
	_, _ = c.Writer.WriteString("data: [DONE]\n\n")
	c.Writer.Flush()
}

func writeSyntheticResponses(c *gin.Context, status int, reqID, model string, resp *SyntheticResponse, isStream bool, promptTokens, completionTokens, reasoningTokens int) {
	now := time.Now().Unix()
	respID := "resp_" + reqID
	msgID := "msg_" + reqID
	usage := gin.H{
		"input_tokens":  promptTokens,
		"output_tokens": completionTokens,
		"total_tokens":  promptTokens + completionTokens,
	}
	if reasoningTokens > 0 {
		usage["output_tokens_details"] = gin.H{"reasoning_tokens": reasoningTokens}
	}

	output := make([]gin.H, 0, 2)
	msgOutputIndex := 0
	if resp.Reasoning != "" {
		output = append(output, gin.H{
			"id":      "rs_" + reqID,
			"type":    "reasoning",
			"status":  "completed",
			"summary": []gin.H{{"type": "summary_text", "text": resp.Reasoning}},
		})
		msgOutputIndex = 1
	}
	msgItem := gin.H{
		"id":     msgID,
		"type":   "message",
		"status": "completed",
		"role":   "assistant",
		"content": []gin.H{
			{
				"type":        "output_text",
				"text":        resp.Text,
				"annotations": []any{},
			},
		},
	}
	output = append(output, msgItem)

	completed := gin.H{
		"id":          respID,
		"object":      "response",
		"created_at":  now,
		"status":      "completed",
		"model":       model,
		"output":      output,
		"output_text": resp.Text,
		"usage":       usage,
	}

	if !isStream {
		writeJSONBytes(c, status, completed)
		return
	}

	setSSEHeaders(c, status)
	seq := 0
	nextSeq := func() int {
		cur := seq
		seq++
		return cur
	}

	writeSSEData(c, "response.created", gin.H{
		"type":            "response.created",
		"sequence_number": nextSeq(),
		"response": gin.H{
			"id":         respID,
			"object":     "response",
			"created_at": now,
			"status":     "in_progress",
			"model":      model,
			"output":     []any{},
		},
	})
	if resp.Reasoning != "" {
		rsItem := output[0]
		writeSSEData(c, "response.output_item.added", gin.H{
			"type":            "response.output_item.added",
			"sequence_number": nextSeq(),
			"output_index":    0,
			"item":            rsItem,
		})
		writeSSEData(c, "response.output_item.done", gin.H{
			"type":            "response.output_item.done",
			"sequence_number": nextSeq(),
			"output_index":    0,
			"item":            rsItem,
		})
	}
	writeSSEData(c, "response.output_item.added", gin.H{
		"type":            "response.output_item.added",
		"sequence_number": nextSeq(),
		"output_index":    msgOutputIndex,
		"item": gin.H{
			"id":      msgID,
			"type":    "message",
			"status":  "in_progress",
			"role":    "assistant",
			"content": []any{},
		},
	})
	writeSSEData(c, "response.content_part.added", gin.H{
		"type":            "response.content_part.added",
		"sequence_number": nextSeq(),
		"item_id":         msgID,
		"output_index":    msgOutputIndex,
		"content_index":   0,
		"part":            gin.H{"type": "output_text", "text": "", "annotations": []any{}},
	})
	writeSSEData(c, "response.output_text.delta", gin.H{
		"type":            "response.output_text.delta",
		"sequence_number": nextSeq(),
		"item_id":         msgID,
		"output_index":    msgOutputIndex,
		"content_index":   0,
		"delta":           resp.Text,
	})
	writeSSEData(c, "response.output_text.done", gin.H{
		"type":            "response.output_text.done",
		"sequence_number": nextSeq(),
		"item_id":         msgID,
		"output_index":    msgOutputIndex,
		"content_index":   0,
		"text":            resp.Text,
	})
	writeSSEData(c, "response.content_part.done", gin.H{
		"type":            "response.content_part.done",
		"sequence_number": nextSeq(),
		"item_id":         msgID,
		"output_index":    msgOutputIndex,
		"content_index":   0,
		"part":            gin.H{"type": "output_text", "text": resp.Text, "annotations": []any{}},
	})
	writeSSEData(c, "response.output_item.done", gin.H{
		"type":            "response.output_item.done",
		"sequence_number": nextSeq(),
		"output_index":    msgOutputIndex,
		"item":            msgItem,
	})
	writeSSEData(c, "response.completed", gin.H{
		"type":            "response.completed",
		"sequence_number": nextSeq(),
		"response":        completed,
	})
}

func writeSyntheticClaude(c *gin.Context, status int, reqID, model string, resp *SyntheticResponse, isStream bool, promptTokens, completionTokens int) {
	msgID := "msg_" + reqID
	content := make([]gin.H, 0, 2)
	if resp.Reasoning != "" {
		content = append(content, gin.H{"type": "thinking", "thinking": resp.Reasoning})
	}
	content = append(content, gin.H{"type": "text", "text": resp.Text})

	if !isStream {
		writeJSONBytes(c, status, gin.H{
			"id":            msgID,
			"type":          "message",
			"role":          "assistant",
			"model":         model,
			"content":       content,
			"stop_reason":   "end_turn",
			"stop_sequence": nil,
			"usage": gin.H{
				"input_tokens":  promptTokens,
				"output_tokens": completionTokens,
			},
		})
		return
	}

	setSSEHeaders(c, status)
	writeSSEData(c, "message_start", gin.H{
		"type": "message_start",
		"message": gin.H{
			"id":            msgID,
			"type":          "message",
			"role":          "assistant",
			"model":         model,
			"content":       []any{},
			"stop_reason":   nil,
			"stop_sequence": nil,
			"usage": gin.H{
				"input_tokens":  promptTokens,
				"output_tokens": 0,
			},
		},
	})

	blockIdx := 0
	if resp.Reasoning != "" {
		writeSSEData(c, "content_block_start", gin.H{
			"type":          "content_block_start",
			"index":         blockIdx,
			"content_block": gin.H{"type": "thinking", "thinking": ""},
		})
		writeSSEData(c, "content_block_delta", gin.H{
			"type":  "content_block_delta",
			"index": blockIdx,
			"delta": gin.H{"type": "thinking_delta", "thinking": resp.Reasoning},
		})
		writeSSEData(c, "content_block_stop", gin.H{
			"type":  "content_block_stop",
			"index": blockIdx,
		})
		blockIdx++
	}

	writeSSEData(c, "content_block_start", gin.H{
		"type":          "content_block_start",
		"index":         blockIdx,
		"content_block": gin.H{"type": "text", "text": ""},
	})
	writeSSEData(c, "content_block_delta", gin.H{
		"type":  "content_block_delta",
		"index": blockIdx,
		"delta": gin.H{"type": "text_delta", "text": resp.Text},
	})
	writeSSEData(c, "content_block_stop", gin.H{
		"type":  "content_block_stop",
		"index": blockIdx,
	})
	writeSSEData(c, "message_delta", gin.H{
		"type":  "message_delta",
		"delta": gin.H{"stop_reason": "end_turn", "stop_sequence": nil},
		"usage": gin.H{"output_tokens": completionTokens},
	})
	writeSSEData(c, "message_stop", gin.H{"type": "message_stop"})
}
