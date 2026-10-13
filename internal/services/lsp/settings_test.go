package lsp

import (
	"testing"
	"time"

	"go.lsp.dev/protocol"
	"golang.org/x/tools/txtar"
)

func TestSettingsApplyNestedSections(t *testing.T) {
	store := &settingsStore{current: defaultSettings()}
	got := store.apply(map[string]any{"sova": map[string]any{
		"inlayHints":  map[string]any{"types": false},
		"codeLens":    map[string]any{"wire": false},
		"diagnostics": map[string]any{"delay": float64(40), "unused": false},
	}})

	if got.InlayTypes || !got.InlayParameters || got.LensWire || !got.LensReferences || got.UnusedHints {
		t.Fatalf("unexpected toggles: %+v", got)
	}

	if got.DiagnosticsDelay != 40*time.Millisecond {
		t.Fatalf("delay = %v", got.DiagnosticsDelay)
	}

	again := store.apply(map[string]any{"inlayHints": map[string]any{"types": true}})
	if !again.InlayTypes || again.LensWire {
		t.Fatalf("unprefixed section not merged onto current settings: %+v", again)
	}
}

func TestDidChangeConfigurationDisablesTypeHints(t *testing.T) {
	env := newMarkerEnv(t, txtar.Parse([]byte(`-- main.sova --
on shared

func two(): int {
    return 2
}

func main() {
    let value = two()
    print(value)
}
`)))

	_ = env.client.Notify(env.ctx, protocol.MethodWorkspaceDidChangeConfiguration, &protocol.DidChangeConfigurationParams{
		Settings: map[string]any{"sova": map[string]any{"inlayHints": map[string]any{"types": false}}},
	})
	env.barrier()

	var hints []inlayHint
	params := &inlayHintParams{TextDocument: protocol.TextDocumentIdentifier{URI: env.uri("main.sova")}, Range: protocol.Range{End: protocol.Position{Line: 100}}}
	if _, err := env.client.Call(env.ctx, "textDocument/inlayHint", params, &hints); err != nil {
		t.Fatal(err)
	}

	for _, h := range hints {
		if h.Kind == inlayHintKindType {
			t.Fatalf("type hint %q still reported after disabling", h.Label)
		}
	}
}
