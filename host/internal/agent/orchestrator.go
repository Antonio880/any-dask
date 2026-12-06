package agent

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/anydask/host/internal/capture"
	"github.com/anydask/host/internal/input"
	"github.com/anydask/host/internal/osctx"
	"github.com/anydask/host/internal/overlay"
	"github.com/anydask/host/internal/protocol"
)

type EventSink func(msgType string, payload any)

type ProviderFactory func(req protocol.AIStartTaskPayload) (LLMProvider, error)

// Orchestrator executes the Hybrid Computer Use loop (Accessibility-First + Vision-on-Demand + Action Batching).
type Orchestrator struct {
	arbiter *input.Arbiter
	factory ProviderFactory
	overlay overlay.Overlay

	mu          sync.Mutex
	confirmWait map[string]chan bool
}

func NewOrchestrator(arbiter *input.Arbiter, factory ProviderFactory, ov overlay.Overlay) *Orchestrator {
	return &Orchestrator{
		arbiter:     arbiter,
		factory:     factory,
		overlay:     ov,
		confirmWait: make(map[string]chan bool),
	}
}

func (o *Orchestrator) HandleConfirmResponse(resp protocol.AIConfirmResponsePayload) {
	o.mu.Lock()
	ch, ok := o.confirmWait[resp.ConfirmID]
	if ok {
		delete(o.confirmWait, resp.ConfirmID)
	}
	o.mu.Unlock()
	if ok {
		select {
		case ch <- resp.Approved:
		default:
		}
	}
}

// Abort immediately cancels any running AI task and releases input back to MANUAL mode (<10ms).
func (o *Orchestrator) Abort(sink EventSink) {
	wasActive := o.arbiter.AbortAI()
	// Unblock any pending confirmation waiters
	o.mu.Lock()
	for id, ch := range o.confirmWait {
		select {
		case ch <- false:
		default:
		}
		delete(o.confirmWait, id)
	}
	o.mu.Unlock()

	if wasActive {
		if o.overlay != nil {
			o.overlay.SetState(overlay.StateConnected, "AnyDask · Conectado")
		}
		if sink != nil {
			sink("ai.status", protocol.AIStatusPayload{
				State:   "ABORTED",
				Message: "Controle retomado pelo usuário",
			})
		}
	}
}

// StartTask launches a Computer Use session asynchronously.
func (o *Orchestrator) StartTask(req protocol.AIStartTaskPayload, sink EventSink) error {
	if strings.TrimSpace(req.APIKey) == "" {
		return errors.New("API Key não configurada. Abra Configurações para adicionar sua chave")
	}
	if strings.TrimSpace(req.Prompt) == "" && strings.TrimSpace(req.AudioBase64) == "" {
		return errors.New("informe uma instrução em texto ou áudio")
	}

	provider, err := o.factory(req)
	if err != nil {
		return err
	}

	taskID := randomID()
	ctx, cancel := context.WithCancel(context.Background())

	if err := o.arbiter.AcquireAI(taskID, cancel); err != nil {
		cancel()
		return err
	}

	maxSteps := req.MaxSteps
	if maxSteps <= 0 || maxSteps > 40 {
		maxSteps = 18
	}

	go o.runLoop(ctx, cancel, taskID, provider, req, maxSteps, sink)
	return nil
}

