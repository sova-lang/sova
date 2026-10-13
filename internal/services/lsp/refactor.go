package lsp

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"sova/internal/diag"
	"sova/internal/ir"
	"sova/internal/services/compiler"
)

func (s *Server) probeCompile(ctx context.Context, snap *Snapshot, edits map[uri.URI][]protocol.TextEdit) (*compiler.CompilerContext, []diag.Diagnostic, error) {
	overlays := make(map[uri.URI]string, len(snap.overlays)+len(edits))
	for u, text := range snap.overlays {
		overlays[u] = text
	}

	for u, fileEdits := range edits {
		text, ok := snap.ReadFile(u)
		if !ok {
			return nil, nil, fmt.Errorf("cannot read %s", u)
		}

		overlays[u] = applyEdits(text, fileEdits)
	}

	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	probe := &Snapshot{ID: -1, Root: snap.Root, overlays: overlays, ctx: probeCtx, cancel: cancel}
	return s.compileSnapshot(probe)
}

func (s *Server) editKeepsProgramValid(ctx context.Context, snap *Snapshot, edits map[uri.URI][]protocol.TextEdit) bool {
	_, before, _ := snap.Compile(s.compileSnapshot)
	after, afterDiags, err := s.probeCompile(ctx, snap, edits)
	return err == nil && after != nil && newErrors(before, afterDiags) == nil
}

type enclosingDecl struct {
	body     *ir.BlockStmt
	span     diag.TextSpan
	topLevel ir.Stmt
}

func enclosingDeclaration(file *ir.File, selection diag.TextSpan) *enclosingDecl {
	for _, st := range file.Statements {
		switch n := st.(type) {
		case *ir.FuncDeclStmt:
			if n.Body != nil && spanContains(n.Span(), selection) {
				return &enclosingDecl{body: n.Body, span: n.Span(), topLevel: n}
			}

		case *ir.TestDeclStmt:
			if n.Body != nil && spanContains(n.Span(), selection) {
				return &enclosingDecl{body: n.Body, span: n.Span(), topLevel: n}
			}

		case *ir.TypeDeclStmt:
			for _, m := range n.Methods {
				if m.Func != nil && m.Func.Body != nil && spanContains(m.Func.Span(), selection) {
					return &enclosingDecl{body: m.Func.Body, span: m.Func.Span(), topLevel: n}
				}
			}
		}
	}

	return nil
}

func (s *Server) refactorActions(ctx context.Context, snap *Snapshot, c *compiler.CompilerContext, file *ir.File, docURI uri.URI, src string, rng protocol.Range) []protocol.CodeAction {
	if rng.Start == rng.End {
		return nil
	}

	m := NewMapper(src)
	start, end := m.PositionOffset(rng.Start), m.PositionOffset(rng.End)
	for start < end && strings.ContainsRune(" \t\r\n", rune(src[start])) {
		start++
	}

	for end > start && strings.ContainsRune(" \t\r\n", rune(src[end-1])) {
		end--
	}

	if start >= end {
		return nil
	}

	var actions []protocol.CodeAction
	if edits := extractFunctionEdits(c, file, src, m, start, end); edits != nil {
		changes := map[uri.URI][]protocol.TextEdit{docURI: edits}
		if s.editKeepsProgramValid(ctx, snap, changes) {
			actions = append(actions, protocol.CodeAction{Title: "Extract to function", Kind: protocol.RefactorExtract, Edit: &protocol.WorkspaceEdit{Changes: changes}})
		}
	}

	if edits := extractVariableEdits(c, file, src, m, start, end); edits != nil {
		changes := map[uri.URI][]protocol.TextEdit{docURI: edits}
		if s.editKeepsProgramValid(ctx, snap, changes) {
			actions = append(actions, protocol.CodeAction{Title: "Extract to variable", Kind: protocol.RefactorExtract, Edit: &protocol.WorkspaceEdit{Changes: changes}})
		}
	}

	return actions
}

func offsetSpan(c *compiler.CompilerContext, m *Mapper, span diag.TextSpan) (int, int) {
	rng := rangeOf(c, span)
	return m.PositionOffset(rng.Start), m.PositionOffset(rng.End)
}

func selectedStatements(c *compiler.CompilerContext, m *Mapper, body *ir.BlockStmt, start, end int) []ir.Stmt {
	var found []ir.Stmt
	ir.Walk(body, func(n ir.Node) ir.WalkAction {
		block, ok := n.(*ir.BlockStmt)
		if !ok || found != nil {
			return ir.WalkContinue
		}

		first, last := -1, -1
		for i, st := range block.Stmts {
			s0, s1 := offsetSpan(c, m, st.Span())
			if s0 == start {
				first = i
			}

			if s1 == end {
				last = i
			}
		}

		if first >= 0 && last >= first {
			found = block.Stmts[first : last+1]
			return ir.WalkStop
		}

		return ir.WalkContinue
	})

	return found
}

