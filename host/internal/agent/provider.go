package agent

import (
	"context"
	"fmt"
	"strings"
)

// Action represents a canonical Computer Use action independent of LLM provider.
type Action struct {
	Name          string   `json:"name"`
	X             int      `json:"x,omitempty"`             // 0..1000 normalized horizontal coordinate
	Y             int      `json:"y,omitempty"`             // 0..1000 normalized vertical coordinate
	EndX          int      `json:"end_x,omitempty"`         // 0..1000
	EndY          int      `json:"end_y,omitempty"`         // 0..1000
	DeltaX        int      `json:"delta_x,omitempty"`
	DeltaY        int      `json:"delta_y,omitempty"`
	Text          string   `json:"text,omitempty"`
	Keys          []string `json:"keys,omitempty"`
	Command       string   `json:"command,omitempty"`
	TitleContains string   `json:"title_contains,omitempty"`
	Seconds       float64  `json:"seconds,omitempty"`
	Summary       string   `json:"summary,omitempty"`
	Reason        string   `json:"reason,omitempty"`
	UserIntent    string   `json:"user_intent,omitempty"` // Transcription of spoken audio intent on Step 1
}

// StepRecord records prior steps in the conversation loop so the LLM has memory of what it already tried.
type StepRecord struct {
	Step    int
	Thought string
	Action  Action
	Result  string
	Success bool
}

// TurnRequest holds all multimodal context for a single Computer Use reasoning step.
type TurnRequest struct {
	UserPrompt    string
	AudioBase64   string // sent whenever UserPrompt is empty (voice Hold-to-Talk)
	AudioMimeType string
	ScreenshotB64 string // base64 JPEG
	ImageWidth    int
	ImageHeight   int
	ScreenWidth   int
	ScreenHeight  int
	OSName        string
	ActiveWindow  string
	OpenWindows   []string
	History       []StepRecord
	Step          int
	MaxSteps      int
}

// TurnResponse is the normalized output from any LLM provider adapter.
type TurnResponse struct {
	Thought string
	Action  Action
}

// LLMProvider is the Model-Agnostic Strategy interface.
type LLMProvider interface {
	Name() string
	NextAction(ctx context.Context, req TurnRequest) (TurnResponse, error)
}

// SystemPrompt builds a crisp PT-BR Computer Use prompt using native 0..1000 normalized grounding.
func SystemPrompt(req TurnRequest) string {
	primaryMod := "CTRL"
	if req.OSName == "macos" {
		primaryMod = "CMD"
	}
	winList := "nenhuma listada"
	if len(req.OpenWindows) > 0 {
		winList = strings.Join(req.OpenWindows, " | ")
	}
	return fmt.Sprintf(`Você é o Agente de Computer Use do AnyDask, operando em tempo real o computador %s do usuário enquanto ele acompanha ao vivo pelo celular.

IDIOMA OBRIGATÓRIO: Responda SEMPRE em Português do Brasil (pt-BR) em TODOS os campos (reason, summary, user_intent). Nunca escreva em inglês.

CONTEXTO ATUAL DO COMPUTADOR:
- Sistema operacional: %s (modificador principal: %s)
- Janela ativa no momento: %q
- Janelas abertas disponíveis: %s

SISTEMA DE COORDENADAS (ESCALA NORMALIZADA 0 A 1000):
- Todas as coordenadas (x, y) usam escala de 0 a 1000 relativa à imagem da tela inteira:
  * x = 0 é a borda esquerda, x = 500 é o centro horizontal, x = 1000 é a borda direita.
  * y = 0 é o topo da tela (onde ficam as abas do navegador!), y = 500 é o centro vertical, y = 1000 é a base da tela (barra de tarefas/dock).
- Mire exatamente no CENTRO do ícone, aba, botão ou campo que deseja clicar.

REGRAS DE EXECUÇÃO INTELIGENTE:
1. Analise cuidadosamente a imagem da tela atual antes de escolher EXATAMENTE UMA ferramenta.
2. Se o pedido veio por áudio (ou sem texto), preencha o campo "user_intent" com a transcrição curta em português do que o usuário pediu.
3. Se o aplicativo ou navegador pedido estiver atrás de outras janelas (olhe "Janelas abertas disponíveis"), chame primeiro "focus_window" com parte do nome (ex: "Chrome", "Edge", "Safari", "YouTube", "Code").
4. Para controlar vídeos no YouTube: depois de abrir a aba do YouTube e verificar visualmente se o vídeo está pausado (ícone de Play ou barra pausada), você pode clicar diretamente no centro do player ou no botão Play, OU usar hotkey ["k"] / ["Space"].
5. Para tarefas de terminal/código/sistema (git, npm, abrir apps, scripts), prefira "shell_exec" quando for mais rápido e confiável.
6. Mantenha "reason" curto (máx. 8 palavras, SEMPRE em português, ex: "Clicando na aba do YouTube").
7. Só chame "task_complete" DEPOIS de confirmar visualmente na tela que o pedido realmente foi concluído (ou se estiver bloqueado e precisar do usuário).
8. Nunca repita exatamente o mesmo clique que não surtiu efeito — ajuste as coordenadas ou use um atalho de teclado / focus_window.`,
		req.OSName, req.OSName, primaryMod, req.ActiveWindow, winList)
}

// HistorySummary formats previous actions concisely to keep token usage fast and affordable.
func HistorySummary(history []StepRecord) string {
	if len(history) == 0 {
		return "Nenhuma ação executada ainda (este é o passo 1)."
	}
	out := "Ações já executadas nesta tarefa:\n"
	for _, h := range history {
		status := "OK"
		if !h.Success {
			status = "ERRO"
		}
		out += fmt.Sprintf("- Passo %d [%s]: %s (%s) -> %s\n", h.Step, status, h.Action.Name, h.Action.Reason, h.Result)
	}
	return out
}