func (o *Orchestrator) runLoop(
	ctx context.Context,
	cancel context.CancelFunc,
	taskID string,
	provider LLMProvider,
	req protocol.AIStartTaskPayload,
	maxSteps int,
	sink EventSink,
) {
	defer cancel()
	defer o.arbiter.ReleaseAI(taskID)
	defer func() {
		if o.overlay != nil {
			o.overlay.SetState(overlay.StateConnected, "AnyDask · Conectado")
		}
	}()

	economyMode := true
	if req.EconomyMode != nil {
		economyMode = *req.EconomyMode
	}

	var history []StepRecord
	effectivePrompt := strings.TrimSpace(req.Prompt)
	forceVisionNextStep := false
	lastActionSig := ""
	totalPromptTokens := 0
	totalOutputTokens := 0
	visionSteps := 0
	textSteps := 0

	for step := 1; step <= maxSteps; step++ {
		if ctx.Err() != nil {
			return
		}

		if o.overlay != nil {
			o.overlay.SetState(overlay.StateAIThinking, fmt.Sprintf("AnyDask AI · Passo %d", step))
		}

		// 1. Collect OS context + native Accessibility Tree (~35-80ms once warmed up)
		b := o.arbiter.ScreenBounds()
		sysInfo := osctx.Collect(true)

		// Decide whether this turn needs a screenshot (Vision) or can run ultra-fast & cheap in Accessibility mode
		needVision := !economyMode ||
			forceVisionNextStep ||
			len(sysInfo.Elements) < 3 ||
			(step == 1 && asksForVisualInspection(effectivePrompt))
		forceVisionNextStep = false

		mode := "a11y"
		if needVision {
			mode = "vision"
		}

		var snapB64 string
		snapW, snapH := b.Width, b.Height
		if needVision {
			sink("ai.status", protocol.AIStatusPayload{
				TaskID:  taskID,
				State:   "THINKING",
				Message: "Capturando tela...",
				Step:    step,
				MaxStep: maxSteps,
				Mode:    mode,
			})
			snap, err := capture.CaptureSnapshotForDisplay(1280, o.arbiter.ActiveDisplay(), b.X, b.Y, b.Width, b.Height)
			if err != nil {
				sink("ai.status", protocol.AIStatusPayload{
					TaskID:  taskID,
					State:   "ERROR",
					Message: "Falha ao capturar tela: " + err.Error(),
				})
				return
			}
			snapB64 = base64.StdEncoding.EncodeToString(snap.JPEGBytes)
			snapW = snap.Width
			snapH = snap.Height
		}

		statusMsg := fmt.Sprintf("Analisando (%d elementos)...", len(sysInfo.Elements))
		if needVision {
			statusMsg = fmt.Sprintf("Analisando tela (%s)...", provider.Name())
		}
		sink("ai.status", protocol.AIStatusPayload{
			TaskID:  taskID,
			State:   "THINKING",
			Message: statusMsg,
			Step:    step,
			MaxStep: maxSteps,
			Mode:    mode,
		})

		turnReq := TurnRequest{
			UserPrompt:    effectivePrompt,
			AudioBase64:   req.AudioBase64,
			AudioMimeType: req.AudioMimeType,
			ScreenshotB64: snapB64,
			HasImage:      needVision,
			EconomyMode:   economyMode,
			ImageWidth:    snapW,
			ImageHeight:   snapH,
			ScreenWidth:   b.Width,
			ScreenHeight:  b.Height,
			OSName:        sysInfo.OS,
			ActiveWindow:  sysInfo.ActiveWindow,
			OpenWindows:   sysInfo.OpenWindows,
			Elements:      sysInfo.Elements,
			History:       history,
			Step:          step,
			MaxSteps:      maxSteps,
		}

		// 2. Call active LLM adapter
		callStart := time.Now()
		resp, err := provider.NextAction(ctx, turnReq)
		callMs := time.Since(callStart).Milliseconds()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("[agent] provider error step %d (%s, %dms): %v", step, mode, callMs, err)
			sink("ai.status", protocol.AIStatusPayload{
				TaskID:  taskID,
				State:   "ERROR",
				Message: err.Error(),
				Step:    step,
				MaxStep: maxSteps,
				Mode:    mode,
			})
			return
		}

		totalPromptTokens += resp.Usage.PromptTokens
		totalOutputTokens += resp.Usage.OutputTokens
		if needVision {
			visionSteps++
		} else {
			textSteps++
		}

		act := resp.Action
		// Preserve spoken voice intent transcribed by the model so Steps 2..N always remember the user's goal
		if effectivePrompt == "" && strings.TrimSpace(act.UserIntent) != "" {
			effectivePrompt = strings.TrimSpace(act.UserIntent)
			sink("ai.step_done", protocol.AIStepDonePayload{
				TaskID:  taskID,
				Step:    step,
				Action:  "intent",
				Success: true,
				Output:  "Entendi: " + effectivePrompt,
			})
		}

		log.Printf("[agent] step %d [els=%d %s/%s %dms tok=%d+%d] -> %s (el=%d x=%d y=%d keys=%v title=%q seq=%d reason=%q)",
			step, len(sysInfo.Elements), mode, resp.Usage.ModelUsed, callMs, resp.Usage.PromptTokens, resp.Usage.OutputTokens,
			act.Name, act.ElementID, act.X, act.Y, act.Keys, act.TitleContains, len(act.Actions), act.Reason)

		if act.Name == "task_complete" {
			summary := strings.TrimSpace(act.Summary)
			if summary == "" {
				summary = "Tarefa concluída."
			}
			totalTok := totalPromptTokens + totalOutputTokens
			sink("ai.step_done", protocol.AIStepDonePayload{
				TaskID:       taskID,
				Step:         step,
				Action:       "task_complete",
				Success:      true,
				Output:       fmt.Sprintf("Resumo: %d passo(s) (%d texto, %d visão)", step, textSteps, visionSteps),
				Mode:         mode,
				Model:        resp.Usage.ModelUsed,
				PromptTokens: resp.Usage.PromptTokens,
				OutputTokens: resp.Usage.OutputTokens,
				LatencyMs:    callMs,
			})
			sink("ai.status", protocol.AIStatusPayload{
				TaskID:      taskID,
				State:       "COMPLETED",
				Message:     summary,
				Step:        step,
				MaxStep:     maxSteps,
				Mode:        mode,
				TotalTokens: totalTok,
			})
			return
		}

		// Handle on-demand vision escalation
		if act.Name == "request_screenshot" {
			forceVisionNextStep = true
			reason := strings.TrimSpace(act.Reason)
			if reason == "" {
				reason = "Inspecionando a tela visualmente"
			}
			history = append(history, StepRecord{
				Step:    step,
				Thought: resp.Thought,
				Action:  act,
				Result:  "Screenshot capturado e anexado no próximo passo.",
				Success: true,
			})
			sink("ai.step_done", protocol.AIStepDonePayload{
				TaskID:       taskID,
				Step:         step,
				Action:       "request_screenshot",
				Success:      true,
				Output:       reason,
				Mode:         mode,
				Model:        resp.Usage.ModelUsed,
				PromptTokens: resp.Usage.PromptTokens,
				OutputTokens: resp.Usage.OutputTokens,
				LatencyMs:    callMs,
			})
			continue
		}

		// 3. Guardrail check for sensitive / destructive actions (including run_sequence sub-actions)
		if req.RequireConfirm {
			if risky, reason := CheckGuardrail(act); risky {
				confirmID := randomID()
				ch := make(chan bool, 1)
				o.mu.Lock()
				o.confirmWait[confirmID] = ch
				o.mu.Unlock()

				o.arbiter.SetWaitingConfirm(taskID, true)
				sink("ai.status", protocol.AIStatusPayload{
					TaskID:  taskID,
					State:   "CONFIRM",
					Message: "Aguardando sua aprovação...",
					Step:    step,
					MaxStep: maxSteps,
					Mode:    mode,
				})
				sink("ai.confirm_required", protocol.AIConfirmRequiredPayload{
					TaskID:    taskID,
					ConfirmID: confirmID,
					Action:    act.Name,
					Command:   act.Command,
					Reason:    reason,
				})

				var approved bool
				select {
				case approved = <-ch:
				case <-ctx.Done():
					return
				case <-time.After(90 * time.Second):
					approved = false
				}
				o.arbiter.SetWaitingConfirm(taskID, false)

				if !approved {
					history = append(history, StepRecord{
						Step:    step,
						Thought: resp.Thought,
						Action:  act,
						Result:  "Usuário recusou a execução deste comando.",
						Success: false,
					})
					sink("ai.step_done", protocol.AIStepDonePayload{
						TaskID:       taskID,
						Step:         step,
						Action:       act.Name,
						Success:      false,
						Output:       "Ação recusada pelo usuário",
						Mode:         mode,
						Model:        resp.Usage.ModelUsed,
						PromptTokens: resp.Usage.PromptTokens,
						OutputTokens: resp.Usage.OutputTokens,
						LatencyMs:    callMs,
					})
					continue
				}
			}
		}

		// 4. Emit preview + normalized target point for Android overlay click halo + desktop ripple
		preview := protocol.AIStepPreviewPayload{
			TaskID:      taskID,
			Step:        step,
			Action:      act.Name,
			Description: formatActionLabel(act),
			Thought:     resp.Thought,
		}
		var rippleX, rippleY int
		var hasRipple bool

		if act.Name == "click_element" {
			if el, ok := findUIElement(sysInfo.Elements, act.ElementID); ok {
				rx, ry := normalizeScreenPoint(el.X, el.Y, b)
				preview.HasPoint = true
				preview.XNorm = rx
				preview.YNorm = ry
				rippleX, rippleY, hasRipple = el.X, el.Y, true
			}
		} else if hasPoint(act.Name) {
			sx, sy, rx, ry := o.mapActionCoords(act.X, act.Y, snapW, snapH)
			preview.HasPoint = true
			preview.XNorm = rx
			preview.YNorm = ry
			rippleX, rippleY, hasRipple = sx, sy, true
		}

		if o.overlay != nil {
			o.overlay.SetState(overlay.StateAIActing, "AnyDask AI · "+preview.Description)
		}
		sink("ai.status", protocol.AIStatusPayload{
			TaskID:  taskID,
			State:   "ACTING",
			Message: preview.Description,
			Step:    step,
			MaxStep: maxSteps,
			Mode:    mode,
		})
		sink("ai.step_preview", preview)

		// Small visual lead-in so user sees the target halo & liquid ripple before the click lands
		if hasRipple {
			if o.overlay != nil {
				o.overlay.TriggerRipple(rippleX, rippleY, true)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(110 * time.Millisecond):
			}
		}

		// 5. Execute action (or batched sequence) through InputArbiter / Shell
		outStr, execErr := o.executeAction(ctx, taskID, act, sysInfo.Elements, snapW, snapH, b, sink, step)
		if ctx.Err() != nil {
			return
		}
		success := execErr == nil
		if execErr != nil {
			outStr = execErr.Error()
			// Auto-escalate to Vision on next step whenever an action fails in text mode
			forceVisionNextStep = true
		}

		// Auto-escalate to Vision if the model repeats the exact same text-mode action consecutively
		sig := actionSignature(act)
		if sig != "" && sig == lastActionSig && !needVision {
			forceVisionNextStep = true
		}
		lastActionSig = sig

		history = append(history, StepRecord{
			Step:    step,
			Thought: resp.Thought,
			Action:  act,
			Result:  outStr,
			Success: success,
		})

		sink("ai.step_done", protocol.AIStepDonePayload{
			TaskID:       taskID,
			Step:         step,
			Action:       act.Name,
			Success:      success,
			Output:       outStr,
			Mode:         mode,
			Model:        resp.Usage.ModelUsed,
			PromptTokens: resp.Usage.PromptTokens,
			OutputTokens: resp.Usage.OutputTokens,
			LatencyMs:    callMs,
		})

		// Allow UI animations / window focus transitions to settle before inspecting next state
		settle := settleDelayFor(act.Name)
		select {
		case <-ctx.Done():
			return
		case <-time.After(settle):
		}
	}

	sink("ai.status", protocol.AIStatusPayload{
		TaskID:      taskID,
		State:       "COMPLETED",
		Message:     fmt.Sprintf("Limite de %d passos atingido. Controle devolvido.", maxSteps),
		Step:        maxSteps,
		MaxStep:     maxSteps,
		TotalTokens: totalPromptTokens + totalOutputTokens,
	})
}

