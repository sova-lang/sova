package golang

import (
	"sova/internal/codegen"
	"sova/internal/ir"

	"github.com/dave/jennifer/jen"
)

func goParamType(ctx *codegen.EmitContext, pkg *ir.PackageContext, tt *ir.TypeTable, param *ir.FuncParam) jen.Code {
	paramType := typeToGoWithContext(ctx, pkg, tt, param.Type.Typ)
	if param.IsVariadic {
		return jen.Op("...").Add(paramType)
	}

	return paramType
}
