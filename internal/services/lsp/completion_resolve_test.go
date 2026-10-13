package lsp

import (
	"fmt"
	"strings"
	"testing"

	"go.lsp.dev/protocol"
	"golang.org/x/tools/txtar"
)

func TestCompletionResolveFillsDocumentation(t *testing.T) {
	env := newMarkerEnv(t, txtar.Parse([]byte(`-- main.sova --
on shared

/// Doubles the given number.
func double(n: int): int {
    return n * 2
}

func main() {
    print(double(2))
}
`)))
	params := &protocol.CompletionParams{TextDocumentPositionParams: protocol.TextDocumentPositionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: env.uri("main.sova")},
		Position:     protocol.Position{Line: 8, Character: 10},
	}}

	var list protocol.CompletionList
	if _, err := env.client.Call(env.ctx, protocol.MethodTextDocumentCompletion, params, &list); err != nil {
		t.Fatal(err)
	}

	for _, item := range list.Items {
		if item.Label != "double" {
			continue
		}

		if item.Documentation != nil {
			t.Fatalf("documentation should be deferred to resolve, got %v", item.Documentation)
		}

		var resolved protocol.CompletionItem
		if _, err := env.client.Call(env.ctx, protocol.MethodCompletionItemResolve, &item, &resolved); err != nil {
			t.Fatal(err)
		}

		if !strings.Contains(fmt.Sprint(resolved.Documentation), "Doubles the given number") {
			t.Fatalf("resolve did not restore documentation: %v", resolved.Documentation)
		}

		return
	}

	t.Fatal("no completion item for double")
}