func settleDelayFor(actionName string) time.Duration {
	switch actionName {
	case "wait":
		return 50 * time.Millisecond
	case "shell_exec", "type_text", "hotkey":
		return 240 * time.Millisecond
	case "run_sequence":
		return 340 * time.Millisecond
	default:
		return 380 * time.Millisecond
	}
}

// asksForVisualInspection returns true when Step 1 explicitly asks to inspect visual content on screen.
func asksForVisualInspection(prompt string) bool {
	p := strings.ToLower(strings.TrimSpace(prompt))
	if p == "" {
		return false
	}
	visualCues := []string{
		"na tela", "da tela", "a tela",
		"explica", "explique", "descrev",
		"erro vis", "o que tem", "o que está", "o que esta",
		"olh", "veja", "imagem", "foto", "print", "screenshot",
		"cor ", "cores", "layout", "design", "aparecendo", "mostrando",
	}
	for _, cue := range visualCues {
		if strings.Contains(p, cue) {
			return true
		}
	}
	return false
}

func actionSignature(act Action) string {
	switch act.Name {
	case "focus_window":
		return "focus:" + strings.ToLower(strings.TrimSpace(act.TitleContains))
	case "click_element":
		return fmt.Sprintf("el:%d:%v", act.ElementID, act.DoubleClick)
	case "left_click", "double_click", "right_click":
		return fmt.Sprintf("%s:%d:%d", act.Name, act.X/10, act.Y/10)
	case "hotkey":
		return "key:" + strings.ToLower(strings.Join(act.Keys, "+"))
	case "type_text":
		return "type:" + act.Text
	default:
		return ""
	}
}

