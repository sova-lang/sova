package lsp

import (
	"context"
	"sort"

	"go.lsp.dev/protocol"

	"sova/internal/diag"
	"sova/internal/ir"
	"sova/internal/services/compiler"
)

func (s *Server) InlayHints(ctx context.Context, params *inlayHintParams) ([]inlayHint, error) {
	return withSnapshot(s, func(snap *Snapshot, c *compiler.CompilerContext) ([]inlayHint, error) {
		_, file, _ := lookupFileByURI(c, params.TextDocument.URI)
		if file == nil {
			return []inlayHint{}, nil
		}

		settings := s.settings()
		out := []inlayHint{}
		add := func(h inlayHint) {
			if !positionBefore(h.Position, params.Range.Start) && !positionBefore(params.Range.End, h.Position) {
				out = append(out, h)
			}
		}

		ir.WalkStmts(file.Statements, func(n ir.Node) ir.WalkAction {
			switch x := n.(type) {
			case *ir.VarDeclStmt:
				if !settings.InlayTypes {
					break
				}

				for _, h := range typeHints(c, x) {
					add(h)
				}

			case *ir.FuncCallExpr:
				if !settings.InlayParameters {
					break
				}

				for _, h := range parameterHints(c, x) {
					add(h)
				}
			}

			return ir.WalkContinue
		})

		sort.Slice(out, func(i, j int) bool { return positionBefore(out[i].Position, out[j].Position) })
		return out, nil
	})
}

func positionBefore(a, b protocol.Position) bool {
	return a.Line < b.Line || (a.Line == b.Line && a.Character < b.Character)
}

func typeHints(c *compiler.CompilerContext, decl *ir.VarDeclStmt) []inlayHint {
	if obviousType(decl.Init) {
		return nil
	}

	var out []inlayHint
	for _, tgt := range decl.Targets {
		if tgt.Name == nil || tgt.Name.Name == "_" || (tgt.TypeAnn != nil && tgt.TypeAnn.Span().StartLn != 0) {
			continue
		}

		typ := symbolType(c, tgt.Name.Sym)
		if typ == 0 || typ == c.TypeUniverse.TypError() {
			continue
		}

		out = append(out, inlayHint{
			Position: rangeOf(c, tgt.Name.Span).End,
			Label:    ": " + formatType(c.TypeUniverse, typ),
			Kind:     inlayHintKindType,
		})
	}

	return out
}

func obviousType(e ir.Expr) bool {
	switch e.(type) {
	case *ir.NewExpr, *ir.LitInt, *ir.LitFloat, *ir.LitString, *ir.LitChar, *ir.LitBool:
		return true
	}

	return false
}

func parameterHints(c *compiler.CompilerContext, call *ir.FuncCallExpr) []inlayHint {
	if call.Callee == nil {
		return nil
	}

	fnTy, ok := c.TypeUniverse.GetByID(call.Callee.GetType())
	if !ok || fnTy.Kind != ir.TK_Function {
		return nil
	}

	var out []inlayHint
	for i, arg := range call.Args {
		if i >= len(fnTy.Func.Params) {
			break
		}

		param := fnTy.Func.Params[i]
		if arg.Name != "" || param == nil || param.Name.Name == "" || param.IsVariadic || !literalArgument(arg.Expr) {
			continue
		}

		out = append(out, inlayHint{
			Position:     rangeOf(c, arg.Expr.Span()).Start,
			Label:        param.Name.Name + ":",
			Kind:         inlayHintKindParameter,
			PaddingRight: true,
		})
	}

	return out
}

func literalArgument(e ir.Expr) bool {
	switch e.(type) {
	case *ir.LitInt, *ir.LitFloat, *ir.LitString, *ir.LitChar, *ir.LitBool, *ir.LitNone:
		return true
	}

	return false
}

func (s *Server) SelectionRanges(ctx context.Context, params *selectionRangeParams) ([]selectionRange, error) {
	return withSnapshot(s, func(snap *Snapshot, c *compiler.CompilerContext) ([]selectionRange, error) {
		_, file, _ := lookupFileByURI(c, params.TextDocument.URI)
		if file == nil {
			return []selectionRange{}, nil
		}

		name := filenameForHir(c, file)
		var out []selectionRange
		for _, pos := range params.Positions {
			out = append(out, selectionChain(c, file, name, pos))
		}

		return out, nil
	})
}

func selectionChain(c *compiler.CompilerContext, file *ir.File, filename string, pos protocol.Position) selectionRange {
	cursor := position{line: int(pos.Line) + 1, col: runeColumn(c, file, pos) + 1}
	var spans []diag.TextSpan
	if _, span := xrefsOf(c).symbolAt(filename, cursor.line, cursor.col); span.StartLn != 0 {
		spans = append(spans, span)
	}

	ir.WalkStmts(file.Statements, func(n ir.Node) ir.WalkAction {
		span := n.Span()
		if span.StartLn == 0 || !cursor.inSpan(span) {
			return ir.WalkSkip
		}

		spans = append(spans, span)
		return ir.WalkContinue
	})

	sort.SliceStable(spans, func(i, j int) bool { return spanSize(spans[i]) < spanSize(spans[j]) })
	var chain *selectionRange
	var outer diag.TextSpan
	for i := len(spans) - 1; i >= 0; i-- {
		if chain != nil && (spans[i] == outer || !spanContains(outer, spans[i])) {
			continue
		}

		chain = &selectionRange{Range: rangeOf(c, spans[i]), Parent: chain}
		outer = spans[i]
	}

	if chain == nil {
		return selectionRange{Range: protocol.Range{Start: pos, End: pos}}
	}

	return *chain
}

func spanSize(s diag.TextSpan) int {
	return (s.EndLn-s.StartLn)*100000 + (s.EndCol - s.StartCol)
}

func spanContains(outer, inner diag.TextSpan) bool {
	startOK := outer.StartLn < inner.StartLn || (outer.StartLn == inner.StartLn && outer.StartCol <= inner.StartCol)
	endOK := outer.EndLn > inner.EndLn || (outer.EndLn == inner.EndLn && outer.EndCol >= inner.EndCol)
	return startOK && endOK
}
