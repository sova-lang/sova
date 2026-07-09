package sidecar

import (
	"fmt"
	"sort"

	"sova/internal/ir"
)

// BuildInput is what the compiler feeds into Build. Kept as a
// dedicated struct (rather than a variadic call) so we can add
// future signals — reactive-field observers, wire-call registry,
// etc. — without churning every call site.
type BuildInput struct {
	// Packages is every package the compiler processed for this
	// unit, in stable order (the compiler passes them sorted).
	Packages []*ir.PackageContext

	// Types is the shared TypeTable holding every reachable Sova
	// type.
	Types *ir.TypeTable

	// Names is the mangler's mangled ↔ original oracle. Every
	// symbol we emit into the sidecar's `syms` table must have a
	// mangled entry here — otherwise we'd be referring to
	// something the debugger can never see in the emitted output.
	Names *ir.NameMap

	// Target names the codegen backend the sidecar is paired
	// with: "js" for output.js consumers, "go" for output.go.
	Target string

	// SovaInfo is optional compile-time metadata about the
	// compiler binary that produced the payload.
	SovaInfo SovaInfo
}

// Build walks the compiler's IR + name state and produces a
// Doc ready to be serialised. Pure function of its inputs: no
// side effects, no ordering assumptions on the debug adapter.
func Build(in BuildInput) *Doc {
	doc := &Doc{
		Version: SchemaVersion,
		Sova:    in.SovaInfo,
		Target:  in.Target,
		Syms:    map[string]SymInfo{},
		Types:   map[string]TypeInfo{},
	}

	b := &builder{
		in:        in,
		doc:       doc,
		scopeSeen: map[ir.ScopeID]int{},
	}

	b.collectSources()
	b.collectTypes()
	b.collectScopes()
	b.collectSyms()
	b.collectReactive()

	// Everything below is deterministic — the scopes list gets
	// sorted by ID, and the maps are keyed by identifier so JSON
	// marshalling with an explicit key order gives byte-stable
	// output. The debug adapters key off the strings, not
	// iteration order, so this is a "nice to have" for git diffs
	// and caches.
	sort.Slice(doc.Scopes, func(i, j int) bool {
		return doc.Scopes[i].ID < doc.Scopes[j].ID
	})

	return doc
}

type builder struct {
	in  BuildInput
	doc *Doc

	// scopeSeen maps IR ScopeID → sidecar Scope.ID. We assign
	// sidecar IDs sequentially so the JSON stays compact and
	// human-scannable — the raw IR ScopeIDs are allocation
	// counters that grow over the whole compilation.
	scopeSeen map[ir.ScopeID]int
	nextScope int
}

func (b *builder) collectSources() {
	seen := map[string]bool{}
	for _, pkg := range b.in.Packages {
		for _, f := range pkg.Files {
			if f.Filename != "" && !seen[f.Filename] {
				seen[f.Filename] = true
				b.doc.Sources = append(b.doc.Sources, f.Filename)
			}
		}
	}

	sort.Strings(b.doc.Sources)
}

func (b *builder) collectTypes() {
	if b.in.Types == nil {
		return
	}

	for _, ty := range b.in.Types.All() {
		switch ty.Kind {
		case ir.TK_Struct:
			b.addStruct(ty)
		case ir.TK_Enum:
			b.addEnum(ty)
		case ir.TK_Interface:
			b.addInterface(ty)
		}
	}
}

func (b *builder) addStruct(ty *ir.Type) {
	name := ty.Struct.Name
	if name == "" {
		return
	}

	key := qualify(ty.PackagePath, name)
	if _, ok := b.doc.Types[key]; ok {
		return
	}

	info := TypeInfo{
		Kind:    TypeKindStruct,
		Name:    name,
		Package: ty.PackagePath,
	}

	for _, f := range ty.Struct.Fields {
		info.Fields = append(info.Fields, FieldInfo{
			Name:     f.Name,
			Type:     b.typeName(f.Type),
			Private:  f.Private,
			Reactive: f.IsReactive,
		})
	}

	for _, m := range ty.Struct.Methods {
		info.Methods = append(info.Methods, b.methodInfo(m.Name, m.FuncTyp))
	}

	for _, impl := range ty.Struct.Implements {
		if impl == 0 {
			continue
		}

		implTy, ok := b.in.Types.GetByID(impl)
		if !ok || implTy.Kind != ir.TK_Interface {
			continue
		}

		info.Implements = append(info.Implements, qualify(implTy.PackagePath, implTy.Interface.Name))
	}

	b.doc.Types[key] = info
}

