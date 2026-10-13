package lsp

import (
	"encoding/json"
	"reflect"
	"testing"

	"go.lsp.dev/protocol"
	"golang.org/x/tools/txtar"
)

func applyTokenEdits(data []uint32, edits []protocol.SemanticTokensEdit) []uint32 {
	out := append([]uint32{}, data...)
	for i := len(edits) - 1; i >= 0; i-- {
		e := edits[i]
		tail := append([]uint32{}, out[e.Start+e.DeleteCount:]...)
		out = append(append(out[:e.Start], e.Data...), tail...)
	}

	return out
}

func TestTokenEditsReproduceTarget(t *testing.T) {
	cases := [][2][]uint32{
		{{1, 2, 3, 4, 5}, {1, 2, 9, 4, 5}},
		{{1, 2, 3}, {1, 2, 3, 4, 5}},
		{{1, 2, 3, 4, 5}, {4, 5}},
		{{}, {1, 2}},
		{{7, 7}, {7, 7}},
	}

	for _, tc := range cases {
		if got := applyTokenEdits(tc[0], tokenEdits(tc[0], tc[1])); !reflect.DeepEqual(got, tc[1]) && !(len(got) == 0 && len(tc[1]) == 0) {
			t.Errorf("%v -> %v: got %v", tc[0], tc[1], got)
		}
	}
}

func TestSemanticTokensDeltaMatchesFullResult(t *testing.T) {
	env := newMarkerEnv(t, txtar.Parse([]byte(`-- main.sova --
on shared

func main() {
    let a = 1
    print(a)
}
`)))
	doc := env.uri("main.sova")
	var first protocol.SemanticTokens
	if _, err := env.client.Call(env.ctx, protocol.MethodSemanticTokensFull, &protocol.SemanticTokensParams{TextDocument: protocol.TextDocumentIdentifier{URI: doc}}, &first); err != nil || first.ResultID == "" {
		t.Fatalf("full: %v (result id %q)", err, first.ResultID)
	}

	changed := "on shared\n\nfunc helper(): int {\n    return 2\n}\n\nfunc main() {\n    let a = helper()\n    print(a)\n}\n"
	_ = env.client.Notify(env.ctx, protocol.MethodTextDocumentDidChange, &protocol.DidChangeTextDocumentParams{
		TextDocument:   protocol.VersionedTextDocumentIdentifier{TextDocumentIdentifier: protocol.TextDocumentIdentifier{URI: doc}, Version: 2},
		ContentChanges: []protocol.TextDocumentContentChangeEvent{{Text: changed}},
	})
	env.barrier()

	var raw json.RawMessage
	params := &protocol.SemanticTokensDeltaParams{TextDocument: protocol.TextDocumentIdentifier{URI: doc}, PreviousResultID: first.ResultID}
	if _, err := env.client.Call(env.ctx, protocol.MethodSemanticTokensFullDelta, params, &raw); err != nil {
		t.Fatal(err)
	}

	var delta protocol.SemanticTokensDelta
	if err := json.Unmarshal(raw, &delta); err != nil || delta.Edits == nil {
		t.Fatalf("expected a delta response, got %s", raw)
	}

	var fresh protocol.SemanticTokens
	if _, err := env.client.Call(env.ctx, protocol.MethodSemanticTokensFull, &protocol.SemanticTokensParams{TextDocument: protocol.TextDocumentIdentifier{URI: doc}}, &fresh); err != nil {
		t.Fatal(err)
	}

	if got := applyTokenEdits(first.Data, delta.Edits); !reflect.DeepEqual(got, fresh.Data) {
		t.Fatalf("delta does not reproduce the full result:\ngot  %v\nwant %v", got, fresh.Data)
	}
}
