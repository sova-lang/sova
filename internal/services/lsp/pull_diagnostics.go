package lsp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"go.lsp.dev/protocol"
)

type documentDiagnosticParams struct {
	TextDocument     protocol.TextDocumentIdentifier `json:"textDocument"`
	PreviousResultID string                          `json:"previousResultId,omitempty"`
}

type documentDiagnosticReport struct {
	Kind     string                `json:"kind"`
	ResultID string                `json:"resultId,omitempty"`
	Items    []protocol.Diagnostic `json:"items,omitempty"`
}

func (s *Server) DocumentDiagnostics(ctx context.Context, params *documentDiagnosticParams) (*documentDiagnosticReport, error) {
	snap, release := s.session.Acquire()
	defer release()
	if snap == nil {
		return &documentDiagnosticReport{Kind: "full", Items: []protocol.Diagnostic{}}, nil
	}

	c, diags, err := snap.Compile(s.compileSnapshot)
	if err != nil {
		return nil, err
	}

	items := s.diagnosticsByURI(snap, c, diags)[params.TextDocument.URI]
	if items == nil {
		items = []protocol.Diagnostic{}
	}

	encoded, _ := json.Marshal(items)
	sum := sha256.Sum256(encoded)
	id := hex.EncodeToString(sum[:8])
	if params.PreviousResultID == id {
		return &documentDiagnosticReport{Kind: "unchanged", ResultID: id}, nil
	}

	return &documentDiagnosticReport{Kind: "full", ResultID: id, Items: items}, nil
}

func (s *Server) noteInitializeParams(raw json.RawMessage) {
	var params struct {
		Capabilities struct {
			TextDocument struct {
				Diagnostic *json.RawMessage `json:"diagnostic"`
			} `json:"textDocument"`
			Workspace struct {
				Diagnostics struct {
					RefreshSupport bool `json:"refreshSupport"`
				} `json:"diagnostics"`
			} `json:"workspace"`
		} `json:"capabilities"`
	}

	if err := json.Unmarshal(raw, &params); err != nil {
		return
	}

	s.pullDiagnostics.Store(params.Capabilities.TextDocument.Diagnostic != nil)
	s.diagnosticRefresh.Store(params.Capabilities.Workspace.Diagnostics.RefreshSupport)
}

func (s *Server) initializeCapabilities() map[string]any {
	caps := map[string]any{}
	for key, value := range extensionCapabilities {
		caps[key] = value
	}

	if s.pullDiagnostics.Load() {
		caps["diagnosticProvider"] = map[string]any{"interFileDependencies": true, "workspaceDiagnostics": false}
	}

	return caps
}
