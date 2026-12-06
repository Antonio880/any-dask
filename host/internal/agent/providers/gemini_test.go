package providers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anydask/host/internal/agent"
	"github.com/anydask/host/internal/osctx"
)

func TestNewGeminiDefaults(t *testing.T) {
	p := NewGemini("key", "gemini-2.5-flash", "")
	if p.Model != "gemini-3-flash-preview" {
		t.Fatalf("expected legacy model upgrade, got %q", p.Model)
	}
	if p.BaseURL != "https://generativelanguage.googleapis.com" {
		t.Fatalf("unexpected default base URL: %q", p.BaseURL)
	}
}

func TestGeminiLiveHybridSchema(t *testing.T) {
	if os.Getenv("ANYDASK_LIVE_TEST") != "1" {
		t.Skip("set ANYDASK_LIVE_TEST=1 to run live Gemini API verification")
	}

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(home, ".anydask", "ai-config.json"))
	if err != nil {
		t.Fatalf("cannot read ~/.anydask/ai-config.json: %v", err)
	}
	raw = []byte(strings.TrimPrefix(string(raw), "\uFEFF"))
	var cfg struct {
		APIKey string `json:"api_key"`
		Model  string `json:"model"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil || cfg.APIKey == "" {
		t.Fatalf("missing api_key in ai-config.json")
	}

	p := NewGemini(cfg.APIKey, cfg.Model, "")

	// 1. Test fast Text + Accessibility turn (should route to gemini-3.1-flash-lite with 0 image tokens!)
	t0 := time.Now()
	resp1, err := p.NextAction(context.Background(), agent.TurnRequest{
		UserPrompt:   "vai na aba do navegador que tem youtube e despausa o video",
		HasImage:     false,
		EconomyMode:  true,
		OSName:       "windows",
		ActiveWindow: "GitHub - Google Chrome",
		OpenWindows:  []string{"GitHub - Google Chrome", "Visual Studio Code"},
		Elements: []osctx.UIElement{
			{ID: 1, Type: "TabItem", Name: "GitHub - AnyDask", X: 140, Y: 18},
			{ID: 2, Type: "TabItem", Name: "Lo-Fi Radio - YouTube", X: 360, Y: 18},
			{ID: 3, Type: "Edit", Name: "Barra de endereços e de pesquisa", X: 500, Y: 56},
			{ID: 4, Type: "Button", Name: "Recarregar", X: 96, Y: 56},
		},
		Step:     1,
		MaxSteps: 18,
	})
	d1 := time.Since(t0).Milliseconds()
	if err != nil {
		t.Fatalf("text+a11y live call failed: %v", err)
	}
	t.Logf("TEXT+A11Y: model=%s latency=%dms tokens=%d+%d action=%s el=%d seq=%d reason=%q",
		resp1.Usage.ModelUsed, d1, resp1.Usage.PromptTokens, resp1.Usage.OutputTokens,
		resp1.Action.Name, resp1.Action.ElementID, len(resp1.Action.Actions), resp1.Action.Reason)
	if resp1.Usage.PromptTokens == 0 {
		t.Fatalf("expected non-zero prompt token count from usageMetadata")
	}

	// 2. Test Vision + Accessibility turn (should route to gemini-3-flash-preview with thinkingLevel=low)
	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	for y := 0; y < 180; y++ {
		for x := 0; x < 320; x++ {
			img.Set(x, y, color.RGBA{20, 24, 34, 255})
		}
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 75})
	b64 := base64.StdEncoding.EncodeToString(buf.Bytes())

	t1 := time.Now()
	resp2, err := p.NextAction(context.Background(), agent.TurnRequest{
		UserPrompt:    "explica o que esta na tela",
		HasImage:      true,
		EconomyMode:   true,
		ScreenshotB64: b64,
		ImageWidth:    320,
		ImageHeight:   180,
		ScreenWidth:   1920,
		ScreenHeight:  1080,
		OSName:        "windows",
		ActiveWindow:  "Google Chrome",
		OpenWindows:   []string{"Google Chrome"},
		Elements: []osctx.UIElement{
			{ID: 1, Type: "TabItem", Name: "YouTube", X: 200, Y: 20},
		},
		Step:     1,
		MaxSteps: 18,
	})
	d2 := time.Since(t1).Milliseconds()
	if err != nil {
		t.Fatalf("vision+a11y live call failed: %v", err)
	}
	t.Logf("VISION+A11Y: model=%s latency=%dms tokens=%d+%d action=%s reason=%q summary=%q",
		resp2.Usage.ModelUsed, d2, resp2.Usage.PromptTokens, resp2.Usage.OutputTokens,
		resp2.Action.Name, resp2.Action.Reason, resp2.Action.Summary)
}
