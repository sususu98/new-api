package dto

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/relaykit/types"
)

type GeminiInteractionsGenerationConfig struct {
	MaxOutputTokens *uint  `json:"max_output_tokens,omitempty"`
	ThinkingLevel   string `json:"thinking_level,omitempty"`
}

// GeminiInteractionsRequest represents a Google Gemini Interactions API
// (POST /v1beta/interactions) request for passthrough relaying.
// RawBody preserves the original JSON bytes so unknown fields are forwarded intact.
type GeminiInteractionsRequest struct {
	Model            string                              `json:"model,omitempty"`
	Agent            string                              `json:"agent,omitempty"`
	Stream           *bool                               `json:"stream,omitempty"`
	GenerationConfig *GeminiInteractionsGenerationConfig `json:"generation_config,omitempty"`
	RawBody          json.RawMessage                     `json:"-"`
}

func (r *GeminiInteractionsRequest) MaxOutputTokensPtr() *uint {
	if r == nil || r.GenerationConfig == nil {
		return nil
	}
	return r.GenerationConfig.MaxOutputTokens
}

func (r *GeminiInteractionsRequest) GetTokenCountMeta() *types.TokenCountMeta {
	meta := &types.TokenCountMeta{
		TokenType: types.TokenTypeTokenizer,
	}
	if r == nil {
		return meta
	}
	if maxTokens := r.MaxOutputTokensPtr(); maxTokens != nil {
		meta.MaxTokens = int(*maxTokens)
	}
	if len(r.RawBody) == 0 {
		return meta
	}

	var textBuilder strings.Builder
	appendInteractionsTextNode(&textBuilder, ojson.GetBytesNoCopy(r.RawBody, "system_instruction"))
	appendInteractionsTextNode(&textBuilder, ojson.GetBytesNoCopy(r.RawBody, "input"))
	meta.CombineText = textBuilder.String()
	return meta
}

func appendInteractionsTextNode(b *strings.Builder, node ojson.Result) {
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
				appendInteractionsTextNode(b, item)
				return true
			})
			return
		}
		if node.IsObject() {
			node.ForEach(func(key, val ojson.Result) bool {
				switch key.String() {
				case "text", "thought", "summary":
					appendInteractionsTextNode(b, val)
				case "content", "parts", "result", "arguments":
					appendInteractionsTextNode(b, val)
				}
				return true
			})
		}
	}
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
