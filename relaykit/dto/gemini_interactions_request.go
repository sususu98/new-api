package dto

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/relaykit/types"
)

type GeminiInteractionsGenerationConfig struct {
	MaxOutputTokens *uint    `json:"max_output_tokens,omitempty"`
	ThinkingLevel   string   `json:"thinking_level,omitempty"`
	Temperature     *float64 `json:"temperature,omitempty"`
	TopP            *float64 `json:"top_p,omitempty"`
}

// GeminiInteractionsRequest represents a Google Gemini Interactions API
// (POST /v1beta/interactions) request for passthrough relaying.
// RawBody preserves in-memory JSON bytes for small requests; disk-backed bodies
// pre-populate TokenMeta so multi-megabyte payloads are not pinned in heap memory.
type GeminiInteractionsRequest struct {
	Model            string                              `json:"model,omitempty"`
	Agent            string                              `json:"agent,omitempty"`
	Stream           *bool                               `json:"stream,omitempty"`
	GenerationConfig *GeminiInteractionsGenerationConfig `json:"generation_config,omitempty"`
	RawBody          json.RawMessage                     `json:"-"`
	TokenMeta        *types.TokenCountMeta               `json:"-"`
	ControlsModified bool                                `json:"-"`
}

func (r *GeminiInteractionsRequest) CloneMeta() *GeminiInteractionsRequest {
	if r == nil {
		return nil
	}
	cp := *r
	if r.Stream != nil {
		s := *r.Stream
		cp.Stream = &s
	}
	if r.GenerationConfig != nil {
		cfg := *r.GenerationConfig
		if r.GenerationConfig.MaxOutputTokens != nil {
			m := *r.GenerationConfig.MaxOutputTokens
			cfg.MaxOutputTokens = &m
		}
		if r.GenerationConfig.Temperature != nil {
			t := *r.GenerationConfig.Temperature
			cfg.Temperature = &t
		}
		if r.GenerationConfig.TopP != nil {
			p := *r.GenerationConfig.TopP
			cfg.TopP = &p
		}
		cp.GenerationConfig = &cfg
	}
	return &cp
}

func (r *GeminiInteractionsRequest) MaxOutputTokensPtr() *uint {
	if r == nil || r.GenerationConfig == nil {
		return nil
	}
	return r.GenerationConfig.MaxOutputTokens
}

func (r *GeminiInteractionsRequest) GetTokenCountMeta() *types.TokenCountMeta {
	if r == nil {
		return &types.TokenCountMeta{TokenType: types.TokenTypeTokenizer}
	}
	if r.TokenMeta != nil {
		if maxTokens := r.MaxOutputTokensPtr(); maxTokens != nil {
			r.TokenMeta.MaxTokens = int(*maxTokens)
		}
		return r.TokenMeta
	}
	return ExtractGeminiInteractionsTokenMeta(r.RawBody, r.MaxOutputTokensPtr())
}

func ExtractGeminiInteractionsTokenMeta(rawBody []byte, maxTokens *uint) *types.TokenCountMeta {
	meta := &types.TokenCountMeta{
		TokenType: types.TokenTypeTokenizer,
	}
	if maxTokens != nil {
		meta.MaxTokens = int(*maxTokens)
	}
	if len(rawBody) == 0 || !ojson.ValidBytes(rawBody) {
		return meta
	}

	var textBuilder strings.Builder
	var files []*types.FileMeta
	root := ojson.ParseBytes(rawBody)
	appendInteractionsNodeMeta(&textBuilder, &files, root.Get("system_instruction"))
	appendInteractionsNodeMeta(&textBuilder, &files, root.Get("input"))
	if tools := root.Get("tools"); tools.Exists() && tools.IsArray() && tools.Raw != "[]" {
		if textBuilder.Len() > 0 {
			textBuilder.WriteByte('\n')
		}
		textBuilder.WriteString(tools.Raw)
	}
	meta.CombineText = textBuilder.String()
	meta.Files = files
	return meta
}

func appendInteractionsNodeMeta(b *strings.Builder, files *[]*types.FileMeta, node ojson.Result) {
	if !node.Exists() {
		return
	}
	switch node.Type {
	case ojson.String:
		if s := node.String(); s != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(s)
		}
	case ojson.JSON:
		if node.IsArray() {
			node.ForEach(func(_, item ojson.Result) bool {
				appendInteractionsNodeMeta(b, files, item)
				return true
			})
			return
		}
		if node.IsObject() {
			partType := strings.ToLower(strings.TrimSpace(node.Get("type").String()))
			if fileMeta := extractInteractionsMediaFileMeta(partType, node); fileMeta != nil {
				*files = append(*files, fileMeta)
			}
			node.ForEach(func(key, val ojson.Result) bool {
				switch key.String() {
				case "text", "thought", "summary":
					appendInteractionsNodeMeta(b, files, val)
				case "content", "parts", "result", "arguments", "items":
					appendInteractionsNodeMeta(b, files, val)
				}
				return true
			})
		}
	}
}

func extractInteractionsMediaFileMeta(partType string, node ojson.Result) *types.FileMeta {
	var fileType types.FileType
	switch partType {
	case "image":
		fileType = types.FileTypeImage
	case "audio":
		fileType = types.FileTypeAudio
	case "video":
		fileType = types.FileTypeVideo
	case "document":
		fileType = types.FileTypeFile
	default:
		return nil
	}
	mimeType := strings.TrimSpace(node.Get("mime_type").String())
	if mimeType == "" {
		mimeType = strings.TrimSpace(node.Get("mimeType").String())
	}
	if dataNode := node.Get("data"); dataNode.Type == ojson.String && dataNode.String() != "" {
		detail := strings.TrimSpace(node.Get("resolution").String())
		return &types.FileMeta{
			FileType: fileType,
			Source:   types.NewBase64FileSource(dataNode.String(), mimeType),
			Detail:   detail,
		}
	}
	if uriNode := node.Get("uri"); uriNode.Type == ojson.String {
		uri := strings.TrimSpace(uriNode.String())
		if strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "https://") {
			return &types.FileMeta{
				FileType: fileType,
				Source:   types.NewURLFileSource(uri),
				Detail:   strings.TrimSpace(node.Get("resolution").String()),
			}
		}
	}
	return nil
}

func (r *GeminiInteractionsRequest) IsStream(req *http.Request) bool {
	if r != nil && r.Stream != nil {
		return *r.Stream
	}
	if req != nil && req.URL != nil && strings.EqualFold(req.URL.Query().Get("alt"), "sse") {
		return true
	}
	return false
}

func (r *GeminiInteractionsRequest) SetModelName(modelName string) {
	if r == nil || modelName == "" {
		return
	}
	if r.Model == "" && r.Agent != "" {
		r.Agent = modelName
		return
	}
	r.Model = modelName
}