func findUIElement(elements []osctx.UIElement, id int) (osctx.UIElement, bool) {
	for _, el := range elements {
		if el.ID == id {
			return el, true
		}
	}
	return osctx.UIElement{}, false
}

func normalizeScreenPoint(sx, sy int, b input.ScreenBounds) (float64, float64) {
	if b.Width <= 0 || b.Height <= 0 {
		return 0.5, 0.5
	}
	rx := float64(sx-b.X) / float64(b.Width)
	ry := float64(sy-b.Y) / float64(b.Height)
	if rx < 0 {
		rx = 0
	} else if rx > 1 {
		rx = 1
	}
	if ry < 0 {
		ry = 0
	} else if ry > 1 {
		ry = 1
	}
	return rx, ry
}

// mapActionCoords converts canonical 0..1000 coordinates to exact OS screen coordinates
// (with safe fallback if a provider ever sends raw image pixels > 1000).
func (o *Orchestrator) mapActionCoords(x, y, imgW, imgH int) (int, int, float64, float64) {
	if x > 1000 || y > 1000 {
		return o.arbiter.MapImageCoords(x, y, imgW, imgH)
	}
	return o.arbiter.MapNorm1000(x, y)
}

func (o *Orchestrator) executeAction(
	ctx context.Context,
	taskID string,
	act Action,
	elements []osctx.UIElement,
	imgW, imgH int,
	bounds input.ScreenBounds,
	sink EventSink,
	step int,
) (string, error) {
	if act.Name == "run_sequence" {
		return o.executeSequence(ctx, taskID, act.Actions, elements, imgW, imgH, bounds, sink, step)
	}
	return o.executeSingleAction(ctx, taskID, act, elements, imgW, imgH)
}

