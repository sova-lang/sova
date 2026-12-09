package javascript

import (
	"sova/internal/codegen"
	"sova/internal/ir"
)

func jsParamName(ctx *codegen.EmitContext, pkg *ir.PackageContext, param *ir.FuncParam) string {
	name := symNameWithUnused(ctx, pkg, param.Name.Sym)
	if param.IsVariadic {
		return "..." + name
	}

	return name
}
