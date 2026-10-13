package lsp

import (
	"fmt"
	"sort"
	"strings"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"sova/internal/diag"
	"sova/internal/ir"
	"sova/internal/services/compiler"
)

func unusedFixes(c *compiler.CompilerContext, file *ir.File, filename, src string, docURI uri.URI, d protocol.Diagnostic) []protocol.CodeAction {
	m := NewMapper(src)
	for _, f := range unusedFindings(c, file, filename) {
		if rangeOf(c, f.name) != d.Range {
			continue
		}

		if f.removable {
			title := "Remove unused variable"
			if f.code == codeUnusedImport {
				title = "Remove unused import"
			}

			return []protocol.CodeAction{quickFix(title, docURI, d, removeStatement(m, f.stmt))}
		}

		edit := protocol.TextEdit{Range: m.SpanRange(f.name), NewText: "_"}
		return []protocol.CodeAction{quickFix("Discard value with _", docURI, d, edit)}
	}

	return nil
}

func removeStatement(m *Mapper, span diag.TextSpan) protocol.TextEdit {
	rng := m.SpanRange(span)
	start, end := m.PositionOffset(rng.Start), m.PositionOffset(rng.End)
	lineStart, _, _ := m.lineBounds(int(rng.Start.Line))
	_, lineEnd, _ := m.lineBounds(int(rng.End.Line))
	before := m.content[lineStart:start]
	after := strings.TrimSpace(m.content[end:lineEnd])
	if strings.TrimSpace(before) == "" && (after == "" || strings.HasPrefix(after, "//")) {
		next := protocol.Position{Line: rng.End.Line + 1}
		return protocol.TextEdit{Range: protocol.Range{Start: protocol.Position{Line: rng.Start.Line}, End: next}}
	}

	return protocol.TextEdit{Range: rng}
}

func importFixes(c *compiler.CompilerContext, file *ir.File, src string, docURI uri.URI, d protocol.Diagnostic) []protocol.CodeAction {
	m := NewMapper(src)
	start, end := m.PositionOffset(d.Range.Start), m.PositionOffset(d.Range.End)
	if start >= end || end >= len(src) || src[end] != '.' {
		return nil
	}

	name := src[start:end]
	imported := map[string]bool{}
	for _, st := range file.Statements {
		if imp, ok := st.(*ir.ImportStmt); ok {
			imported[imp.Path.String()] = true
		}
	}

	var candidates []string
	if compiler.StdPackageExists(name) {
		candidates = append(candidates, "std/"+name)
	}

	for path := range c.Packages {
		if !compiler.IsStdImport(path) && (path == name || strings.HasSuffix(path, "/"+name)) {
			candidates = append(candidates, path)
		}
	}

	sort.Strings(candidates)
	var out []protocol.CodeAction
	for _, path := range candidates {
		if imported[path] {
			continue
		}

		edit := importInsertion(m, file, path)
		out = append(out, quickFix(fmt.Sprintf("Add import %q", path), docURI, d, edit))
	}

	return out
}

func importInsertion(m *Mapper, file *ir.File, path string) protocol.TextEdit {
	line := -1
	for _, st := range file.Statements {
		if imp, ok := st.(*ir.ImportStmt); ok && imp.Span().StartLn > 0 && imp.Span().EndLn-1 > line {
			line = imp.Span().EndLn - 1
		}
	}

	text := fmt.Sprintf("\nimport %q", path)
	if line < 0 {
		for i := 0; ; i++ {
			start, end, ok := m.lineBounds(i)
			if !ok {
				break
			}

			trimmed := strings.TrimSpace(m.content[start:end])
			if strings.HasPrefix(trimmed, "package ") || strings.HasPrefix(trimmed, "on ") {
				line = i
				continue
			}

			if trimmed != "" {
				break
			}
		}

		text = fmt.Sprintf("\n\nimport %q", path)
	}

	if line < 0 {
		return protocol.TextEdit{Range: protocol.Range{}, NewText: fmt.Sprintf("import %q\n\n", path)}
	}

	_, end, _ := m.lineBounds(line)
	pos := m.OffsetPosition(end)
	return protocol.TextEdit{Range: protocol.Range{Start: pos, End: pos}, NewText: text}
}

func quickFix(title string, docURI uri.URI, d protocol.Diagnostic, edit protocol.TextEdit) protocol.CodeAction {
	return protocol.CodeAction{
		Title:       title,
		Kind:        protocol.QuickFix,
		Diagnostics: []protocol.Diagnostic{d},
		IsPreferred: true,
		Edit:        &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{docURI: {edit}}},
	}
}

func wireFix(c *compiler.CompilerContext, snap *Snapshot, docURI uri.URI, d protocol.Diagnostic) *protocol.CodeAction {
	sym, _ := symbolAtCursor(c, docURI, d.Range.Start)
	idx := xrefsOf(c)
	symbol, ok := idx.symbols[sym]
	if !ok {
		return nil
	}

	for _, occ := range idx.refs[sym] {
		if !occ.isDecl || !inWorkspace(occ.span.File) {
			continue
		}

		declURI := uriForSpan(c, snap, occ.span)
		text, ok := snap.ReadFile(declURI)
		if !ok {
			return nil
		}

		m := NewMapper(text)
		nameOffset := m.PositionOffset(rangeOf(c, occ.span).Start)
		keyword, at := declarationKeyword(text, nameOffset)
		if at < 0 {
			return nil
		}

		pos := m.OffsetPosition(at)
		edits := []protocol.TextEdit{{Range: protocol.Range{Start: pos, End: pos}, NewText: "wire "}}
		title := fmt.Sprintf("Make %q a wire function", symbol.Name)
		if keyword != "func" {
			title = fmt.Sprintf("Make %q a wired %s", symbol.Name, keyword)
			nameEnd := m.PositionOffset(rangeOf(c, occ.span).End)
			if !strings.HasPrefix(strings.TrimLeft(text[nameEnd:], " \t"), ":") && symbol.Typ != 0 {
				end := m.OffsetPosition(nameEnd)
				edits = append(edits, protocol.TextEdit{Range: protocol.Range{Start: end, End: end}, NewText: ": " + formatType(c.TypeUniverse, symbol.Typ)})
			}
		}

		return &protocol.CodeAction{
			Title:       title,
			Kind:        protocol.QuickFix,
			Diagnostics: []protocol.Diagnostic{d},
			IsPreferred: true,
			Edit:        &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{declURI: edits}},
		}
	}

	return nil
}

func declarationKeyword(text string, nameOffset int) (string, int) {
	lineStart := strings.LastIndexByte(text[:nameOffset], '\n') + 1
	before := text[lineStart:nameOffset]
	for _, keyword := range []string{"func", "let", "const"} {
		idx := strings.LastIndex(before, keyword+" ")
		if idx < 0 {
			continue
		}

		if idx > 0 && isIdentChar(before[idx-1]) {
			continue
		}

		if strings.Contains(before[:idx], "wire") {
			return "", -1
		}

		return keyword, lineStart + idx
	}

	return "", -1
}
