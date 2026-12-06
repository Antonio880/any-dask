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

// Primary: gemini-3-flash-preview with thinkingLevel="low" (~1.1s latency + strong visual grounding!)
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
	candidates := []string{p.Model}
	for _, fb := range geminiFallbackModels {
		if fb != p.Model {
			candidates = append(candidates, fb)
		}
	}

	var lastErr error
	for _, modelID := range candidates {
		if ctx.Err() != nil {
			return agent.TurnResponse{}, ctx.Err()
		}
		resp, retryable, err := p.callModel(ctx, modelID, req)
		if err == nil {
			p.Model = modelID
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
	defs := agent.CanonicalToolDefs()
	funcDecls := make([]map[string]any, 0, len(defs))
	for _, d := range defs {
		funcDecls = append(funcDecls, map[string]any{
			"name":        d["name"],
			"description": d["description"],
			"parameters":  d["parameters"],
		})
	}

	parts := []map[string]any{
		{
			"inline_data": map[string]any{
				"mime_type": "image/jpeg",
				"data":      req.ScreenshotB64,
			},
		},
	}

	// Send audio whenever UserPrompt hasn't been transcribed yet (so voice intent is NEVER lost on Step 2+!)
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
		promptText = "(Ouça atentamente o áudio em português do Brasil anexado, preencha user_intent com o pedido em português e execute a ação na tela.)"
	}

	userText := fmt.Sprintf("Objetivo do usuário: %s\n\n%s\n\nPasso atual: %d/%d. Observe a imagem da tela (coordenadas de 0 a 1000) e chame EXATAMENTE UMA função em Português do Brasil.",
		promptText, agent.HistorySummary(req.History), req.Step, req.MaxSteps)
	parts = append(parts, map[string]any{"text": userText})

	genCfg := map[string]any{
		"temperature":     0.1,
		"maxOutputTokens": 512,
	}
	// Enable fast low-level thinking on Gemini 3 Flash (~1.1s response with high spatial precision!)
	if strings.HasPrefix(modelID, "gemini-3") && !strings.Contains(modelID, "lite") {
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
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return agent.TurnResponse{}, false, err
	}
	if len(parsed.Candidates) == 0 {
		return agent.TurnResponse{}, true, fmt.Errorf("gemini (%s) retornou resposta vazia", modelID)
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
			return agent.TurnResponse{Thought: thought, Action: act}, false, nil
		}
	}

	if thought != "" {
		return agent.TurnResponse{
			Thought: thought,
			Action:  agent.Action{Name: "task_complete", Summary: thought},
		}, false, nil
	}
	return agent.TurnResponse{}, false, fmt.Errorf("gemini (%s) não retornou ação", modelID)
}
