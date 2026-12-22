package newapi

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/claude"
	"github.com/QuantumNous/new-api/relay/channel/gemini"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
)

type Adaptor struct {
	openaiAdaptor openai.Adaptor
	claudeAdaptor claude.Adaptor
	geminiAdaptor gemini.Adaptor
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
	a.openaiAdaptor.Init(info)
	a.claudeAdaptor.Init(info)
	a.geminiAdaptor.Init(info)
}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	baseURL := strings.TrimRight(info.ChannelBaseUrl, "/")
	if info.RelayMode == relayconstant.RelayModeAlphaSearch {
		return relaycommon.GetFullRequestURL(baseURL, "/v1/alpha/search", info.ChannelType), nil
	}
	if info.RelayMode == relayconstant.RelayModeGeminiInteractions {
		return relaycommon.GetFullRequestURL(baseURL, relaycommon.StripSensitiveQueryParams(info.RequestURLPath), info.ChannelType), nil
	}
	requestURLPath := rewriteModelInRequestURLPath(info.RequestURLPath, info.UpstreamModelName)
	return relaycommon.GetFullRequestURL(baseURL, requestURLPath, info.ChannelType), nil
}

func rewriteModelInRequestURLPath(requestURLPath, upstreamModelName string) string {
	sanitizedPath := relaycommon.StripSensitiveQueryParams(requestURLPath)
	pathOnly, rawQuery, hasQuery := strings.Cut(sanitizedPath, "?")

	rewrittenPath := pathOnly
	trimmedModel := strings.TrimSpace(upstreamModelName)
	if trimmedModel != "" {
		decodedPath := pathOnly
		if parsedURL, err := url.Parse(sanitizedPath); err == nil && parsedURL.Path != "" {
			decodedPath = parsedURL.Path
		}
		switch {
		case strings.HasPrefix(decodedPath, "/v1beta/models/"), strings.HasPrefix(decodedPath, "/v1/models/"):
			modelsIdx := strings.Index(decodedPath, "/models/")
			prefix := decodedPath[:modelsIdx+len("/models/")]
			rest := decodedPath[modelsIdx+len("/models/"):]
			targetModel := strings.TrimPrefix(trimmedModel, "models/")
			if targetModel != "" && rest != "" {
				if colonIdx := strings.LastIndex(rest, ":"); colonIdx > 0 {
					rewrittenPath = prefix + targetModel + rest[colonIdx:]
				} else if opIdx := strings.Index(rest, "/operations/"); opIdx > 0 {
					rewrittenPath = prefix + targetModel + rest[opIdx:]
				} else {
					rewrittenPath = prefix + targetModel
				}
			}
		case strings.HasPrefix(decodedPath, "/v1/engines/") && strings.HasSuffix(decodedPath, "/embeddings"):
			const enginesPrefix = "/v1/engines/"
			const embeddingsSuffix = "/embeddings"
			if len(decodedPath) > len(enginesPrefix)+len(embeddingsSuffix) {
				rewrittenPath = enginesPrefix + trimmedModel + embeddingsSuffix
			}
		}
	}

	if hasQuery && rawQuery != "" {
		return rewrittenPath + "?" + rawQuery
	}
	return rewrittenPath
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	channel.SetupApiRequestHeader(info, c, req)
	req.Set("Authorization", "Bearer "+info.ApiKey)

	switch info.RelayFormat {
	case types.RelayFormatClaude:
		req.Set("x-api-key", info.ApiKey)
		if req.Get("anthropic-version") == "" {
			anthropicVersion := c.Request.Header.Get("anthropic-version")
			if anthropicVersion == "" {
				anthropicVersion = "2023-06-01"
			}
			req.Set("anthropic-version", anthropicVersion)
		}
	case types.RelayFormatGemini, types.RelayFormatGeminiInteractions:
		req.Set("x-goog-api-key", info.ApiKey)
		if info.RelayFormat == types.RelayFormatGeminiInteractions && req.Get("Content-Type") == "" {
			req.Set("Content-Type", "application/json")
		}
	}
	return nil
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	return request, nil
}

func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	return request, nil
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	return request, nil
}

func (a *Adaptor) ConvertClaudeRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ClaudeRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	return a.claudeAdaptor.ConvertClaudeRequest(c, info, request)
}

func (a *Adaptor) ConvertGeminiRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiChatRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	return a.geminiAdaptor.ConvertGeminiRequest(c, info, request)
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	return a.openaiAdaptor.ConvertImageRequest(c, info, request)
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return nil, errors.New("endpoint not supported")
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	return nil, errors.New("endpoint not supported")
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	return channel.DoApiRequest(a, c, info, requestBody)
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	switch info.RelayFormat {
	case types.RelayFormatClaude:
		return a.claudeAdaptor.DoResponse(c, resp, info)
	case types.RelayFormatGemini:
		return a.geminiAdaptor.DoResponse(c, resp, info)
	default:
		return a.openaiAdaptor.DoResponse(c, resp, info)
	}
}

func (a *Adaptor) GetModelList() []string {
	return ModelList
}

func (a *Adaptor) GetChannelName() string {
	return ChannelName
}
