package lsp

import (
	"context"
	"encoding/json"

	"go.lsp.dev/protocol"
)

type extensionHandler func(ctx context.Context, params json.RawMessage) (any, error)

func extension[P any, R any](fn func(context.Context, *P) (R, error)) extensionHandler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var params P
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
		}

		return fn(ctx, &params)
	}
}

func (s *Server) extensions() map[string]extensionHandler {
	return map[string]extensionHandler{
		"textDocument/inlayHint":            extension(s.InlayHints),
		"textDocument/selectionRange":       extension(s.SelectionRanges),
		"textDocument/prepareTypeHierarchy": extension(s.PrepareTypeHierarchy),
		"typeHierarchy/supertypes":          extension(s.Supertypes),
		"typeHierarchy/subtypes":            extension(s.Subtypes),
		"textDocument/diagnostic":           extension(s.DocumentDiagnostics),
	}
}

var extensionCapabilities = map[string]any{
	"inlayHintProvider":      true,
	"selectionRangeProvider": true,
	"typeHierarchyProvider":  true,
}

func decorateInitializeResult(result any, extra map[string]any) any {
	raw, err := json.Marshal(result)
	if err != nil {
		return result
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return result
	}

	caps, _ := decoded["capabilities"].(map[string]any)
	if caps == nil {
		caps = map[string]any{}
		decoded["capabilities"] = caps
	}

	for key, value := range extra {
		caps[key] = value
	}

	return decoded
}

const (
	inlayHintKindType      = 1
	inlayHintKindParameter = 2
)

type inlayHintParams struct {
	TextDocument protocol.TextDocumentIdentifier `json:"textDocument"`
	Range        protocol.Range                  `json:"range"`
}

type inlayHint struct {
	Position     protocol.Position `json:"position"`
	Label        string            `json:"label"`
	Kind         int               `json:"kind,omitempty"`
	PaddingLeft  bool              `json:"paddingLeft,omitempty"`
	PaddingRight bool              `json:"paddingRight,omitempty"`
}

type selectionRangeParams struct {
	TextDocument protocol.TextDocumentIdentifier `json:"textDocument"`
	Positions    []protocol.Position             `json:"positions"`
}

type selectionRange struct {
	Range  protocol.Range  `json:"range"`
	Parent *selectionRange `json:"parent,omitempty"`
}

type typeHierarchyItem struct {
	Name           string               `json:"name"`
	Kind           protocol.SymbolKind  `json:"kind"`
	Detail         string               `json:"detail,omitempty"`
	URI            protocol.DocumentURI `json:"uri"`
	Range          protocol.Range       `json:"range"`
	SelectionRange protocol.Range       `json:"selectionRange"`
	Data           *typeHierarchyData   `json:"data,omitempty"`
}

type typeHierarchyData struct {
	Typ uint64 `json:"typ"`
}

type typeHierarchyParams struct {
	Item typeHierarchyItem `json:"item"`
}
