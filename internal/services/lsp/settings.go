package lsp

import (
	"context"
	"sync"
	"time"

	"go.lsp.dev/protocol"
	"go.uber.org/zap"
)

type Settings struct {
	InlayTypes       bool
	InlayParameters  bool
	LensReferences   bool
	LensWire         bool
	UnusedHints      bool
	DiagnosticsDelay time.Duration
}

func defaultSettings() Settings {
	return Settings{
		InlayTypes:       true,
		InlayParameters:  true,
		LensReferences:   true,
		LensWire:         true,
		UnusedHints:      true,
		DiagnosticsDelay: defaultDiagnosticsDelay,
	}
}

type settingsStore struct {
	mu      sync.RWMutex
	current Settings
}

func (st *settingsStore) get() Settings {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.current
}

func (st *settingsStore) apply(raw any) Settings {
	section, ok := raw.(map[string]any)
	if !ok {
		return st.get()
	}

	if nested, ok := section["sova"].(map[string]any); ok {
		section = nested
	}

	st.mu.Lock()
	defer st.mu.Unlock()
	next := st.current
	readBool(section, &next.InlayTypes, "inlayHints", "types")
	readBool(section, &next.InlayParameters, "inlayHints", "parameterNames")
	readBool(section, &next.LensReferences, "codeLens", "references")
	readBool(section, &next.LensWire, "codeLens", "wire")
	readBool(section, &next.UnusedHints, "diagnostics", "unused")
	if ms, ok := lookup(section, "diagnostics", "delay").(float64); ok && ms >= 0 {
		next.DiagnosticsDelay = time.Duration(ms) * time.Millisecond
	}

	st.current = next
	return next
}

func lookup(section map[string]any, path ...string) any {
	var current any = section
	for _, key := range path {
		m, ok := current.(map[string]any)
		if !ok {
			return nil
		}

		current = m[key]
	}

	return current
}

func readBool(section map[string]any, target *bool, path ...string) {
	if v, ok := lookup(section, path...).(bool); ok {
		*target = v
	}
}

func (s *Server) settings() Settings {
	if s.config == nil {
		return defaultSettings()
	}

	return s.config.get()
}

func (s *Server) applySettings(raw any) {
	next := s.config.apply(raw)
	s.diagMu.Lock()
	s.diagnosticsDelay = next.DiagnosticsDelay
	s.diagMu.Unlock()
}

func (s *Server) Initialized(ctx context.Context, params *protocol.InitializedParams) error {
	s.logger.Info("initialized")
	caps := s.session.ClientCapabilities()
	if caps.Workspace == nil || !caps.Workspace.Configuration {
		return nil
	}

	go s.pullConfiguration(context.Background())
	return nil
}

func (s *Server) pullConfiguration(ctx context.Context) {
	result, err := s.client.Configuration(ctx, &protocol.ConfigurationParams{Items: []protocol.ConfigurationItem{{Section: "sova"}}})
	if err != nil || len(result) == 0 {
		if err != nil {
			s.logger.Debug("workspace/configuration failed", zap.Error(err))
		}

		return
	}

	s.applySettings(result[0])
	s.refreshDiagnostics()
}

func (s *Server) DidChangeConfiguration(ctx context.Context, params *protocol.DidChangeConfigurationParams) error {
	if params != nil && params.Settings != nil {
		if section, ok := params.Settings.(map[string]any); ok && len(section) > 0 {
			s.applySettings(section)
			s.refreshDiagnostics()
			return nil
		}
	}

	caps := s.session.ClientCapabilities()
	if caps.Workspace != nil && caps.Workspace.Configuration {
		go s.pullConfiguration(context.Background())
	}

	return nil
}

func (s *Server) refreshDiagnostics() {
	if snap := s.session.Refresh(); snap != nil {
		s.scheduleDiagnostics(context.Background(), snap, "")
	}
}
