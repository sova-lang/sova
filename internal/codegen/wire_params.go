package codegen

import "sova/internal/ir"

// WireParamNeedsJSON reports whether a wire parameter of the given type travels as a JSON string when it is bound to a path segment, query parameter or header.
func WireParamNeedsJSON(tt *ir.TypeTable, typ ir.TypID) bool {
	if tt == nil || typ == 0 {
		return false
	}

	ty, ok := tt.GetByID(typ)
	if !ok {
		return false
	}

	switch ty.Kind {
	case ir.TK_Struct, ir.TK_Slice, ir.TK_Array, ir.TK_Map, ir.TK_Option, ir.TK_Tuple, ir.TK_Enum:
		return true
	}

	return false
}