func (o *Orchestrator) executeSequence(
	ctx context.Context,
	taskID string,
	subs []Action,
	elements []osctx.UIElement,
	imgW, imgH int,
	bounds input.ScreenBounds,
	sink EventSink,
	step int,
) (string, error) {
	if len(subs) == 0 {
		return "", errors.New("sequência vazia")
	}
	if len(subs) > 5 {
		subs = subs[:5]
	}

	results := make([]string, 0, len(subs))
	windowChanged := false

	for i, sub := range subs {
		// Honor Kill Switch immediately (<10ms) between every sub-action
		if ctx.Err() != nil {
			return strings.Join(results, " -> "), ctx.Err()
		}
		if sub.Name == "click_element" && windowChanged {
			results = append(results, "parou para ler novos elementos da janela focada")
			break
		}

		// Visual ripple + halo for sub-action clicks
		if sub.Name == "click_element" {
			if el, ok := findUIElement(elements, sub.ElementID); ok {
				if o.overlay != nil {
					o.overlay.TriggerRipple(el.X, el.Y, true)
				}
				if sink != nil {
					rx, ry := normalizeScreenPoint(el.X, el.Y, bounds)
					sink("ai.step_preview", protocol.AIStepPreviewPayload{
						TaskID:      taskID,
						Step:        step,
						Action:      sub.Name,
						Description: fmt.Sprintf("Clicando em %q", el.Name),
						HasPoint:    true,
						XNorm:       rx,
						YNorm:       ry,
					})
				}
			}
		} else if hasPoint(sub.Name) {
			sx, sy, rx, ry := o.mapActionCoords(sub.X, sub.Y, imgW, imgH)
			if o.overlay != nil {
				o.overlay.TriggerRipple(sx, sy, true)
			}
			if sink != nil {
				sink("ai.step_preview", protocol.AIStepPreviewPayload{
					TaskID:      taskID,
					Step:        step,
					Action:      sub.Name,
					Description: formatActionLabel(sub),
					HasPoint:    true,
					XNorm:       rx,
					YNorm:       ry,
				})
			}
		}

		out, err := o.executeSingleAction(ctx, taskID, sub, elements, imgW, imgH)
		if err != nil {
			results = append(results, fmt.Sprintf("falha em %s: %v", sub.Name, err))
			return strings.Join(results, " -> "), fmt.Errorf("sequência interrompida (%d/%d): %s", i+1, len(subs), strings.Join(results, " -> "))
		}
		results = append(results, out)
		if sub.Name == "focus_window" {
			windowChanged = true
		}

		// Brief settle between sub-actions unless this was the last one or a wait
		if i < len(subs)-1 && sub.Name != "wait" {
			gap := 180 * time.Millisecond
			if sub.Name == "focus_window" {
				gap = 280 * time.Millisecond
			}
			select {
			case <-ctx.Done():
				return strings.Join(results, " -> "), ctx.Err()
			case <-time.After(gap):
			}
		}
	}

	return fmt.Sprintf("Sequência (%d/%d): %s", len(results), len(subs), strings.Join(results, " -> ")), nil
}

