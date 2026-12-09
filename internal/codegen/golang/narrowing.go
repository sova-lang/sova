package golang

import (
	"sova/internal/codegen"
	"sova/internal/ir"

	"github.com/dave/jennifer/jen"
)

func noneNarrowedSymbol(ctx *codegen.EmitContext, pkg *ir.PackageContext, cond ir.Expr) (ir.SymID, bool) {
	bin, ok := cond.(*ir.BinaryExpr)
	if !ok || (bin.Op != ir.OpNeq && bin.Op != ir.OpEq) {
		return 0, false
	}

	var ref *ir.VarRef
	if _, isNone := bin.Right.(*ir.LitNone); isNone {
		ref, _ = bin.Left.(*ir.VarRef)
	} else if _, isNone := bin.Left.(*ir.LitNone); isNone {
		ref, _ = bin.Right.(*ir.VarRef)
	}

	if ref == nil || ref.Ref.Sym == 0 || !ctx.Types.IsTypeOfKind(ref.GetType(), ir.TK_Option) {
		return 0, false
	}

	sym, ok := pkg.Syms.GetByID(ref.Ref.Sym)
	if !ok || !ctx.Types.IsTypeOfKind(sym.Typ, ir.TK_Option) {
		return 0, false
	}

	return ref.Ref.Sym, bin.Op == ir.OpNeq
}

func (e *CodeEmitter) emitNarrowedBlock(ctx *codegen.EmitContext, pkg *ir.PackageContext, f *ir.File, g *jen.Group, sym ir.SymID, stmts []ir.Stmt) {
	if _, _, member := e.classMemberLookup(ctx, sym); sym == 0 || member {
		e.emitBlock(ctx, pkg, f, g, stmts)
		return
	}

	original := symName(ctx, sym)
	narrowed := ctx.Names.RandName("_opt_narrowed_")
	g.Id(narrowed).Op(":=").Op("*").Id(original)
	g.Id("_").Op("=").Id(narrowed)
	ctx.Names.ReplaceMangledName(sym, narrowed)
	defer ctx.Names.ReplaceMangledName(sym, original)
	e.emitBlock(ctx, pkg, f, g, stmts)
}

func (e *CodeEmitter) isClassMemberRef(ctx *codegen.EmitContext, expr ir.Expr) bool {
	ref, ok := expr.(*ir.VarRef)
	if !ok {
		return false
	}

	_, _, member := e.classMemberLookup(ctx, ref.Ref.Sym)
	return member
}
