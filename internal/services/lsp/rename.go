package lsp

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/antlr4-go/antlr/v4"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"sova/internal/diag"
	"sova/internal/ir"
	"sova/internal/parser"
	"sova/internal/services/compiler"
)

type renamePlan struct {
	sym         *ir.Symbol
	occurrences []occurrence
}

func (s *Server) PrepareRename(ctx context.Context, params *protocol.PrepareRenameParams) (*protocol.Range, error) {
	return withSnapshot(s, func(snap *Snapshot, c *compiler.CompilerContext) (*protocol.Range, error) {
		sym, span := symbolAtCursor(c, params.TextDocument.URI, params.Position)
		if sym == 0 {
			return nil, nil
		}

		plan, err := planRename(c, sym)
		if err != nil {
			return nil, err
		}

		if trimmed, ok := trimToName(c, span, plan.sym.Name); ok {
			span = trimmed
		}

		r := rangeOf(c, span)
		return &r, nil
	})
}

func (s *Server) Rename(ctx context.Context, params *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
	if err := validateIdentifier(params.NewName); err != nil {
		return nil, err
	}

	return withSnapshot(s, func(snap *Snapshot, c *compiler.CompilerContext) (*protocol.WorkspaceEdit, error) {
		sym, _ := symbolAtCursor(c, params.TextDocument.URI, params.Position)
		if sym == 0 {
			return nil, fmt.Errorf("nothing to rename at this position")
		}

		plan, err := planRename(c, sym)
		if err != nil {
			return nil, err
		}

		if plan.sym.Name == params.NewName {
			return &protocol.WorkspaceEdit{}, nil
		}

		edits := map[uri.URI][]protocol.TextEdit{}
		for _, occ := range plan.occurrences {
			u := uriForSpan(c, snap, occ.span)
			edits[u] = append(edits[u], protocol.TextEdit{Range: rangeOf(c, occ.span), NewText: params.NewName})
		}

		if err := s.verifyRename(ctx, snap, c, plan, params.NewName, edits); err != nil {
			return nil, err
		}

		return s.workspaceEdit(edits), nil
	})
}

func planRename(c *compiler.CompilerContext, id ir.SymID) (*renamePlan, error) {
	idx := xrefsOf(c)
	sym, ok := idx.symbols[id]
	if !ok {
		return nil, fmt.Errorf("unknown symbol")
	}

	occurrences := idx.occurrences(id)
	if len(occurrences) == 0 {
		return nil, fmt.Errorf("no references to %s found", sym.Name)
	}

	hasDecl := false
	for i, occ := range occurrences {
		if !inWorkspace(occ.span.File) {
			return nil, fmt.Errorf("cannot rename %s: it is declared or used in %s, which is not part of this workspace", sym.Name, occ.span.File)
		}

		trimmed, ok := trimToName(c, occ.span, sym.Name)
		if !ok {
			return nil, fmt.Errorf("cannot rename %s: unexpected occurrence at %s", sym.Name, occ.span)
		}

		occurrences[i].span = trimmed
		hasDecl = hasDecl || occ.isDecl
	}

	if !hasDecl {
		return nil, fmt.Errorf("cannot rename %s: its declaration is not part of this workspace", sym.Name)
	}

	return &renamePlan{sym: sym, occurrences: occurrences}, nil
}

func inWorkspace(file string) bool {
	slashed := filepath.ToSlash(file)
	if file == "" || filepath.IsAbs(file) {
		return false
	}

	for _, prefix := range []string{"../", ".sova/", "std/"} {
		if strings.HasPrefix(slashed, prefix) {
			return false
		}
	}

	return true
}

func trimToName(c *compiler.CompilerContext, span diag.TextSpan, name string) (diag.TextSpan, bool) {
	m := mappersOf(c).forFile(span.File)
	if m == nil {
		return span, true
	}

	rng := m.SpanRange(span)
	text := m.content[m.PositionOffset(rng.Start):m.PositionOffset(rng.End)]
	if text == name {
		return span, true
	}

	if span.StartLn == span.EndLn && strings.HasSuffix(text, name) {
		span.StartCol = span.EndCol - utf8.RuneCountInString(name)
		return span, true
	}

	return span, false
}

