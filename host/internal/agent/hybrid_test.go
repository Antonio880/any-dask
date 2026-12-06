package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/anydask/host/internal/input"
	"github.com/anydask/host/internal/osctx"
	"github.com/anydask/host/internal/protocol"
)

type fakeInjector struct {
	clicks []string
}

func (f *fakeInjector) ScreenBounds() input.ScreenBounds {
	return input.ScreenBounds{X: 0, Y: 0, Width: 1920, Height: 1080}
}
func (f *fakeInjector) Displays() []protocol.DisplayInfo {
	return []protocol.DisplayInfo{{Index: 0, Name: "Main", Width: 1920, Height: 1080, Primary: true}}
}
func (f *fakeInjector) ActiveDisplay() int { return 0 }
func (f *fakeInjector) SetActiveDisplay(index int) protocol.DisplayInfo {
	return f.Displays()[0]
}
func (f *fakeInjector) MoveRelative(dx, dy int) error         { return nil }
func (f *fakeInjector) MoveAbsolute(x, y int) error           { return nil }
func (f *fakeInjector) MouseButton(button, action uint8) error { f.clicks = append(f.clicks, "click"); return nil }
func (f *fakeInjector) Scroll(dx, dy int) error               { return nil }
func (f *fakeInjector) Drag(x1, y1, x2, y2 int) error         { return nil }
func (f *fakeInjector) KeyEvent(key, action string, modifiers []string) error { return nil }
func (f *fakeInjector) TypeText(text string) error            { f.clicks = append(f.clicks, "type:"+text); return nil }
func (f *fakeInjector) Hotkey(keys []string) error            { f.clicks = append(f.clicks, "key:"+strings.Join(keys, "+")); return nil }

func TestFormatUIElements(t *testing.T) {
	if got := FormatUIElements(nil); got != "" {
		t.Fatalf("expected empty string, got %q", got)
	}
	els := []osctx.UIElement{
		{ID: 1, Type: "TabItem", Name: "YouTube - Video", X: 300, Y: 20},
		{ID: 2, Type: "Button", Name: "Reproduzir (k)", X: 640, Y: 540},
	}
	got := FormatUIElements(els)
	if !strings.Contains(got, `[1] TabItem "YouTube - Video"`) || !strings.Contains(got, `[2] Button "Reproduzir (k)"`) {
		t.Fatalf("unexpected formatted elements:\n%s", got)
	}
}

func TestCanonicalToolDefsFor(t *testing.T) {
	hasTool := func(defs []map[string]any, name string) bool {
		for _, d := range defs {
			if d["name"] == name {
				return true
			}
		}
		return false
	}

	// Text + A11y mode: must expose click_element & request_screenshot, must NOT expose blind left_click
	textDefs := CanonicalToolDefsFor(false, true, false)
	if !hasTool(textDefs, "click_element") || !hasTool(textDefs, "request_screenshot") || !hasTool(textDefs, "run_sequence") {
		t.Fatalf("missing expected tools in text+a11y mode")
	}
	if hasTool(textDefs, "left_click") {
		t.Fatalf("left_click should be omitted when HasImage is false")
	}

	// Vision + A11y mode: must expose left_click & click_element, must NOT expose request_screenshot
	visDefs := CanonicalToolDefsFor(true, true, false)
	if !hasTool(visDefs, "left_click") || !hasTool(visDefs, "click_element") {
		t.Fatalf("missing expected tools in vision+a11y mode")
	}
	if hasTool(visDefs, "request_screenshot") {
		t.Fatalf("request_screenshot should be omitted when HasImage is true")
	}

	// Vision only (no A11y elements): must NOT expose click_element
	visOnlyDefs := CanonicalToolDefsFor(true, false, false)
	if hasTool(visOnlyDefs, "click_element") {
		t.Fatalf("click_element should be omitted when no A11y elements exist")
	}
}

func TestAsksForVisualInspection(t *testing.T) {
	if asksForVisualInspection("vai na aba do navegador que tem youtube e despausa o video") {
		t.Fatalf("YouTube navigation should start in fast Accessibility mode, not force vision upfront")
	}
	if asksForVisualInspection("abra o terminal e rode git status") {
		t.Fatalf("Terminal task should start in fast Accessibility mode")
	}
	if !asksForVisualInspection("Analise o que está na tela e me diga se há algum erro") {
		t.Fatalf("Explicit screen description request must trigger vision on Step 1")
	}
	if !asksForVisualInspection("Corrija o erro visível e rode os testes") {
		t.Fatalf("Visible error request must trigger vision on Step 1")
	}
}

func TestCheckGuardrailNestedSequence(t *testing.T) {
	act := Action{
		Name: "run_sequence",
		Actions: []Action{
			{Name: "wait", Seconds: 0.1},
			{Name: "shell_exec", Command: "rm -rf /tmp/important"},
		},
	}
	risky, _ := CheckGuardrail(act)
	if !risky {
		t.Fatalf("expected nested destructive shell_exec inside run_sequence to trigger guardrail")
	}
}

func TestExecuteSequenceClickElementAndCancel(t *testing.T) {
	inj := &fakeInjector{}
	arb := input.NewArbiter(inj)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := arb.AcquireAI("task1", cancel); err != nil {
		t.Fatal(err)
	}
	defer arb.ReleaseAI("task1")

	orch := NewOrchestrator(arb, nil, nil)
	els := []osctx.UIElement{
		{ID: 4, Type: "Button", Name: "Buscar", X: 500, Y: 100},
	}
	out, err := orch.executeSequence(ctx, "task1", []Action{
		{Name: "click_element", ElementID: 4},
		{Name: "type_text", Text: "lofi"},
		{Name: "hotkey", Keys: []string{"Enter"}},
	}, els, 1920, 1080, inj.ScreenBounds(), nil, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "Sequência (3/3)") || len(inj.clicks) != 3 {
		t.Fatalf("unexpected sequence output=%q clicks=%v", out, inj.clicks)
	}

	// Verify immediate Kill Switch cancellation before executing sequence
	cancel()
	_, err = orch.executeSequence(ctx, "task1", []Action{
		{Name: "hotkey", Keys: []string{"Space"}},
	}, els, 1920, 1080, inj.ScreenBounds(), nil, 2)
	if err == nil {
		t.Fatalf("expected context canceled error when Kill Switch aborted")
	}
}
