package ir

import (
	"fmt"
	"strings"
)

func typeArgsKey(args []TypID) string {
	if len(args) == 0 {
		return ""
	}

	parts := make([]string, len(args))
	for i, arg := range args {
		parts[i] = fmt.Sprintf("%d", arg)
	}

	return "<" + strings.Join(parts, ",") + ">"
}

func (t *TypeTable) refreshInstance(inst *Type) {
	base, ok := t.byID[inst.GenericBase]
	if !ok {
		return
	}

	inst.Struct = base.Struct
	inst.Interface = base.Interface
	inst.Extern = base.Extern
	inst.TypeParams = base.TypeParams
	inst.PackagePath = base.PackagePath
}

// InstanceOf returns the instantiation of the generic struct or interface base
// with the given type arguments. It returns base itself when base is not generic,
// when the arity does not match or when an argument is unresolved.
func (t *TypeTable) InstanceOf(base TypID, args []TypID) TypID {
	baseTy, ok := t.byID[base]
	if !ok || len(args) == 0 {
		return base
	}

	if baseTy.GenericBase != 0 {
		return base
	}

	if baseTy.Kind != TK_Struct && baseTy.Kind != TK_Interface {
		return base
	}

	if len(baseTy.TypeParams) != len(args) {
		return base
	}

	for _, arg := range args {
		if arg == 0 {
			return base
		}
	}

	inst := &Type{
		Kind:        baseTy.Kind,
		PackagePath: baseTy.PackagePath,
		Struct:      StructInfo{Name: baseTy.Struct.Name},
		Interface:   InterfaceInfo{Name: baseTy.Interface.Name},
		GenericBase: base,
		TypeArgs:    append([]TypID(nil), args...),
	}

	inst.Key = generateTypeKey(inst)
	id := t.DeclareType(inst)
	if declared, ok := t.byID[id]; ok && declared.GenericBase != 0 {
		t.refreshInstance(declared)
	}

	return id
}

// GenericBaseOf returns the generic declaration a type instance was created from,
// or the type itself when it is not an instance.
func (t *TypeTable) GenericBaseOf(id TypID) TypID {
	if ty, ok := t.byID[id]; ok && ty.GenericBase != 0 {
		return ty.GenericBase
	}

	return id
}

// InstanceSubstitution maps the type parameter names of a generic type instance
// to its type arguments. It returns nil for types that are not instances.
func (t *TypeTable) InstanceSubstitution(id TypID) map[string]TypID {
	ty, ok := t.GetByID(id)
	if !ok || ty.GenericBase == 0 || len(ty.TypeParams) != len(ty.TypeArgs) {
		return nil
	}

	sub := make(map[string]TypID, len(ty.TypeArgs))
	for i, name := range ty.TypeParams {
		sub[name] = ty.TypeArgs[i]
	}

	return sub
}

// Substitute replaces type parameters inside typID according to sub, rebuilding
// composite, function and generic instance types as needed.
func (t *TypeTable) Substitute(typID TypID, sub map[string]TypID) TypID {
	if typID == 0 || len(sub) == 0 {
		return typID
	}

	ty, ok := t.GetByID(typID)
	if !ok {
		return typID
	}

	switch ty.Kind {
	case TK_TypeParam:
		if mapped, hit := sub[ty.ParamName]; hit && mapped != 0 {
			return mapped
		}

		return typID
	case TK_Slice:
		return t.SliceOf(t.Substitute(ty.ElemType, sub))
	case TK_Array:
		return t.ArrayOf(t.Substitute(ty.ElemType, sub), ty.Dim)
	case TK_Option:
		return t.OptionOf(t.Substitute(ty.ElemType, sub))
	case TK_Map:
		return t.MapOf(t.Substitute(ty.KeyType, sub), t.Substitute(ty.ValueType, sub))
	case TK_Chan:
		return t.ChanOf(t.Substitute(ty.ElemType, sub))
	case TK_Tuple:
		fields := make([]TupleField, len(ty.Fields))
		for i, f := range ty.Fields {
			fields[i] = TupleField{Name: f.Name, Type: t.Substitute(f.Type, sub)}
		}

		return t.TupleOf(fields...)
	case TK_Function:
		changed := false
		params := make([]*FuncParam, len(ty.Func.Params))
		for i, p := range ty.Func.Params {
			if p == nil || p.Type == nil {
				params[i] = p
				continue
			}

			substituted := t.Substitute(p.Type.Typ, sub)
			if substituted == p.Type.Typ {
				params[i] = p
				continue
			}

			clone := *p
			clone.Type = &TypeRef{Typ: substituted}
			params[i] = &clone
			changed = true
		}

		ret := t.Substitute(ty.Func.ReturnType, sub)
		if !changed && ret == ty.Func.ReturnType {
			return typID
		}

		if ty.Func.IsAsync {
			return t.AsyncFuncOf(params, ret)
		}

		return t.FuncOf(params, ret)
	case TK_Struct, TK_Interface:
		if ty.GenericBase == 0 {
			return typID
		}

		args := make([]TypID, len(ty.TypeArgs))
		changed := false
		for i, arg := range ty.TypeArgs {
			args[i] = t.Substitute(arg, sub)
			if args[i] != arg {
				changed = true
			}
		}

		if !changed {
			return typID
		}

		return t.InstanceOf(ty.GenericBase, args)
	}

	return typID
}

// ContainsTypeParam reports whether typID mentions a generic type parameter,
// including inside the type arguments of generic instances.
func (t *TypeTable) ContainsTypeParam(typID TypID) bool {
	ty, ok := t.byID[typID]
	if !ok {
		return false
	}

	switch ty.Kind {
	case TK_TypeParam:
		return true
	case TK_Slice, TK_Array, TK_Option, TK_Chan:
		return t.ContainsTypeParam(ty.ElemType)
	case TK_Map:
		return t.ContainsTypeParam(ty.KeyType) || t.ContainsTypeParam(ty.ValueType)
	case TK_Tuple:
		for _, f := range ty.Fields {
			if t.ContainsTypeParam(f.Type) {
				return true
			}
		}
	case TK_Function:
		for _, p := range ty.Func.Params {
			if p != nil && p.Type != nil && t.ContainsTypeParam(p.Type.Typ) {
				return true
			}
		}

		return t.ContainsTypeParam(ty.Func.ReturnType)
	case TK_Struct, TK_Interface:
		for _, arg := range ty.TypeArgs {
			if t.ContainsTypeParam(arg) {
				return true
			}
		}
	}

	return false
}