func (s *Server) verifyRename(ctx context.Context, snap *Snapshot, c *compiler.CompilerContext, plan *renamePlan, newName string, edits map[uri.URI][]protocol.TextEdit) error {
	overlays := make(map[uri.URI]string, len(snap.overlays)+len(edits))
	for u, text := range snap.overlays {
		overlays[u] = text
	}

	for u, fileEdits := range edits {
		text, ok := snap.ReadFile(u)
		if !ok {
			return fmt.Errorf("cannot read %s", u)
		}

		overlays[u] = applyEdits(text, fileEdits)
	}

	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	probe := &Snapshot{ID: -1, Root: snap.Root, overlays: overlays, ctx: probeCtx, cancel: cancel}
	after, afterDiags, err := s.compileSnapshot(probe)
	if err != nil || after == nil {
		return fmt.Errorf("rename check failed: %v", err)
	}

	_, beforeDiags, _ := snap.Compile(s.compileSnapshot)
	if introduced := newErrors(beforeDiags, afterDiags); introduced != nil {
		return fmt.Errorf("renaming %s to %s would introduce an error: %s (%s:%d)", plan.sym.Name, newName, introduced.Msg, introduced.S.File, introduced.S.StartLn)
	}

	expected := shiftedPositions(plan.occurrences, utf8.RuneCountInString(newName)-utf8.RuneCountInString(plan.sym.Name))
	if !bindingPreserved(xrefsOf(after), newName, expected) {
		return fmt.Errorf("renaming %s to %s would change what some references resolve to (shadowing or conflict with an existing %s)", plan.sym.Name, newName, newName)
	}

	return nil
}

func applyEdits(text string, edits []protocol.TextEdit) string {
	m := NewMapper(text)
	sorted := append([]protocol.TextEdit(nil), edits...)
	sort.Slice(sorted, func(i, j int) bool {
		return m.PositionOffset(sorted[i].Range.Start) > m.PositionOffset(sorted[j].Range.Start)
	})

	for _, e := range sorted {
		start, end := m.PositionOffset(e.Range.Start), m.PositionOffset(e.Range.End)
		text = text[:start] + e.NewText + text[end:]
	}

	return text
}

type errorKey struct {
	id   string
	file string
	line int
}

func newErrors(before, after []diag.Diagnostic) *diag.Diagnostic {
	counts := map[errorKey]int{}
	for _, d := range before {
		if d.Level == diag.LevelError {
			counts[errorKey{d.ID(), d.S.File, d.S.StartLn}]++
		}
	}

	for i, d := range after {
		if d.Level != diag.LevelError {
			continue
		}

		key := errorKey{d.ID(), d.S.File, d.S.StartLn}
		if counts[key] == 0 {
			return &after[i]
		}

		counts[key]--
	}

	return nil
}

type spanStart struct {
	file string
	line int
	col  int
}

func shiftedPositions(occurrences []occurrence, delta int) map[spanStart]bool {
	byLine := map[spanStart][]int{}
	for _, occ := range occurrences {
		key := spanStart{file: occ.span.File, line: occ.span.StartLn}
		byLine[key] = append(byLine[key], occ.span.StartCol)
	}

	out := map[spanStart]bool{}
	for key, cols := range byLine {
		sort.Ints(cols)
		for i, col := range cols {
			out[spanStart{file: key.file, line: key.line, col: col + i*delta}] = true
		}
	}

	return out
}

func bindingPreserved(idx *xrefIndex, newName string, expected map[spanStart]bool) bool {
	for id, sym := range idx.symbols {
		if sym.Name != newName {
			continue
		}

		occurrences := idx.occurrences(id)
		if len(occurrences) == 0 {
			continue
		}

		first := occurrences[0].span
		if !expected[spanStart{file: first.File, line: first.StartLn, col: first.StartCol}] {
			continue
		}

		if len(occurrences) != len(expected) {
			return false
		}

		for _, occ := range occurrences {
			if !expected[spanStart{file: occ.span.File, line: occ.span.StartLn, col: occ.span.StartCol}] {
				return false
			}
		}

		return true
	}

	return false
}

func (s *Server) workspaceEdit(edits map[uri.URI][]protocol.TextEdit) *protocol.WorkspaceEdit {
	caps := s.session.ClientCapabilities()
	if caps.Workspace == nil || caps.Workspace.WorkspaceEdit == nil || !caps.Workspace.WorkspaceEdit.DocumentChanges {
		return &protocol.WorkspaceEdit{Changes: edits}
	}

	uris := make([]string, 0, len(edits))
	for u := range edits {
		uris = append(uris, string(u))
	}

	sort.Strings(uris)
	var changes []protocol.TextDocumentEdit
	for _, raw := range uris {
		u := uri.URI(raw)
		var version *int32
		if s.session.HasOverlay(u) {
			v := s.session.OverlayVersion(u)
			version = &v
		}

		changes = append(changes, protocol.TextDocumentEdit{
			TextDocument: protocol.OptionalVersionedTextDocumentIdentifier{
				TextDocumentIdentifier: protocol.TextDocumentIdentifier{URI: u},
				Version:                version,
			},
			Edits: edits[u],
		})
	}

	return &protocol.WorkspaceEdit{DocumentChanges: changes}
}

func validateIdentifier(name string) error {
	if name == "" {
		return fmt.Errorf("new name is empty")
	}

	lexer := parser.NewSovaLexer(antlr.NewInputStream(name))
	lexer.RemoveErrorListeners()
	tokens := lexer.GetAllTokens()
	if len(tokens) != 1 || tokens[0].GetTokenType() != parser.SovaLexerID || tokens[0].GetText() != name {
		return fmt.Errorf("%q is not a valid identifier", name)
	}

	return nil
}
