package lsp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"
	"go.uber.org/zap"

	"sova/internal/diag"
	"sova/internal/services/compiler"
	"sova/internal/services/loader"
)

func (s *Server) scheduleDiagnostics(ctx context.Context, snap *Snapshot, changed uri.URI) {
	go func() {
		if changed != "" {
			s.publishParseDiagnostics(ctx, snap, changed)
		}

		s.diagMu.Lock()
		delay := s.diagnosticsDelay
		s.diagMu.Unlock()
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-snap.Context().Done():
			return
		}

		s.runDiagnostics(ctx, snap)
	}()
}

func (s *Server) publishParseDiagnostics(ctx context.Context, snap *Snapshot, u uri.URI) {
	if s.pullDiagnostics.Load() {
		return
	}

	text, ok := snap.overlays[u]
	if !ok {
		return
	}

	path := uriToPath(u)
	if path == "" {
		return
	}

	c := compiler.New()
	c.ParseCache = s.parseCache
	c.AddSource(path, text)
	mapper := NewMapper(text)
	var items []protocol.Diagnostic
	for _, d := range c.Diag.Diagnostics() {
		if d.Level == diag.LevelError && d.S.File != "" {
			items = append(items, toLSPDiagnostic(mapper, d))
		}
	}

	if len(items) == 0 || s.session.Snapshot() != snap {
		return
	}

	s.diagMu.Lock()
	if s.publishedURIs == nil {
		s.publishedURIs = map[string]struct{}{}
	}

	s.publishedURIs[string(u)] = struct{}{}
	s.diagMu.Unlock()

	params := &protocol.PublishDiagnosticsParams{
		URI:         u,
		Version:     uint32(s.session.OverlayVersion(u)),
		Diagnostics: items,
	}

	if err := s.client.PublishDiagnostics(ctx, params); err != nil {
		s.logger.Warn("publishDiagnostics failed", zap.Error(err), zap.String("uri", string(u)))
	}
}

func (s *Server) runDiagnostics(ctx context.Context, snap *Snapshot) {
	if s.session.Snapshot() != snap {
		return
	}

	var progress *progressReporter
	if s.workspaceLoaded.CompareAndSwap(false, true) {
		progress = s.beginProgress(ctx, "Sova: loading workspace")
	}

	loaded, diags, err := snap.Compile(s.compileSnapshot)
	if loaded != nil {
		progress.end(ctx, fmt.Sprintf("%d packages", len(loaded.Packages)))
	} else {
		progress.end(ctx, "")
	}

	if err != nil {
		if snap.Context().Err() == nil {
			s.logger.Warn("compile snapshot failed", zap.Error(err))
		}

		return
	}

	if s.session.Snapshot() != snap {
		return
	}

	c, _, _ := snap.Compile(s.compileSnapshot)
	byURI := s.diagnosticsByURI(snap, c, diags)
	pull := s.pullDiagnostics.Load()
	if pull {
		for u := range snap.overlays {
			byURI[u] = nil
		}
	}

	s.diagMu.Lock()
	if s.publishedURIs == nil {
		s.publishedURIs = map[string]struct{}{}
	}

	for prev := range s.publishedURIs {
		u := uri.URI(prev)
		if _, ok := byURI[u]; !ok {
			byURI[u] = nil
		}
	}

	nextPublished := make(map[string]struct{}, len(byURI))
	for u, items := range byURI {
		if len(items) > 0 {
			nextPublished[string(u)] = struct{}{}
		}
	}

	s.publishedURIs = nextPublished
	s.diagMu.Unlock()

	for u, items := range byURI {
		if items == nil {
			items = []protocol.Diagnostic{}
		}

		params := &protocol.PublishDiagnosticsParams{
			URI:         u,
			Version:     uint32(s.session.OverlayVersion(u)),
			Diagnostics: items,
		}

		if err := s.client.PublishDiagnostics(ctx, params); err != nil {
			s.logger.Warn("publishDiagnostics failed", zap.Error(err), zap.String("uri", string(u)))
		}
	}

	if pull && s.diagnosticRefresh.Load() {
		go func() { _, _ = s.conn.Call(context.Background(), "workspace/diagnostic/refresh", nil, nil) }()
	}

	if s.diagnosticsDone != nil {
		s.diagnosticsDone(snap.ID)
	}
}

func (s *Server) diagnosticsByURI(snap *Snapshot, c *compiler.CompilerContext, diags []diag.Diagnostic) map[uri.URI][]protocol.Diagnostic {
	root := uriToPath(snap.Root)
	if root == "" {
		root = "."
	}

	byURI := s.bucketDiagnosticsByURI(c, root, diags)
	for u := range snap.overlays {
		if _, ok := byURI[u]; !ok {
			byURI[u] = nil
		}
	}

	if c == nil {
		return byURI
	}

	for u := range byURI {
		_, file, _ := lookupFileByURI(c, u)
		if file == nil {
			continue
		}

		if extra := cssClassDiagnostics(c, file); len(extra) > 0 {
			byURI[u] = append(byURI[u], extra...)
		}

		if s.settings().UnusedHints && !hasErrorDiagnostic(byURI[u]) {
			byURI[u] = append(byURI[u], unusedDiagnostics(c, file, filenameForHir(c, file))...)
		}
	}

	return byURI
}

