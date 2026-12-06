package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/anydask/host/internal/agent"
)

type GeminiProvider struct {
	APIKey  string
	Model   string
	BaseURL string
	client  *http.Client
}

// Primary: gemini-3-flash-preview with thinkingLevel="low" (~1.0s latency + strong visual & tool precision).
// Fallbacks: fast Gemini Lite models in case of congestion / 503.
var geminiFallbackModels = []string{
	"gemini-3-flash-preview",
	"gemini-3.1-flash-lite",
	"gemini-3.1-flash-lite-preview",
	"gemini-flash-lite-latest",
}

func NewGemini(apiKey, model, baseURL string) *GeminiProvider {
	m := strings.TrimSpace(model)
	if m == "" || m == "gemini-2.5-flash" || m == "gemini-2.0-flash" {
		m = "gemini-3-flash-preview"
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://generativelanguage.googleapis.com"
	}
	return &GeminiProvider{
		APIKey:  strings.TrimSpace(apiKey),
		Model:   m,
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		client:  &http.Client{Timeout: 18 * time.Second},
	}
}

func (p *GeminiProvider) Name() string { return "gemini (" + p.Model + ")" }

func (p *GeminiProvider) NextAction(ctx context.Context, req agent.TurnRequest) (agent.TurnResponse, error) {
	candidates := make([]string, 0, len(geminiFallbackModels)+1)
	addUnique := func(m string) {
		for _, c := range candidates {
			if c == m {
				return
			}
		}
		candidates = append(candidates, m)
	}

	// Always try the configured primary model first (gemini-3-flash-preview ~1.0s with thinkingLevel=low)
	// for reliable ~1s latency and smart tool batching, keeping flash-lite as fast fallback.
	addUnique(p.Model)
	for _, fb := range geminiFallbackModels {
		addUnique(fb)
	}

	var lastErr error
	for _, modelID := range candidates {
		if ctx.Err() != nil {
			return agent.TurnResponse{}, ctx.Err()
		}
		resp, retryable, err := p.callModel(ctx, modelID, req)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if !retryable {
			return agent.TurnResponse{}, err
		}
	}
	return agent.TurnResponse{}, lastErr
}

func (p *GeminiProvider) callModel(ctx context.Context, modelID string, req agent.TurnRequest) (agent.TurnResponse, bool, error) {
	defs := agent.CanonicalToolDefsFor(req.HasImage, len(req.Elements) > 0, req.NeedsAudioIntent())
	funcDecls := make([]map[string]any, 0, len(defs))
	for _, d := range defs {
		funcDecls = append(funcDecls, map[string]any{
			"name":        d["name"],
			"description": d["description"],
			"parameters":  d["parameters"],
		})
	}

	parts := make([]map[string]any, 0, 3)

	// Attach screenshot ONLY when vision is active (saves ~1,000+ input tokens per Accessibility turn!)
	if req.HasImage && req.ScreenshotB64 != "" {
		parts = append(parts, map[string]any{
			"inline_data": map[string]any{
				"mime_type": "image/jpeg",
				"data":      req.ScreenshotB64,
			},
		})
	}

	// Send audio whenever UserPrompt hasn't been transcribed yet (so voice intent is never lost on Step 2+)
	promptText := strings.TrimSpace(req.UserPrompt)
	if req.AudioBase64 != "" && promptText == "" {
		mime := req.AudioMimeType
		if mime == "" {
			mime = "audio/mp4"
		}
		parts = append(parts, map[string]any{
			"inline_data": map[string]any{
				"mime_type": mime,
				"data":      req.AudioBase64,
			},
		})
		promptText = "(Ouça atentamente o áudio em português do Brasil anexado, preencha user_intent com o pedido em português e execute a ação ou peça request_screenshot se precisar ver a tela.)"
	}

	userText := agent.BuildUserPromptText(req, promptText)
	parts = append(parts, map[string]any{"text": userText})

	genCfg := map[string]any{
		"temperature":     0.1,
		"maxOutputTokens": 512,
	}
	// Cap thinking to "low" on all Gemini 3 models so every turn stays around ~1.0s with high precision
	if strings.HasPrefix(modelID, "gemini-3") {
		genCfg["thinkingConfig"] = map[string]any{
			"thinkingLevel": "low",
		}
	}

	body := map[string]any{
		"system_instruction": map[string]any{
			"parts": []map[string]any{{"text": agent.SystemPrompt(req)}},
		},
		"contents": []map[string]any{
			{
				"role":  "user",
				"parts": parts,
			},
		},
		"tools": []map[string]any{
			{"function_declarations": funcDecls},
		},
		"tool_config": map[string]any{
			"function_calling_config": map[string]any{
				"mode": "ANY",
			},
		},
		"generationConfig": genCfg,
	}

	rawBody, err := json.Marshal(body)
	if err != nil {
		return agent.TurnResponse{}, false, err
	}

	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent?key=%s",
		p.BaseURL, url.PathEscape(modelID), url.QueryEscape(p.APIKey))

	reqCtx, cancel := context.WithTimeout(ctx, 16*time.Second)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return agent.TurnResponse{}, false, err
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return agent.TurnResponse{}, false, ctx.Err()
		}
		return agent.TurnResponse{}, true, fmt.Errorf("gemini (%s) timeout/rede: %w", modelID, err)
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		retryable := resp.StatusCode == 404 || resp.StatusCode == 429 || resp.StatusCode >= 500
		return agent.TurnResponse{}, retryable, fmt.Errorf("gemini (%s) HTTP %d: %s", modelID, resp.StatusCode, trimErr(respBytes))
	}

	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text         string `json:"text"`
					FunctionCall *struct {
						Name string          `json:"name"`
						Args json.RawMessage `json:"args"`
					} `json:"functionCall"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		UsageMetadata struct {
			PromptTokenCount     int `json:"promptTokenCount"`
			CandidatesTokenCount int `json:"candidatesTokenCount"`
			ThoughtsTokenCount   int `json:"thoughtsTokenCount"`
		} `json:"usageMetadata"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return agent.TurnResponse{}, false, err
	}
	if len(parsed.Candidates) == 0 {
		return agent.TurnResponse{}, true, fmt.Errorf("gemini (%s) retornou resposta vazia", modelID)
	}

	usage := agent.TokenUsage{
		PromptTokens: parsed.UsageMetadata.PromptTokenCount,
		OutputTokens: parsed.UsageMetadata.CandidatesTokenCount + parsed.UsageMetadata.ThoughtsTokenCount,
		ModelUsed:    modelID,
	}

	var thought string
	for _, part := range parsed.Candidates[0].Content.Parts {
		if part.Text != "" {
			thought = strings.TrimSpace(thought + " " + part.Text)
		}
		if part.FunctionCall != nil {
			var act agent.Action
			if len(part.FunctionCall.Args) > 0 {
				if err := json.Unmarshal(part.FunctionCall.Args, &act); err != nil {
					return agent.TurnResponse{}, false, fmt.Errorf("gemini tool args error: %w", err)
				}
			}
			act.Name = part.FunctionCall.Name
			return agent.TurnResponse{Thought: thought, Action: act, Usage: usage}, false, nil
		}
	}

	if thought != "" {
		return agent.TurnResponse{
			Thought: thought,
			Action:  agent.Action{Name: "task_complete", Summary: thought},
			Usage:   usage,
		}, false, nil
	}
	return agent.TurnResponse{}, false, fmt.Errorf("gemini (%s) não retornou ação", modelID)
}
