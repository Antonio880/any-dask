package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/anydask/host/internal/osctx"
)

// Action represents a canonical Computer Use action independent of LLM provider.
type Action struct {
	Name          string   `json:"name"`
	ElementID     int      `json:"element_id,omitempty"`   // Exact OS Accessibility element ID (click_element)
	DoubleClick   bool     `json:"double_click,omitempty"` // Optional double click for click_element
	X             int      `json:"x,omitempty"`            // 0..1000 normalized horizontal coordinate
	Y             int      `json:"y,omitempty"`            // 0..1000 normalized vertical coordinate
	EndX          int      `json:"end_x,omitempty"`        // 0..1000
	EndY          int      `json:"end_y,omitempty"`        // 0..1000
	DeltaX        int      `json:"delta_x,omitempty"`
	DeltaY        int      `json:"delta_y,omitempty"`
	Text          string   `json:"text,omitempty"`
	Keys          []string `json:"keys,omitempty"`
	Command       string   `json:"command,omitempty"`
	TitleContains string   `json:"title_contains,omitempty"`
	Seconds       float64  `json:"seconds,omitempty"`
	Actions       []Action `json:"actions,omitempty"` // Batched sub-actions for run_sequence
	Summary       string   `json:"summary,omitempty"`
	Reason        string   `json:"reason,omitempty"`
	UserIntent    string   `json:"user_intent,omitempty"` // Transcription of spoken audio intent on Step 1
}

// TokenUsage reports real token consumption returned by the LLM API.
type TokenUsage struct {
	PromptTokens int
	OutputTokens int
	ModelUsed    string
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
	ScreenshotB64 string // base64 JPEG (empty during fast Accessibility-only turns)
	HasImage      bool
	EconomyMode   bool
	ImageWidth    int
	ImageHeight   int
	ScreenWidth   int
	ScreenHeight  int
	OSName        string
	ActiveWindow  string
	OpenWindows   []string
	Elements      []osctx.UIElement
	History       []StepRecord
	Step          int
	MaxSteps      int
}

// NeedsAudioIntent returns true when this turn carries raw voice audio not yet transcribed.
func (r TurnRequest) NeedsAudioIntent() bool {
	return r.AudioBase64 != "" && strings.TrimSpace(r.UserPrompt) == ""
}

// TurnResponse is the normalized output from any LLM provider adapter.
type TurnResponse struct {
	Thought string
	Action  Action
	Usage   TokenUsage
}

// LLMProvider is the Model-Agnostic Strategy interface.
type LLMProvider interface {
	Name() string
	NextAction(ctx context.Context, req TurnRequest) (TurnResponse, error)
}

// FormatUIElements formats native OS Accessibility controls compactly (~6-8 tokens per control).
func FormatUIElements(elements []osctx.UIElement) string {
	if len(elements) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("Elementos da janela ativa:\n")
	for _, el := range elements {
		fmt.Fprintf(&sb, "[%d] %s %q\n", el.ID, el.Type, el.Name)
	}
	return sb.String()
}

// BuildUserPromptText formats the per-turn user message shared by all LLM providers.
func BuildUserPromptText(req TurnRequest, promptText string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Objetivo: %s\n", promptText)
	if elems := FormatUIElements(req.Elements); elems != "" {
		sb.WriteString("\n")
		sb.WriteString(elems)
	}
	if len(req.History) > 0 {
		sb.WriteString("\n")
		sb.WriteString(HistorySummary(req.History))
	}
	modeTag := "TEXTO/A11Y (use request_screenshot se precisar ver a tela)"
	if req.HasImage {
		modeTag = "VISÃO (coords 0..1000)"
	}
	fmt.Fprintf(&sb, "\nPasso %d/%d [%s]. Chame 1 função em pt-BR.", req.Step, req.MaxSteps, modeTag)
	return sb.String()
}