// CanonicalToolDefs returns the PT-BR JSON Schema tool definitions using 0..1000 normalized coordinates.
func CanonicalToolDefs() []map[string]any {
	intentProp := map[string]any{
		"type":        "string",
		"description": "Opcional: se o usuário enviou áudio, transcreva aqui em português o pedido dele",
	}
	return []map[string]any{
		{
			"name":        "focus_window",
			"description": "Traz imediatamente para frente uma janela aberta cujo título ou nome contenha o texto informado (ex: 'Chrome', 'YouTube', 'Edge', 'Safari', 'Code').",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title_contains": map[string]any{"type": "string", "description": "Parte do nome da janela ou aplicativo"},
					"reason":         map[string]any{"type": "string", "description": "Descrição curta em português"},
					"user_intent":    intentProp,
				},
				"required": []string{"title_contains", "reason"},
			},
		},
		{
			"name":        "left_click",
			"description": "Move o mouse até a coordenada normalizada (x, y) de 0 a 1000 e faz um clique esquerdo.",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"x":           map[string]any{"type": "integer", "description": "Coordenada X de 0 (esquerda) a 1000 (direita)"},
					"y":           map[string]any{"type": "integer", "description": "Coordenada Y de 0 (topo) a 1000 (base)"},
					"reason":      map[string]any{"type": "string", "description": "Descrição curta em português do que está clicando"},
					"user_intent": intentProp,
				},
				"required": []string{"x", "y", "reason"},
			},
		},
		{
			"name":        "double_click",
			"description": "Faz um duplo clique esquerdo na coordenada normalizada (x, y) de 0 a 1000.",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"x":           map[string]any{"type": "integer", "description": "Coordenada X (0..1000)"},
					"y":           map[string]any{"type": "integer", "description": "Coordenada Y (0..1000)"},
					"reason":      map[string]any{"type": "string", "description": "Descrição curta em português"},
					"user_intent": intentProp,
				},
				"required": []string{"x", "y", "reason"},
			},
		},
		{
			"name":        "right_click",
			"description": "Faz clique direito na coordenada normalizada (x, y) de 0 a 1000 para abrir menu de contexto.",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"x":           map[string]any{"type": "integer", "description": "Coordenada X (0..1000)"},
					"y":           map[string]any{"type": "integer", "description": "Coordenada Y (0..1000)"},
					"reason":      map[string]any{"type": "string", "description": "Descrição curta em português"},
					"user_intent": intentProp,
				},
				"required": []string{"x", "y", "reason"},
			},
		},
		{
			"name":        "drag",
			"description": "Clica e arrasta de (x, y) até (end_x, end_y) em coordenadas normalizadas de 0 a 1000.",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"x":           map[string]any{"type": "integer"},
					"y":           map[string]any{"type": "integer"},
					"end_x":       map[string]any{"type": "integer"},
					"end_y":       map[string]any{"type": "integer"},
					"reason":      map[string]any{"type": "string", "description": "Descrição curta em português"},
					"user_intent": intentProp,
				},
				"required": []string{"x", "y", "end_x", "end_y", "reason"},
			},
		},
		{
			"name":        "scroll",
			"description": "Rola a tela na posição (x, y) (0..1000). delta_y positivo rola para baixo, negativo rola para cima.",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"x":           map[string]any{"type": "integer"},
					"y":           map[string]any{"type": "integer"},
					"delta_y":     map[string]any{"type": "integer", "description": "Positivo=baixo, Negativo=cima (ex: 5 ou -5)"},
					"reason":      map[string]any{"type": "string", "description": "Descrição curta em português"},
					"user_intent": intentProp,
				},
				"required": []string{"x", "y", "delta_y", "reason"},
			},
		},
		{
			"name":        "type_text",
			"description": "Digita texto Unicode no campo atualmente focado. Use \\n no final para pressionar Enter.",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"text":        map[string]any{"type": "string"},
					"reason":      map[string]any{"type": "string", "description": "Descrição curta em português"},
					"user_intent": intentProp,
				},
				"required": []string{"text", "reason"},
			},
		},
		{
			"name":        "hotkey",
			"description": "Pressiona um atalho ou tecla, ex: [\"PRIMARY\", \"t\"], [\"ALT\", \"Tab\"], [\"Space\"], [\"k\"], [\"Enter\"], [\"Escape\"].",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"keys": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string"},
					},
					"reason":      map[string]any{"type": "string", "description": "Descrição curta em português"},
					"user_intent": intentProp,
				},
				"required": []string{"keys", "reason"},
			},
		},
		{
			"name":        "shell_exec",
			"description": "Executa um comando direto no terminal (PowerShell no Windows, zsh no macOS) e retorna a saída.",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command":     map[string]any{"type": "string"},
					"reason":      map[string]any{"type": "string", "description": "Descrição curta em português"},
					"user_intent": intentProp,
				},
				"required": []string{"command", "reason"},
			},
		},
		{
			"name":        "wait",
			"description": "Aguarda 1 a 5 segundos para um aplicativo, vídeo ou página terminar de carregar.",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"seconds":     map[string]any{"type": "number"},
					"reason":      map[string]any{"type": "string", "description": "Descrição curta em português"},
					"user_intent": intentProp,
				},
				"required": []string{"seconds", "reason"},
			},
		},
		{
			"name":        "task_complete",
			"description": "Chame assim que confirmar na imagem que o pedido do usuário foi concluído, ou se precisar de ajuda dele.",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"summary":     map[string]any{"type": "string", "description": "Resumo curto e claro em Português do Brasil do que foi feito"},
					"user_intent": intentProp,
				},
				"required": []string{"summary"},
			},
		},
	}
}