func (b *builder) addEnum(ty *ir.Type) {
	name := ty.Enum.Name
	if name == "" {
		return
	}

	key := qualify(ty.PackagePath, name)
	if _, ok := b.doc.Types[key]; ok {
		return
	}

	info := TypeInfo{
		Kind:    TypeKindEnum,
		Name:    name,
		Package: ty.PackagePath,
	}

	for _, c := range ty.Enum.Cases {
		info.Cases = append(info.Cases, CaseInfo{Name: c.Name})
	}

	for _, m := range ty.Enum.Methods {
		info.Methods = append(info.Methods, b.methodInfo(m.Name, m.Type))
	}

	b.doc.Types[key] = info
}

func (b *builder) addInterface(ty *ir.Type) {
	name := ty.Interface.Name
	if name == "" {
		return
	}

	key := qualify(ty.PackagePath, name)
	if _, ok := b.doc.Types[key]; ok {
		return
	}

	info := TypeInfo{
		Kind:    TypeKindInterface,
		Name:    name,
		Package: ty.PackagePath,
	}

	for _, s := range ty.Interface.Methods {
		info.Methods = append(info.Methods, b.methodInfo(s.Name, s.FuncTyp))
	}

	b.doc.Types[key] = info
}

func (b *builder) methodInfo(name string, funcTyp ir.TypID) MethodInfo {
	info := MethodInfo{Name: name}
	if funcTyp == 0 {
		return info
	}

	fnTy, ok := b.in.Types.GetByID(funcTyp)
	if !ok || fnTy.Kind != ir.TK_Function {
		return info
	}

	for _, p := range fnTy.Func.Params {
		info.Params = append(info.Params, FieldInfo{
			Name: p.Name.Name,
			Type: b.typeName(p.Type.Typ),
		})
	}

	info.Returns = b.typeName(fnTy.Func.ReturnType)
	return info
}

func (b *builder) collectScopes() {
	// The scope graph lives on each package. We assign a
	// contiguous sidecar ID space starting at 1; 0 stays
	// "no parent" so the JSON reads cleanly.
	b.nextScope = 1

	for _, pkg := range b.in.Packages {
		if pkg == nil || pkg.Scopes == nil {
			continue
		}

		// Emit the package root first so nested scopes have a
		// parent to reference. Scopes.Root is the package-level
		// scope ID.
		b.registerScope(pkg, pkg.Scopes.Root, ScopeKindPackage)

		// Then everything reachable by walking the scope
		// graph. We don't have a public iterator today; walk via
		// the symbol arena — every symbol carries an Owner scope,
		// and registerScope is idempotent so seeing the same
		// scope more than once is fine.
		for _, sym := range pkg.Syms.ByID() {
			if sym.Owner != 0 {
				b.registerScope(pkg, sym.Owner, ScopeKindBlock)
			}
		}
	}
}

func (b *builder) registerScope(pkg *ir.PackageContext, scope ir.ScopeID, kind ScopeKind) int {
	if id, ok := b.scopeSeen[scope]; ok {
		return id
	}

	sidecarID := b.nextScope
	b.nextScope++
	b.scopeSeen[scope] = sidecarID

	entry := Scope{
		ID:   sidecarID,
		Kind: kind,
	}

	if pkg != nil && pkg.Scopes != nil {
		if parent, hasParent := pkg.Scopes.ParentScope(scope); hasParent && parent != 0 {
			// Recurse to make sure the parent has an ID too.
			parentID := b.registerScope(pkg, parent, ScopeKindBlock)
			entry.Parent = parentID
		}
	}

	b.doc.Scopes = append(b.doc.Scopes, entry)
	return sidecarID
}