// SystemPrompt builds a compact, high-precision PT-BR Hybrid Computer Use prompt.
func SystemPrompt(req TurnRequest) string {
	primaryMod := "CTRL"
	if req.OSName == "macos" {
		primaryMod = "CMD"
	}
	winList := "nenhuma"
	if len(req.OpenWindows) > 0 {
		winList = strings.Join(req.OpenWindows, " | ")
	}

	modeLine := "MODO RÁPIDO (sem imagem): use click_element(id), focus_window, hotkey, shell_exec ou run_sequence. Se o alvo não estiver listado ou exigir inspeção visual (erro, canvas, conferir se vídeo está pausado), chame request_screenshot."
	if req.HasImage {
		modeLine = "MODO VISÃO (imagem anexada, coords 0..1000: 0,0=topo-esq, 1000,1000=base-dir): prefira click_element(id) se listado; senão use left_click no centro visual."
	}

	mediaRule := `YouTube/vídeo: foque o navegador -> clique na aba YouTube via click_element -> depois clique no botão "Reproduzir"/"Play" (se listado em elementos) OU peça request_screenshot e clique diretamente no centro do player/botão Play. Evite mandar só hotkey ["k"] logo após clicar na barra de abas porque o foco do teclado pode não estar no player.`
	if req.OSName == "windows" {
		mediaRule += ` Para pausar/tocar mídia geral em segundo plano, hotkey ["MediaPlayPause"] também funciona.`
	}

	audioRule := ""
	if req.NeedsAudioIntent() {
		audioRule = "\n- Áudio anexado: preencha user_intent com o pedido transcrito em pt-BR."
	}

	return fmt.Sprintf(`Agente Computer Use AnyDask operando %s (modificador: %s).
Responda SEMPRE em pt-BR (reason, summary, user_intent). Nunca use inglês nem emojis.
Janela ativa: %q | Janelas abertas: %s
%s
Regras:
- 1 função por turno; reason curto (<=8 palavras em pt-BR).%s
- Se o app alvo estiver atrás, use focus_window("Chrome"|"Edge"|"Safari"|"Code").
- Use run_sequence (2-4 sub-ações) para passos óbvios em 1 turno (ex: clicar campo -> digitar -> Enter). Nunca use click_element após focus_window no mesmo run_sequence.
- %s
- Para terminal/git/scripts/abrir apps, prefira shell_exec.
- Só chame task_complete após concluir (ou se precisar do usuário). Nunca repita ação que falhou.`,
		req.OSName, primaryMod, req.ActiveWindow, winList, modeLine, audioRule, mediaRule)
}

// HistorySummary formats previous actions concisely to keep token usage fast and affordable.
func HistorySummary(history []StepRecord) string {
	if len(history) == 0 {
		return "Nenhuma ação executada ainda."
	}
	var sb strings.Builder
	sb.WriteString("Histórico:\n")
	for _, h := range history {
		st := "OK"
		if !h.Success {
			st = "ERRO"
		}
		fmt.Fprintf(&sb, "- P%d [%s] %s (%s): %s\n", h.Step, st, h.Action.Name, h.Action.Reason, h.Result)
	}
	return sb.String()
}

// CanonicalToolDefs returns the full tool list (vision + accessibility).
func CanonicalToolDefs() []map[string]any {
	return CanonicalToolDefsFor(true, true, false)
}

