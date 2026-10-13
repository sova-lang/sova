package lsp

import (
	"context"
	"sort"
	"strings"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"sova/internal/diag"
	"sova/internal/ir"
)

func (s *Server) CodeAction(ctx context.Context, params *protocol.CodeActionParams) ([]protocol.CodeAction, error) {
	snap, release := s.session.Acquire()
	defer release()
	if snap == nil {
		return nil, nil
	}

	c, _, err := snap.Compile(s.compileSnapshot)
	if err != nil || c == nil {
		return nil, nil
	}

	_, file, _ := lookupFileByURI(c, params.TextDocument.URI)
	if file == nil {
		return nil, nil
	}

	src, ok := snap.ReadFile(params.TextDocument.URI)
	if !ok {
		return nil, nil
	}

	var actions []protocol.CodeAction
	if organize := organizeImportsAction(file, src, params.TextDocument.URI); organize != nil {
		actions = append(actions, *organize)
	}

	actions = append(actions, s.refactorActions(ctx, snap, c, file, params.TextDocument.URI, src, params.Range)...)
	filename := filenameForHir(c, file)
	for _, d := range params.Context.Diagnostics {
		code, _ := d.Code.(string)
		switch code {
		case codeUnusedVariable, codeUnusedImport:
			actions = append(actions, unusedFixes(c, file, filename, src, params.TextDocument.URI, d)...)
		case diag.ErrUndeclaredSymbol.ID():
			actions = append(actions, importFixes(c, file, src, params.TextDocument.URI, d)...)
		case diag.ErrCrossSideReference.ID():
			if action := wireFix(c, snap, params.TextDocument.URI, d); action != nil {
				actions = append(actions, *action)
			}
		}
	}

	return actions, nil
}

func organizeImportsAction(file *ir.File, src string, docURI uri.URI) *protocol.CodeAction {
	type imp struct {
		path  string
		alias string
		using string
		span  protocol.Range
	}

	mapper := NewMapper(src)
	var imps []imp
	for _, st := range file.Statements {
		i, ok := st.(*ir.ImportStmt)
		if !ok {
			continue
		}

		entry := imp{path: i.Path.String(), alias: i.Alias, span: mapper.SpanRange(i.Span())}

		if i.UsingAll {
			entry.using = " using *"
		} else if len(i.UsingList) > 0 {
			entry.using = " using {" + strings.Join(i.UsingList, ", ") + "}"
		}

		imps = append(imps, entry)
	}

	if len(imps) < 2 {
		return nil
	}

	seen := map[string]bool{}

	uniq := make([]imp, 0, len(imps))
	for _, i := range imps {
		if seen[i.path] {
			continue
		}

		seen[i.path] = true
		uniq = append(uniq, i)
	}

	sort.Slice(uniq, func(a, b int) bool { return uniq[a].path < uniq[b].path })

	canonical := true
	for i, x := range imps {
		if i >= len(uniq) || x.path != uniq[i].path {
			canonical = false
			break
		}
	}

	if canonical && len(imps) == len(uniq) {
		return nil
	}

	first := imps[0].span.Start
	last := imps[len(imps)-1].span.End
	var b strings.Builder
	for _, i := range uniq {
		b.WriteString("import \"")
		b.WriteString(i.path)
		b.WriteString("\"")
		b.WriteString(i.using)
		b.WriteString("\n")
	}

	_ = src
	edit := protocol.TextEdit{
		Range:   protocol.Range{Start: first, End: last},
		NewText: strings.TrimRight(b.String(), "\n"),
	}

	return &protocol.CodeAction{
		Title: "Organize imports",
		Kind:  protocol.SourceOrganizeImports,
		Edit:  &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{docURI: {edit}}},
	}
}