func (o *Orchestrator) executeSingleAction(ctx context.Context, taskID string, act Action, elements []osctx.UIElement, imgW, imgH int) (string, error) {
	switch act.Name {
	case "focus_window":
		title, err := osctx.FocusWindow(act.TitleContains)
		if err != nil {
			return "", err
		}
		return "Janela focada: " + title, nil

	case "click_element":
		el, ok := findUIElement(elements, act.ElementID)
		if !ok {
			return "", fmt.Errorf("elemento #%d não encontrado na janela atual", act.ElementID)
		}
		btnAction := protocol.MouseActionClick
		label := "Clicou em"
		if act.DoubleClick {
			btnAction = protocol.MouseActionDblClick
			label = "Duplo clique em"
		}
		err := o.arbiter.ExecuteAI(taskID, func(inj input.Injector) error {
			if err := inj.MoveAbsolute(el.X, el.Y); err != nil {
				return err
			}
			time.Sleep(45 * time.Millisecond)
			return inj.MouseButton(protocol.MouseBtnLeft, btnAction)
		})
		return fmt.Sprintf("%s [%d] %s %q (%d,%d)", label, el.ID, el.Type, el.Name, el.X, el.Y), err

	case "left_click":
		sx, sy, _, _ := o.mapActionCoords(act.X, act.Y, imgW, imgH)
		err := o.arbiter.ExecuteAI(taskID, func(inj input.Injector) error {
			if err := inj.MoveAbsolute(sx, sy); err != nil {
				return err
			}
			time.Sleep(50 * time.Millisecond)
			return inj.MouseButton(protocol.MouseBtnLeft, protocol.MouseActionClick)
		})
		return fmt.Sprintf("Clique esquerdo em (%d,%d)", sx, sy), err

	case "double_click":
		sx, sy, _, _ := o.mapActionCoords(act.X, act.Y, imgW, imgH)
		err := o.arbiter.ExecuteAI(taskID, func(inj input.Injector) error {
			if err := inj.MoveAbsolute(sx, sy); err != nil {
				return err
			}
			time.Sleep(50 * time.Millisecond)
			return inj.MouseButton(protocol.MouseBtnLeft, protocol.MouseActionDblClick)
		})
		return fmt.Sprintf("Duplo clique em (%d,%d)", sx, sy), err

	case "right_click":
		sx, sy, _, _ := o.mapActionCoords(act.X, act.Y, imgW, imgH)
		err := o.arbiter.ExecuteAI(taskID, func(inj input.Injector) error {
			if err := inj.MoveAbsolute(sx, sy); err != nil {
				return err
			}
			time.Sleep(50 * time.Millisecond)
			return inj.MouseButton(protocol.MouseBtnRight, protocol.MouseActionClick)
		})
		return fmt.Sprintf("Clique direito em (%d,%d)", sx, sy), err

	case "drag":
		sx1, sy1, _, _ := o.mapActionCoords(act.X, act.Y, imgW, imgH)
		sx2, sy2, _, _ := o.mapActionCoords(act.EndX, act.EndY, imgW, imgH)
		err := o.arbiter.ExecuteAI(taskID, func(inj input.Injector) error {
			return inj.Drag(sx1, sy1, sx2, sy2)
		})
		return fmt.Sprintf("Arrastou (%d,%d)->(%d,%d)", sx1, sy1, sx2, sy2), err

	case "scroll":
		sx, sy, _, _ := o.mapActionCoords(act.X, act.Y, imgW, imgH)
		err := o.arbiter.ExecuteAI(taskID, func(inj input.Injector) error {
			_ = inj.MoveAbsolute(sx, sy)
			return inj.Scroll(act.DeltaX, act.DeltaY)
		})
		return fmt.Sprintf("Rolagem dy=%d", act.DeltaY), err

	case "type_text":
		err := o.arbiter.ExecuteAI(taskID, func(inj input.Injector) error {
			return inj.TypeText(act.Text)
		})
		return "Texto digitado", err

	case "hotkey":
		err := o.arbiter.ExecuteAI(taskID, func(inj input.Injector) error {
			return inj.Hotkey(act.Keys)
		})
		return "Atalho " + strings.Join(act.Keys, "+"), err

	case "shell_exec":
		out, err := osctx.ExecShell(ctx, act.Command)
		if out == "" && err == nil {
			out = "(sem saída)"
		}
		return out, err

	case "wait":
		sec := act.Seconds
		if sec <= 0 {
			sec = 0.5
		}
		if sec > 8 {
			sec = 8
		}
		select {
		case <-ctx.Done():
			return "cancelado", ctx.Err()
		case <-time.After(time.Duration(sec * float64(time.Second))):
			return fmt.Sprintf("Aguardou %.1fs", sec), nil
		}
	default:
		return "", fmt.Errorf("ação desconhecida: %s", act.Name)
	}
}

func hasPoint(actionName string) bool {
	switch actionName {
	case "left_click", "double_click", "right_click", "drag", "scroll":
		return true
	}
	return false
}

func formatActionLabel(act Action) string {
	if strings.TrimSpace(act.Reason) != "" {
		return act.Reason
	}
	switch act.Name {
	case "focus_window":
		return "Focando " + act.TitleContains + "..."
	case "click_element":
		return fmt.Sprintf("Clicando no elemento #%d...", act.ElementID)
	case "request_screenshot":
		return "Capturando tela para inspeção..."
	case "run_sequence":
		return fmt.Sprintf("Executando sequência (%d passos)...", len(act.Actions))
	case "left_click":
		return "Clicando na tela..."
	case "double_click":
		return "Duplo clique..."
	case "right_click":
		return "Abrindo menu..."
	case "type_text":
		return "Digitando texto..."
	case "hotkey":
		return "Atalho " + strings.Join(act.Keys, "+")
	case "shell_exec":
		return "Executando no terminal..."
	case "scroll":
		return "Rolando tela..."
	case "wait":
		return "Aguardando..."
	default:
		return act.Name
	}
}

func randomID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