// CanonicalToolDefsFor returns compact tool schemas tailored to the current turn's context,
// preventing blind coordinate guesses on text turns and minimizing input token overhead.
func CanonicalToolDefsFor(hasImage bool, hasElements bool, includeAudioIntent bool) []map[string]any {
	reasonProp := map[string]any{"type": "string", "description": "Motivo curto em pt-BR"}
	withIntent := func(props map[string]any) map[string]any {
		if includeAudioIntent {
			props["user_intent"] = map[string]any{"type": "string", "description": "Pedido do áudio em pt-BR"}
		}
		return props
	}

	defs := make([]map[string]any, 0, 12)

	defs = append(defs, map[string]any{
		"name":        "focus_window",
		"description": "Traz janela aberta para frente pelo título.",
		"parameters": map[string]any{
			"type": "object",
			"properties": withIntent(map[string]any{
				"title_contains": map[string]any{"type": "string"},
				"reason":         reasonProp,
			}),
			"required": []string{"title_contains", "reason"},
		},
	})

	if hasElements {
		defs = append(defs, map[string]any{
			"name":        "click_element",
			"description": "Clica exatamente no elemento listado pelo ID.",
			"parameters": map[string]any{
				"type": "object",
				"properties": withIntent(map[string]any{
					"element_id":   map[string]any{"type": "integer"},
					"double_click": map[string]any{"type": "boolean"},
					"reason":       reasonProp,
				}),
				"required": []string{"element_id", "reason"},
			},
		})
	}

	if !hasImage {
		defs = append(defs, map[string]any{
			"name":        "request_screenshot",
			"description": "Pede imagem da tela para inspeção visual.",
			"parameters": map[string]any{
				"type": "object",
				"properties": withIntent(map[string]any{
					"reason": reasonProp,
				}),
				"required": []string{"reason"},
			},
		})
	}

	if hasImage {
		defs = append(defs,
			map[string]any{
				"name":        "left_click",
				"description": "Clique esquerdo em (x,y) 0..1000.",
				"parameters": map[string]any{
					"type": "object",
					"properties": withIntent(map[string]any{
						"x":      map[string]any{"type": "integer"},
						"y":      map[string]any{"type": "integer"},
						"reason": reasonProp,
					}),
					"required": []string{"x", "y", "reason"},
				},
			},
			map[string]any{
				"name":        "double_click",
				"description": "Duplo clique em (x,y) 0..1000.",
				"parameters": map[string]any{
					"type": "object",
					"properties": withIntent(map[string]any{
						"x":      map[string]any{"type": "integer"},
						"y":      map[string]any{"type": "integer"},
						"reason": reasonProp,
					}),
					"required": []string{"x", "y", "reason"},
				},
			},
			map[string]any{
				"name":        "right_click",
				"description": "Clique direito em (x,y) 0..1000.",
				"parameters": map[string]any{
					"type": "object",
					"properties": withIntent(map[string]any{
						"x":      map[string]any{"type": "integer"},
						"y":      map[string]any{"type": "integer"},
						"reason": reasonProp,
					}),
					"required": []string{"x", "y", "reason"},
				},
			},
			map[string]any{
				"name":        "drag",
				"description": "Arrasta de (x,y) até (end_x,end_y) 0..1000.",
				"parameters": map[string]any{
					"type": "object",
					"properties": withIntent(map[string]any{
						"x":      map[string]any{"type": "integer"},
						"y":      map[string]any{"type": "integer"},
						"end_x":  map[string]any{"type": "integer"},
						"end_y":  map[string]any{"type": "integer"},
						"reason": reasonProp,
					}),
					"required": []string{"x", "y", "end_x", "end_y", "reason"},
				},
			},
			map[string]any{
				"name":        "scroll",
				"description": "Rola em (x,y) 0..1000 (delta_y>0 baixo).",
				"parameters": map[string]any{
					"type": "object",
					"properties": withIntent(map[string]any{
						"x":       map[string]any{"type": "integer"},
						"y":       map[string]any{"type": "integer"},
						"delta_y": map[string]any{"type": "integer"},
						"reason":  reasonProp,
					}),
					"required": []string{"x", "y", "delta_y", "reason"},
				},
			},
		)
	}

	seqAllowed := []string{"focus_window", "type_text", "hotkey", "wait"}
	if hasElements {
		seqAllowed = append(seqAllowed, "click_element")
	}
	if hasImage {
		seqAllowed = append(seqAllowed, "left_click", "double_click")
	}
	subProps := map[string]any{
		"name":           map[string]any{"type": "string", "enum": seqAllowed},
		"title_contains": map[string]any{"type": "string"},
		"text":           map[string]any{"type": "string"},
		"keys":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"seconds":        map[string]any{"type": "number"},
	}
	if hasElements {
		subProps["element_id"] = map[string]any{"type": "integer"}
		subProps["double_click"] = map[string]any{"type": "boolean"}
	}
	if hasImage {
		subProps["x"] = map[string]any{"type": "integer"}
		subProps["y"] = map[string]any{"type": "integer"}
	}

	defs = append(defs,
		map[string]any{
			"name":        "type_text",
			"description": "Digita texto no campo focado (\\n=Enter).",
			"parameters": map[string]any{
				"type": "object",
				"properties": withIntent(map[string]any{
					"text":   map[string]any{"type": "string"},
					"reason": reasonProp,
				}),
				"required": []string{"text", "reason"},
			},
		},
		map[string]any{
			"name":        "hotkey",
			"description": "Atalho/tecla: [\"PRIMARY\",\"t\"], [\"k\"], [\"Space\"], [\"Enter\"].",
			"parameters": map[string]any{
				"type": "object",
				"properties": withIntent(map[string]any{
					"keys":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"reason": reasonProp,
				}),
				"required": []string{"keys", "reason"},
			},
		},
		map[string]any{
			"name":        "run_sequence",
			"description": "Executa 2 a 4 sub-ações em sequência num só turno.",
			"parameters": map[string]any{
				"type": "object",
				"properties": withIntent(map[string]any{
					"actions": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type":       "object",
							"properties": subProps,
							"required":   []string{"name"},
						},
					},
					"reason": reasonProp,
				}),
				"required": []string{"actions", "reason"},
			},
		},
		map[string]any{
			"name":        "shell_exec",
			"description": "Executa comando no terminal (PowerShell/zsh).",
			"parameters": map[string]any{
				"type": "object",
				"properties": withIntent(map[string]any{
					"command": map[string]any{"type": "string"},
					"reason":  reasonProp,
				}),
				"required": []string{"command", "reason"},
			},
		},
		map[string]any{
			"name":        "wait",
			"description": "Aguarda 0.5 a 5s.",
			"parameters": map[string]any{
				"type": "object",
				"properties": withIntent(map[string]any{
					"seconds": map[string]any{"type": "number"},
					"reason":  reasonProp,
				}),
				"required": []string{"seconds", "reason"},
			},
		},
		map[string]any{
			"name":        "task_complete",
			"description": "Encerra tarefa concluída ou bloqueada.",
			"parameters": map[string]any{
				"type": "object",
				"properties": withIntent(map[string]any{
					"summary": map[string]any{"type": "string", "description": "Resumo curto em pt-BR"},
				}),
				"required": []string{"summary"},
			},
		},
	)

	return defs
}