func extractFunctionEdits(c *compiler.CompilerContext, file *ir.File, src string, m *Mapper, start, end int) []protocol.TextEdit {
	selection := diag.TextSpan{File: filenameForHir(c, file)}
	startPos, endPos := m.OffsetPosition(start), m.OffsetPosition(end)
	selection.StartLn, selection.StartCol = int(startPos.Line)+1, m.RuneColumn(startPos)+1
	selection.EndLn, selection.EndCol = int(endPos.Line)+1, m.RuneColumn(endPos)+1
	enclosing := enclosingDeclaration(file, selection)
	if enclosing == nil {
		return nil
	}

	stmts := selectedStatements(c, m, enclosing.body, start, end)
	if len(stmts) == 0 || containsControlFlowExit(stmts) {
		return nil
	}

	idx := xrefsOf(c)
	type usage struct {
		sym   ir.SymID
		first int
	}

	params := map[ir.SymID]int{}
	outputs := map[ir.SymID]int{}
	for sym, occs := range idx.refs {
		var declOffset = -1
		for _, occ := range occs {
			if occ.isDecl && occ.span.File == selection.File {
				declOffset, _ = offsetSpan(c, m, occ.span)
			}
		}

		if declOffset < 0 {
			continue
		}

		funcStart, funcEnd := offsetSpan(c, m, enclosing.span)
		if declOffset < funcStart || declOffset >= funcEnd {
			continue
		}

		declInside := declOffset >= start && declOffset < end
		for _, occ := range occs {
			if occ.span.File != selection.File {
				continue
			}

			o0, _ := offsetSpan(c, m, occ.span)
			inside := o0 >= start && o0 < end
			switch {
			case inside && !declInside:
				if occ.isWrite {
					return nil
				}

				if first, ok := params[sym]; !ok || o0 < first {
					params[sym] = o0
				}

			case !inside && declInside && o0 >= end && o0 < funcEnd:
				if first, ok := outputs[sym]; !ok || o0 < first {
					outputs[sym] = o0
				}
			}
		}
	}

	ordered := func(set map[ir.SymID]int) []usage {
		var out []usage
		for sym, first := range set {
			out = append(out, usage{sym, first})
		}

		sort.Slice(out, func(i, j int) bool { return out[i].first < out[j].first })
		return out
	}

	var paramDecls, args []string
	for _, u := range ordered(params) {
		sym := idx.symbols[u.sym]
		if sym == nil || sym.Typ == 0 {
			return nil
		}

		paramDecls = append(paramDecls, sym.Name+": "+formatType(c.TypeUniverse, sym.Typ))
		args = append(args, sym.Name)
	}

	var outNames, outTypes []string
	for _, u := range ordered(outputs) {
		sym := idx.symbols[u.sym]
		if sym == nil || sym.Typ == 0 {
			return nil
		}

		outNames = append(outNames, sym.Name)
		outTypes = append(outTypes, formatType(c.TypeUniverse, sym.Typ))
	}

	name := uniqueName(idx, "extracted")
	lineStart := strings.LastIndexByte(src[:start], '\n') + 1
	indent := src[lineStart:start]
	body := reindent(src[lineStart:end], indent, "    ")
	signature := "func " + name + "(" + strings.Join(paramDecls, ", ") + ")"
	call := name + "(" + strings.Join(args, ", ") + ")"
	switch len(outNames) {
	case 0:
	case 1:
		signature += ": " + outTypes[0]
		body += "\n    return " + outNames[0]
		call = "let " + outNames[0] + " = " + call
	default:
		signature += ": (" + strings.Join(outTypes, ", ") + ")"
		body += "\n    return " + strings.Join(outNames, ", ")
		call = "let " + strings.Join(outNames, ", ") + " = " + call
	}

	_, declEnd := offsetSpan(c, m, enclosing.topLevel.Span())
	insertAt := m.OffsetPosition(declEnd)
	return []protocol.TextEdit{
		{Range: protocol.Range{Start: m.OffsetPosition(start), End: m.OffsetPosition(end)}, NewText: call},
		{Range: protocol.Range{Start: insertAt, End: insertAt}, NewText: "\n\n" + signature + " {\n" + body + "\n}"},
	}
}

