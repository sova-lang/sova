package codegen

import "sova/internal/ir"

// NeedsRuntimeFormat reports whether a value of the given type can hold an
// option, directly, nested in a collection or tuple, or behind `any`, and
// therefore has to pass through the backend's runtime formatter before it is
// printed or stringified.
func NeedsRuntimeFormat(types *ir.TypeTable, typ ir.TypID) bool {
	return needsRuntimeFormat(types, typ, map[ir.TypID]bool{})
}

func needsRuntimeFormat(types *ir.TypeTable, typ ir.TypID, visiting map[ir.TypID]bool) bool {
	if typ == 0 || types == nil {
		return true
	}

	if visiting[typ] {
		return false
	}

	t, ok := types.GetByID(typ)
	if !ok {
		return true
	}

	visiting[typ] = true
	defer delete(visiting, typ)

	switch t.Kind {
	case ir.TK_Option, ir.TK_PrimitiveAny, ir.TK_PrimitiveNone, ir.TK_TypeParam:
		return true
	case ir.TK_Slice, ir.TK_Array:
		return needsRuntimeFormat(types, t.ElemType, visiting)
	case ir.TK_Map:
		return needsRuntimeFormat(types, t.KeyType, visiting) || needsRuntimeFormat(types, t.ValueType, visiting)
	case ir.TK_Tuple:
		for _, field := range t.Fields {
			if needsRuntimeFormat(types, field.Type, visiting) {
				return true
			}
		}
	}

	return false
}