func (b *builder) collectSyms() {
	if b.in.Names == nil {
		return
	}

	for _, pkg := range b.in.Packages {
		if pkg == nil {
			continue
		}

		for id, sym := range pkg.Syms.ByID() {
			mangled, ok := b.in.Names.GetMangledName(id)
			if !ok || mangled == "" {
				continue
			}

			info := SymInfo{
				Original: sym.Name,
				Kind:     classifyKind(sym),
				Type:     b.typeName(sym.Typ),
			}

			if sc, ok := b.scopeSeen[sym.Owner]; ok {
				info.Scope = sc
			}

			b.doc.Syms[mangled] = info
		}
	}
}

func classifyKind(sym *ir.Symbol) SymKind {
	switch sym.Kind {
	case ir.SK_Package:
		return SymKindPackage
	case ir.SK_Function:
		if sym.Flags&ir.SF_TypeMethod != 0 {
			return SymKindMethod
		}

		return SymKindFunc
	case ir.SK_Variable:
		if sym.IsConst() && sym.Owner == 0 {
			return SymKindGlobal
		}

		return SymKindLocal
	}

	return SymKindOther
}

func (b *builder) collectReactive() {
	if b.in.Types == nil {
		return
	}

	for _, ty := range b.in.Types.All() {
		if ty.Kind != ir.TK_Struct {
			continue
		}

		owner := qualify(ty.PackagePath, ty.Struct.Name)
		for _, f := range ty.Struct.Fields {
			if !f.IsReactive {
				continue
			}

			b.doc.Reactive = append(b.doc.Reactive, ReactiveField{
				Owner:    owner,
				Field:    f.Name,
				Setter:   "set" + upperFirst(f.Name),
				Observer: "observe" + upperFirst(f.Name),
			})
		}
	}
}

// typeName renders a TypID into a Sova-side type string. Handles
// primitives, structural types recursively, and named types with
// qualified names. Best-effort — an unknown/zero type comes back
// as "".
func (b *builder) typeName(id ir.TypID) string {
	if id == 0 || b.in.Types == nil {
		return ""
	}

	ty, ok := b.in.Types.GetByID(id)
	if !ok {
		return ""
	}

	switch ty.Kind {
	case ir.TK_PrimitiveAny:
		return "any"
	case ir.TK_PrimitiveNone:
		return "none"
	case ir.TK_PrimitiveInt:
		return "int"
	case ir.TK_PrimitiveFloat:
		return "float"
	case ir.TK_PrimitiveBool:
		return "bool"
	case ir.TK_PrimitiveString:
		return "string"
	case ir.TK_PrimitiveChar:
		return "char"
	case ir.TK_PrimitiveByte:
		return "byte"
	case ir.TK_Option:
		return "option<" + b.typeName(ty.ElemType) + ">"
	case ir.TK_Slice:
		return "[]" + b.typeName(ty.ElemType)
	case ir.TK_Array:
		return fmt.Sprintf("[%d]%s", ty.Dim, b.typeName(ty.ElemType))
	case ir.TK_Map:
		return "map<" + b.typeName(ty.KeyType) + ", " + b.typeName(ty.ValueType) + ">"
	case ir.TK_Tuple:
		return "tuple"
	case ir.TK_Function:
		return "func"
	case ir.TK_Enum:
		return qualify(ty.PackagePath, ty.Enum.Name)
	case ir.TK_Struct:
		return qualify(ty.PackagePath, ty.Struct.Name)
	case ir.TK_Interface:
		return qualify(ty.PackagePath, ty.Interface.Name)
	case ir.TK_TypeParam:
		return ty.ParamName
	case ir.TK_Chan:
		return "chan<" + b.typeName(ty.ElemType) + ">"
	}

	return ""
}

func qualify(pkgPath, name string) string {
	if pkgPath == "" {
		return name
	}

	return pkgPath + "." + name
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}

	c := s[0]
	if c >= 'a' && c <= 'z' {
		c -= 32
	}

	return string(c) + s[1:]
}
