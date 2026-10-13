package lsp

import (
	"context"
	"fmt"

	"go.lsp.dev/protocol"

	"sova/internal/diag"
	"sova/internal/ir"
	"sova/internal/services/compiler"
)

func (s *Server) CodeLens(ctx context.Context, params *protocol.CodeLensParams) ([]protocol.CodeLens, error) {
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

	settings := s.settings()
	var lenses []protocol.CodeLens
	for _, st := range file.Statements {
		switch n := st.(type) {
		case *ir.FuncDeclStmt:
			lenses = appendRefsLens(lenses, settings, c, n.Name.Sym, n.Name.Span)
			if settings.LensWire {
				lenses = append(lenses, wireLenses(c, n)...)
			}

			if n.Name.Name == "main" {
				lenses = append(lenses, protocol.CodeLens{
					Range: rangeOf(c, n.Name.Span),
					Command: &protocol.Command{
						Title:     "▶ Run",
						Command:   "sova.runMain",
						Arguments: []interface{}{string(params.TextDocument.URI)},
					},
				})
			}

		case *ir.TypeDeclStmt:
			lenses = appendRefsLens(lenses, settings, c, n.Name.Sym, n.Name.Span)
		case *ir.EnumDeclStmt:
			lenses = appendRefsLens(lenses, settings, c, n.Name.Sym, n.Name.Span)
		case *ir.InterfaceDeclStmt:
			lenses = appendRefsLens(lenses, settings, c, n.Name.Sym, n.Name.Span)
		case *ir.VarDeclStmt:
			for _, tgt := range n.Targets {
				if tgt.Name == nil {
					continue
				}

				lenses = appendRefsLens(lenses, settings, c, tgt.Name.Sym, tgt.Name.Span)
			}

		case *ir.TestDeclStmt:
			lenses = append(lenses, protocol.CodeLens{
				Range: rangeOf(c, n.Span()),
				Command: &protocol.Command{
					Title:     "▶ Run test",
					Command:   "sova.runTest",
					Arguments: []interface{}{string(params.TextDocument.URI), n.Name},
				},
			})
		}
	}

	return lenses, nil
}

func refsCountLens(c *compiler.CompilerContext, sym ir.SymID, span diag.TextSpan) protocol.CodeLens {
	count := 0
	if sym != 0 {
		for _, h := range xrefsOf(c).occurrences(sym) {
			if !h.isDecl {
				count++
			}
		}
	}

	return protocol.CodeLens{
		Range: rangeOf(c, span),
		Command: &protocol.Command{
			Title: plural(count, "reference"),
		},
	}
}

func wireLenses(c *compiler.CompilerContext, fn *ir.FuncDeclStmt) []protocol.CodeLens {
	idx := xrefsOf(c)
	decl, ok := idx.wired[fn.Name.Sym]
	if !ok {
		return nil
	}

	title := "wire " + wireEndpoint(decl.fn.Wire)
	if access := wireAccess(decl.fn.Wire); access != "" {
		title += " - " + access
	}

	lenses := []protocol.CodeLens{{
		Range:   rangeOf(c, fn.Name.Span),
		Command: &protocol.Command{Title: title},
	}}

	callers := idx.crossSideCallers(fn.Name.Sym)
	other := "frontend"
	if decl.side == ir.SideFrontend {
		other = "backend"
	}

	lenses = append(lenses, protocol.CodeLens{
		Range:   rangeOf(c, fn.Name.Span),
		Command: &protocol.Command{Title: plural(callers, other+" caller")},
	})

	return lenses
}

func plural(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", noun)
	}

	return fmt.Sprintf("%d %ss", n, noun)
}

func appendRefsLens(lenses []protocol.CodeLens, settings Settings, c *compiler.CompilerContext, sym ir.SymID, span diag.TextSpan) []protocol.CodeLens {
	if !settings.LensReferences {
		return lenses
	}

	return append(lenses, refsCountLens(c, sym, span))
}