func containsControlFlowExit(stmts []ir.Stmt) bool {
	exits := false
	ir.WalkStmts(stmts, func(n ir.Node) ir.WalkAction {
		switch n.(type) {
		case *ir.FuncLitExpr:
			return ir.WalkSkip
		case *ir.ReturnStmt, *ir.BreakStmt, *ir.ContinueStmt, *ir.GuardStmt:
			exits = true
			return ir.WalkStop
		}

		return ir.WalkContinue
	})

	return exits
}

func reindent(text, from, to string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = to + strings.TrimPrefix(line, from)
	}

	return strings.Join(lines, "\n")
}

func uniqueName(idx *xrefIndex, base string) string {
	taken := map[string]bool{}
	for _, sym := range idx.symbols {
		taken[sym.Name] = true
	}

	name := base
	for i := 2; taken[name]; i++ {
		name = fmt.Sprintf("%s%d", base, i)
	}

	return name
}

func extractVariableEdits(c *compiler.CompilerContext, file *ir.File, src string, m *Mapper, start, end int) []protocol.TextEdit {
	var host ir.Stmt
	var target ir.Expr
	ir.WalkStmts(file.Statements, func(n ir.Node) ir.WalkAction {
		if target != nil {
			return ir.WalkStop
		}

		st, ok := n.(ir.Stmt)
		if !ok {
			return ir.WalkContinue
		}

		s0, s1 := offsetSpan(c, m, st.Span())
		if s0 > start || s1 < end {
			return ir.WalkContinue
		}

		for _, root := range hoistableExprs(st) {
			if e := findExactExpr(c, m, root, start, end); e != nil {
				host, target = st, e
				return ir.WalkStop
			}
		}

		return ir.WalkContinue
	})

	if target == nil || host == nil || target.GetType() == 0 {
		return nil
	}

	if _, isLiteralName := target.(*ir.VarRef); isLiteralName {
		return nil
	}

	s0, _ := offsetSpan(c, m, host.Span())
	lineStart := strings.LastIndexByte(src[:s0], '\n') + 1
	indent := src[lineStart:s0]
	if strings.TrimSpace(indent) != "" {
		return nil
	}

	name := uniqueName(xrefsOf(c), "value")
	at := m.OffsetPosition(lineStart)
	return []protocol.TextEdit{
		{Range: protocol.Range{Start: at, End: at}, NewText: indent + "let " + name + " = " + src[start:end] + "\n"},
		{Range: protocol.Range{Start: m.OffsetPosition(start), End: m.OffsetPosition(end)}, NewText: name},
	}
}

func hoistableExprs(st ir.Stmt) []ir.Expr {
	switch n := st.(type) {
	case *ir.VarDeclStmt:
		return []ir.Expr{n.Init}
	case *ir.ExprStmt:
		return []ir.Expr{n.Expr}
	case *ir.ReturnStmt:
		return n.Results
	case *ir.FieldAssignmentStmt:
		return []ir.Expr{n.Value}
	case *ir.MultiAssignmentStmt:
		return []ir.Expr{n.Value}
	case *ir.IfStmt:
		return []ir.Expr{n.Cond}
	}

	return nil
}

func findExactExpr(c *compiler.CompilerContext, m *Mapper, root ir.Expr, start, end int) ir.Expr {
	if root == nil {
		return nil
	}

	var found ir.Expr
	var visit func(e ir.Expr)
	visit = func(e ir.Expr) {
		if e == nil || found != nil {
			return
		}

		if s0, s1 := offsetSpan(c, m, e.Span()); s0 == start && s1 == end {
			found = e
			return
		}

		switch x := e.(type) {
		case *ir.BinaryExpr:
			visit(x.Left)
			if x.Op != ir.OpLAnd && x.Op != ir.OpLOr {
				visit(x.Right)
			}

		case *ir.CoalesceExpr:
			visit(x.Left)
		case *ir.TenaryExpr:
			visit(x.Cond)
		case *ir.FuncCallExpr:
			visit(x.Callee)
			for _, arg := range x.Args {
				visit(arg.Expr)
			}

		case *ir.GroupedExpr:
			visit(x.Expr)
		case *ir.UnaryExpr:
			visit(x.Expr)
		case *ir.FieldAccessExpr:
			visit(x.Expr)
		case *ir.IndexExpr:
			visit(x.Expr)
			visit(x.Index)
		case *ir.NewExpr:
			for _, arg := range x.Args {
				visit(arg.Expr)
			}

		case *ir.ArrayLiteral:
			for _, el := range x.Elems {
				visit(el)
			}
		}
	}

	visit(root)
	return found
}
