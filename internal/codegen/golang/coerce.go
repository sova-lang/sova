package golang

import (
	"sova/internal/codegen"
	"sova/internal/ir"

	"github.com/dave/jennifer/jen"
)

func (e *CodeEmitter) wrapInOption(ctx *codegen.EmitContext, pkg *ir.PackageContext, elemType ir.TypID, expr jen.Code) jen.Code {
	tempVar := e.hk.NewTemp()
	elemGo := typeToGoWithContext(ctx, pkg, ctx.Types, elemType)
	return jen.Func().Params().Op("*").Add(elemGo).Block(
		jen.Var().Id(tempVar).Add(elemGo).Op("=").Add(expr),
		jen.Return(jen.Op("&").Id(tempVar)),
	).Call()
}

func isOptionType(tt *ir.TypeTable, id ir.TypID) bool {
	ty, ok := tt.GetByID(id)
	return ok && ty.Kind == ir.TK_Option
}

func isNoneType(tt *ir.TypeTable, id ir.TypID) bool {
	ty, ok := tt.GetByID(id)
	return ok && ty.Kind == ir.TK_PrimitiveNone
}

func needsOptionWrap(tt *ir.TypeTable, dst, src ir.TypID) bool {
	if dst == 0 || src == 0 || !isOptionType(tt, dst) {
		return false
	}

	return !isOptionType(tt, src) && !isNoneType(tt, src)
}

func (e *CodeEmitter) coerceSliceToAny(ctx *codegen.EmitContext, pkg *ir.PackageContext, dst, src ir.TypID, expr jen.Code) jen.Code {
	dstTy, ok := ctx.Types.GetByID(dst)
	if !ok || dstTy.Kind != ir.TK_Slice || dstTy.ElemType != ctx.Types.PrimAny() {
		return nil
	}

	srcTy, ok := ctx.Types.GetByID(src)
	if !ok || (srcTy.Kind != ir.TK_Slice && srcTy.Kind != ir.TK_Array) || srcTy.ElemType == ctx.Types.PrimAny() || srcTy.ElemType == 0 {
		return nil
	}

	if typeContainsTypeParam(ctx.Types, srcTy.ElemType) {
		return nil
	}

	return jen.Func().Params().Index().Any().Block(
		jen.Id("__src").Op(":=").Add(expr),
		jen.Id("__out").Op(":=").Make(jen.Index().Any(), jen.Len(jen.Id("__src"))),
		jen.For(jen.List(jen.Id("__i"), jen.Id("__v")).Op(":=").Range().Id("__src")).Block(
			jen.Id("__out").Index(jen.Id("__i")).Op("=").Id("__v"),
		),
		jen.Return(jen.Id("__out")),
	).Call()
}

func (e *CodeEmitter) coerceValue(ctx *codegen.EmitContext, pkg *ir.PackageContext, dst, src ir.TypID, expr jen.Code) jen.Code {
	if dst == 0 || src == 0 || dst == src {
		return expr
	}

	if needsOptionWrap(ctx.Types, dst, src) {
		dstTy, _ := ctx.Types.GetByID(dst)
		return e.wrapInOption(ctx, pkg, dstTy.ElemType, e.coerceValue(ctx, pkg, dstTy.ElemType, src, expr))
	}

	if conv := goNumericConversionWrapper(dst, src, ctx.Types, expr); conv != nil {
		return conv
	}

	if dst == ctx.Types.PrimAny() {
		if conv := goAnyBoxWrapper(src, ctx.Types, expr); conv != nil {
			return conv
		}

		if conv := wrapOptionWideningToAny(ctx, dst, src, expr); conv != nil {
			return conv
		}
	}

	if conv := e.coerceStructural(ctx, pkg, dst, src, expr); conv != nil {
		return conv
	}

	return expr
}

func (e *CodeEmitter) coerceLiteralElement(ctx *codegen.EmitContext, pkg *ir.PackageContext, f *ir.File, elemTyp ir.TypID, elem ir.Expr) jen.Code {
	built := e.buildExpr(ctx, pkg, f, elem)
	if elemTyp == 0 {
		return built
	}

	if isErasedToAny(ctx, elemTyp) {
		return wrapPrimitiveForAny(ctx, elem, built)
	}

	if needsOptionWrap(ctx.Types, elemTyp, elem.GetType()) {
		return e.coerceValue(ctx, pkg, elemTyp, elem.GetType(), built)
	}

	return built
}

