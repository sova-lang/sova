package javascript

import (
	"sova/internal/codegen"
	"sova/internal/ir"
)

func paramSymName(ctx *codegen.EmitContext, pkg *ir.PackageContext, sym ir.SymID) string {
	if sym != 0 {
		if name, ok := ctx.Names.GetMangledName(sym); ok {
			return name
		}
	}

	return symNameWithUnused(ctx, pkg, sym)
}

func jsParamName(ctx *codegen.EmitContext, pkg *ir.PackageContext, param *ir.FuncParam) string {
	name := paramSymName(ctx, pkg, param.Name.Sym)
	if param.IsVariadic {
		return "..." + name
	}

	return name
}
