package passes

import (
	"sova/internal/diag"
	"sova/internal/ir"
)

type PassCheckSides struct{}

func (p *PassCheckSides) Name() string { return "check_sides" }

func (p *PassCheckSides) Scope() PassScope { return PerBuild }

func (p *PassCheckSides) Requires() []string { return []string{"infer_types"} }

func (p *PassCheckSides) NoErrors() bool { return false }

type sideDecl struct {
	name  string
	side  ir.SideKind
	wired bool
}

func (p *PassCheckSides) Run(pc *PassContext) error {
	decls := map[ir.SymID]sideDecl{}
	for _, pkg := range pc.Pkgs {
		for _, f := range pkg.Files {
			if f.Hir == nil {
				continue
			}

			collectSideDecls(f.Hir.Statements, f.Hir.Side.Kind, false, decls)
		}
	}

	for _, pkg := range pc.Pkgs {
		for _, f := range pkg.Files {
			if f.Hir == nil {
				continue
			}

			fileSide := f.Hir.Side.Kind
			if fileSide != ir.SideFrontend && fileSide != ir.SideBackend {
				continue
			}

			check := func(sym ir.SymID, span diag.TextSpan) {
				decl, ok := decls[sym]
				if !ok || decl.wired || decl.side == fileSide {
					return
				}

				if decl.side != ir.SideFrontend && decl.side != ir.SideBackend {
					return
				}

				pc.Diag.Report(diag.ErrCrossSideReference, span, decl.name, sideName(decl.side), sideName(fileSide))
			}

			ir.WalkStmts(f.Hir.Statements, func(n ir.Node) ir.WalkAction {
				switch x := n.(type) {
				case *ir.VarRef:
					check(x.Ref.Sym, x.Ref.Span)
				case *ir.FieldAccessExpr:
					if x.ResolvedSym != 0 && len(x.Fields) > 0 {
						check(x.ResolvedSym, x.Fields[len(x.Fields)-1].Span)
					}
				}

				return ir.WalkContinue
			})
		}
	}

	return nil
}

func collectSideDecls(stmts []ir.Stmt, fileSide ir.SideKind, wired bool, out map[ir.SymID]sideDecl) {
	for _, st := range stmts {
		switch n := st.(type) {
		case *ir.FuncDeclStmt:
			side := fileSide
			if n.Side != nil {
				side = n.Side.Kind
			}

			if n.Name.Sym != 0 {
				out[n.Name.Sym] = sideDecl{name: n.Name.Name, side: side, wired: wired || n.IsWired}
			}

		case *ir.VarDeclStmt:
			for _, tgt := range n.Targets {
				if tgt.Name != nil && tgt.Name.Sym != 0 {
					out[tgt.Name.Sym] = sideDecl{name: tgt.Name.Name, side: fileSide, wired: wired || n.IsWired}
				}
			}

		case *ir.WireGroupStmt:
			collectSideDecls(n.Stmts, fileSide, true, out)
		}
	}
}