func (e *CodeEmitter) coerceStructural(ctx *codegen.EmitContext, pkg *ir.PackageContext, dst, src ir.TypID, expr jen.Code) jen.Code {
	if dst == 0 || src == 0 || dst == src {
		return nil
	}

	if typeContainsTypeParam(ctx.Types, src) && !typeContainsTypeParam(ctx.Types, dst) {
		if conv := convertErasedGenericReturn(ctx, pkg, src, dst, jen.Parens(expr)); conv != nil {
			return conv
		}
	}

	return e.coerceSliceToAny(ctx, pkg, dst, src, expr)
}

func (e *CodeEmitter) buildTupleSlot(ctx *codegen.EmitContext, pkg *ir.PackageContext, f *ir.File, expr ir.Expr, slotType ir.TypID) jen.Code {
	built := e.buildExpr(ctx, pkg, f, expr)
	src := expr.GetType()

	if slotType != 0 && isOptionType(ctx.Types, slotType) && (src == 0 || isNoneType(ctx.Types, src)) {
		return jen.Parens(typeToGoWithContext(ctx, pkg, ctx.Types, slotType)).Call(jen.Nil())
	}

	if slotType == 0 || typeContainsTypeParam(ctx.Types, slotType) {
		return wrapPrimitiveForAny(ctx, expr, built)
	}

	coerced := e.coerceValue(ctx, pkg, slotType, src, built)
	if slotType == ctx.Types.PrimAny() {
		return coerced
	}

	if name := goNumericPrimitiveName(slotType, ctx.Types); name != "" {
		return jen.Id(name).Parens(coerced)
	}

	return coerced
}

func (e *CodeEmitter) buildTupleValues(ctx *codegen.EmitContext, pkg *ir.PackageContext, f *ir.File, exprs []ir.Expr, tupleType ir.TypID) jen.Code {
	var fields []ir.TupleField
	if ty, ok := ctx.Types.GetByID(tupleType); ok && ty.Kind == ir.TK_Tuple {
		fields = ty.Fields
	}

	values := make([]jen.Code, len(exprs))
	for i, expr := range exprs {
		var slotType ir.TypID
		if i < len(fields) {
			slotType = fields[i].Type
		}

		values[i] = e.buildTupleSlot(ctx, pkg, f, expr, slotType)
	}

	return jen.Index().Any().Values(values...)
}

func (e *CodeEmitter) currentReturnType(ctx *codegen.EmitContext) *ir.Type {
	if e.currentFunc == nil || e.currentFunc.ReturnType == nil {
		return nil
	}

	ty, ok := ctx.Types.GetByID(e.currentFunc.ReturnType.Typ)
	if !ok {
		return nil
	}

	return ty
}

func (e *CodeEmitter) buildReturnValue(ctx *codegen.EmitContext, pkg *ir.PackageContext, f *ir.File, result ir.Expr) jen.Code {
	expr := e.buildExpr(ctx, pkg, f, result)
	returnType := e.currentReturnType(ctx)
	if returnType == nil || !needsOptionWrap(ctx.Types, returnType.ID, result.GetType()) {
		return expr
	}

	return e.wrapInOption(ctx, pkg, returnType.ElemType, expr)
}

func (e *CodeEmitter) buildInstanceofExpr(ctx *codegen.EmitContext, pkg *ir.PackageContext, f *ir.File, x *ir.InstanceofExpr) *jen.Statement {
	if x.Target == nil || x.Target.Typ == 0 {
		return jen.False()
	}

	return jen.Func().Params().Bool().Block(
		jen.List(jen.Id("_"), jen.Id("__ok")).Op(":=").Any().Parens(e.buildExpr(ctx, pkg, f, x.Expr)).Assert(typeToGoWithContext(ctx, pkg, ctx.Types, x.Target.Typ)),
		jen.Return(jen.Id("__ok")),
	).Call()
}

func structNeedsStringer(s *ir.TypeDeclStmt) bool {
	for _, field := range s.Fields {
		if goExportedName(field.Name.Name) == "String" {
			return false
		}
	}

	for _, method := range s.Methods {
		if method.Func.Name.Name == "String" {
			return false
		}

		if method.Func.Name.Name == "toString" && len(method.Func.Params) > 0 {
			return false
		}
	}

	return true
}