type lspBuildConfig struct {
	root string
}

func (c lspBuildConfig) OutputDirectory() string { return ".output" }

func (c lspBuildConfig) OutputBaseName() string { return "output" }

func (c lspBuildConfig) SourceDirectory() string { return c.root }

func (c lspBuildConfig) SCSSCommandValue() string { return "" }

func (c lspBuildConfig) SCSSDisabledValue() bool { return false }

func (s *Server) compileSnapshot(snap *Snapshot) (retCtx *compiler.CompilerContext, retDiags []diag.Diagnostic, retErr error) {
	root := uriToPath(snap.Root)
	if root == "" {
		root = "."
	}

	c := compiler.New()
	c.SetContext(snap.Context())
	if s.parseCache != nil {
		s.parseCache.Sweep()
		c.ParseCache = s.parseCache
	}

	c.SetBuildConfig("build_config", lspBuildConfig{root: root})
	if root != "" {

		realLoader := loader.New(root)
		c.Loader = func(cc *compiler.CompilerContext, pkgPath string) error {
			if compiler.IsStdImport(pkgPath) {
				return nil
			}

			return realLoader(cc, pkgPath)
		}
	}

	defer func() {
		if r := recover(); r != nil {
			installMapperCache(c)
			installXrefCache(c)
			retCtx = c
			retDiags = c.Diag.Diagnostics()
			retErr = nil
		}
	}()
	sourcesByPath := s.collectSources(snap, root)
	for path, content := range sourcesByPath {
		if err := c.Interrupted(); err != nil {
			return nil, nil, err
		}

		rel, err := filepath.Rel(root, path)
		if err != nil {
			rel = path
		}

		c.AddSource(filepath.ToSlash(rel), content)
	}

	_ = c.Check()
	if err := c.Interrupted(); err != nil {
		return nil, nil, err
	}

	installMapperCache(c)
	installXrefCache(c)
	return c, c.Diag.Diagnostics(), nil
}

func (s *Server) collectSources(snap *Snapshot, root string) map[string]string {
	out := map[string]string{}

	if root != "" {
		s.files.walk(root, out, true)
		depsRoot := filepath.Join(root, ".sova", "deps")
		if entries, err := os.ReadDir(depsRoot); err == nil {
			for _, e := range entries {
				path := filepath.Join(depsRoot, e.Name())
				resolved, err := filepath.EvalSymlinks(path)
				if err == nil {
					path = resolved
				}

				if info, err := os.Stat(path); err == nil && info.IsDir() {
					s.files.walk(path, out, false)
				}
			}
		}
	}

	rootAbs := ""
	if root != "" {
		if abs, err := filepath.Abs(root); err == nil {
			rootAbs = abs
		}
	}

	for u, text := range snap.overlays {
		p := uriToPath(u)
		if p == "" {
			continue
		}

		if rootAbs != "" {
			if pAbs, err := filepath.Abs(p); err == nil {
				rel, err := filepath.Rel(rootAbs, pAbs)
				if err != nil || strings.HasPrefix(rel, "..") || strings.HasPrefix(rel, "../") {
					continue
				}
			}
		}

		out[p] = text
	}

	return out
}

func (s *Server) bucketDiagnosticsByURI(c *compiler.CompilerContext, root string, items []diag.Diagnostic) map[uri.URI][]protocol.Diagnostic {
	mappers := mappersOf(c)
	seen := map[string]struct{}{}
	out := map[uri.URI][]protocol.Diagnostic{}

	for _, d := range items {
		if d.S.File == "" {
			continue
		}

		path := d.S.File
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, filepath.FromSlash(path))
		}

		u := pathToURI(path)
		item := toLSPDiagnostic(mappers.forFile(d.S.File), d)
		key := fmt.Sprintf("%s|%v|%v|%s", u, item.Range, item.Code, item.Message)
		if _, dup := seen[key]; dup {
			continue
		}

		seen[key] = struct{}{}
		out[u] = append(out[u], item)
	}

	return out
}

func toLSPDiagnostic(m *Mapper, d diag.Diagnostic) protocol.Diagnostic {
	var rng protocol.Range
	if m != nil {
		rng = m.SpanRange(d.S)
	} else {
		rng = spanToRange(d.S)
	}

	if rng.End.Line < rng.Start.Line || (rng.End.Line == rng.Start.Line && rng.End.Character <= rng.Start.Character) {
		rng.End = protocol.Position{Line: rng.Start.Line, Character: rng.Start.Character + 1}
	}

	severity := protocol.DiagnosticSeverityError
	switch d.Level {
	case diag.LevelWarning:
		severity = protocol.DiagnosticSeverityWarning
	case diag.LevelInfo:
		severity = protocol.DiagnosticSeverityInformation
	}

	return protocol.Diagnostic{
		Range:    rng,
		Severity: severity,
		Code:     d.ID(),
		Source:   "sova",
		Message:  d.Msg,
	}
}

func hasErrorDiagnostic(items []protocol.Diagnostic) bool {
	for _, d := range items {
		if d.Severity == protocol.DiagnosticSeverityError {
			return true
		}
	}

	return false
}
