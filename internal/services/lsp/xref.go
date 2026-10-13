package lsp

import (
	"reflect"
	"sort"
	"sync"
	"unicode/utf8"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"sova/internal/diag"
	"sova/internal/ir"
	"sova/internal/services/compiler"
)

const xrefCacheKey = "lsp.xrefs"

type occurrence struct {
	span    diag.TextSpan
	isDecl  bool
	isWrite bool
}

type xrefIndex struct {
	symbols map[ir.SymID]*ir.Symbol
	refs    map[ir.SymID][]occurrence
	types   map[ir.TypID][]occurrence
	typeSym map[ir.TypID]ir.SymID
	byFile  map[string][]positionedSym
	wired   map[ir.SymID]wiredDecl
	sides   map[string]ir.SideKind
}

type wiredDecl struct {
	fn   *ir.FuncDeclStmt
	side ir.SideKind
}

type positionedSym struct {
	span diag.TextSpan
	sym  ir.SymID
}

type xrefHolder struct {
	once  sync.Once
	index *xrefIndex
}

var (
	typeDeclPtr    = reflect.TypeOf(&ir.TypeDeclStmt{})
	funcDeclPtr    = reflect.TypeOf(&ir.FuncDeclStmt{})
	enumDeclPtr    = reflect.TypeOf(&ir.EnumDeclStmt{})
	ifaceDeclPtr   = reflect.TypeOf(&ir.InterfaceDeclStmt{})
	nameRefType    = reflect.TypeOf(ir.NameRef{})
	fieldNameType  = reflect.TypeOf(ir.FieldName{})
	typeRefPtrType = reflect.TypeOf(&ir.TypeRef{})
	fieldAccessPtr = reflect.TypeOf(&ir.FieldAccessExpr{})
	assignExprPtr  = reflect.TypeOf(&ir.AssignmentExpr{})
	multiAssignPtr = reflect.TypeOf(&ir.MultiAssignmentStmt{})
	fieldAssignPtr = reflect.TypeOf(&ir.FieldAssignmentStmt{})
	nodeInterface  = reflect.TypeOf((*ir.Node)(nil)).Elem()
)

func installXrefCache(c *compiler.CompilerContext) {
	c.Cache[xrefCacheKey] = &xrefHolder{}
}

func xrefsOf(c *compiler.CompilerContext) *xrefIndex {
	if c == nil {
		return nil
	}

	holder, ok := c.Cache[xrefCacheKey].(*xrefHolder)
	if !ok {
		return buildXrefIndex(c)
	}

	holder.once.Do(func() {
		holder.index = buildXrefIndex(c)
	})
	return holder.index
}

func buildXrefIndex(c *compiler.CompilerContext) *xrefIndex {
	idx := &xrefIndex{
		symbols: map[ir.SymID]*ir.Symbol{},
		refs:    map[ir.SymID][]occurrence{},
		types:   map[ir.TypID][]occurrence{},
		typeSym: map[ir.TypID]ir.SymID{},
		byFile:  map[string][]positionedSym{},
		wired:   map[ir.SymID]wiredDecl{},
		sides:   map[string]ir.SideKind{},
	}

	for _, pkg := range c.Packages {
		for id, sym := range pkg.Syms.ByID() {
			idx.symbols[id] = sym
		}
	}

	w := &xrefWalker{idx: idx, types: c.TypeUniverse, seen: map[uintptr]bool{}, keys: map[occurrenceKey]bool{}}
	for _, pkg := range c.Packages {
		for _, f := range pkg.Files {
			if f.Hir != nil {
				idx.sides[f.Filename] = f.Hir.Side.Kind
				w.file = f.Hir
				w.walk(reflect.ValueOf(f.Hir), 0)
			}
		}
	}

	for sym, list := range idx.refs {
		sortOccurrences(list)
		for _, occ := range list {
			idx.byFile[occ.span.File] = append(idx.byFile[occ.span.File], positionedSym{span: occ.span, sym: sym})
		}
	}

	for typ, list := range idx.types {
		if sym, ok := idx.typeSym[typ]; ok {
			for _, occ := range list {
				idx.byFile[occ.span.File] = append(idx.byFile[occ.span.File], positionedSym{span: occ.span, sym: sym})
			}
		}
	}

	for _, list := range idx.types {
		sortOccurrences(list)
	}

	return idx
}

func sortOccurrences(list []occurrence) {
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i].span, list[j].span
		if a.File != b.File {
			return a.File < b.File
		}

		if a.StartLn != b.StartLn {
			return a.StartLn < b.StartLn
		}

		return a.StartCol < b.StartCol
	})
}

type occurrenceKey struct {
	sym  uint64
	kind int
	span diag.TextSpan
}

type xrefWalker struct {
	idx   *xrefIndex
	types *ir.TypeTable
	seen  map[uintptr]bool
	keys  map[occurrenceKey]bool

	writeOwner ir.NodeID
	file       *ir.File
}

func (w *xrefWalker) addSym(sym ir.SymID, span diag.TextSpan, owner ir.NodeID) {
	w.addSymKind(sym, span, owner, false)
}

func (w *xrefWalker) addSymKind(sym ir.SymID, span diag.TextSpan, owner ir.NodeID, write bool) {
	if sym == 0 || span.StartLn == 0 {
		return
	}

	key := occurrenceKey{sym: uint64(sym), span: span}
	if w.keys[key] {
		return
	}

	w.keys[key] = true
	isDecl := false
	if s, ok := w.idx.symbols[sym]; ok && owner != 0 && s.DeclN == owner {
		isDecl = true
	}

	isWrite := write || isDecl || (owner != 0 && owner == w.writeOwner)
	w.idx.refs[sym] = append(w.idx.refs[sym], occurrence{span: span, isDecl: isDecl, isWrite: isWrite})
}

func (w *xrefWalker) addType(typ ir.TypID, span diag.TextSpan) {
	if typ == 0 || span.StartLn == 0 {
		return
	}

	key := occurrenceKey{sym: uint64(typ), kind: 1, span: span}
	if w.keys[key] {
		return
	}

	w.keys[key] = true
	w.idx.types[typ] = append(w.idx.types[typ], occurrence{span: span})
}

func (w *xrefWalker) walk(v reflect.Value, owner ir.NodeID) {
	switch v.Kind() {
	case reflect.Interface:
		if !v.IsNil() {
			w.walk(v.Elem(), owner)
		}

	case reflect.Pointer:
		if v.IsNil() {
			return
		}

		ptr := v.Pointer()
		if w.seen[ptr] {
			return
		}

		w.seen[ptr] = true
		if v.Type().Implements(nodeInterface) && v.CanInterface() {
			n := v.Interface().(ir.Node)
			owner = n.ID()
			if v.Type() == assignExprPtr || v.Type() == multiAssignPtr {
				previous := w.writeOwner
				w.writeOwner = owner
				w.visitNode(v)
				w.walk(v.Elem(), owner)
				w.writeOwner = previous
				return
			}

			w.visitNode(v)
		}

		w.walk(v.Elem(), owner)
	case reflect.Struct:
		if v.Type() == nameRefType {
			w.addSym(ir.SymID(v.FieldByName("Sym").Uint()), spanOf(v.FieldByName("Span")), owner)
			return
		}

		if v.Type() == fieldNameType {
			return
		}

		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				w.walk(v.Field(i), owner)
			}
		}

	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			w.walk(v.Index(i), owner)
		}
	}
}

func (w *xrefWalker) visitNode(v reflect.Value) {
	switch v.Type() {
	case fieldAccessPtr:
		fa := v.Interface().(*ir.FieldAccessExpr)
		var recv ir.TypID
		if fa.Expr != nil {
			recv = fa.Expr.GetType()
		}

		w.addMemberChain(recv, fa.Fields, fa.ResolvedSym, fa.ID(), false)
	case fieldAssignPtr:
		fs := v.Interface().(*ir.FieldAssignmentStmt)
		var recv ir.TypID
		if s, ok := w.idx.symbols[fs.Receiver.Sym]; ok {
			recv = s.Typ
		}

		w.addMemberChain(recv, fs.Fields, 0, fs.ID(), true)

	case typeRefPtrType:
		tr := v.Interface().(*ir.TypeRef)
		if tr.CustomName != "" && tr.CustomName != "?" {
			w.addType(tr.Typ, typeNameSpan(tr))
		}

	case funcDeclPtr:
		fn := v.Interface().(*ir.FuncDeclStmt)
		if fn.IsWired && fn.Wire != nil && fn.Name.Sym != 0 {
			w.idx.wired[fn.Name.Sym] = wiredDecl{fn: fn, side: effectiveFuncSide(fn, w.file)}
		}

	case typeDeclPtr:
		w.mapTypeDecl(v.Interface().(*ir.TypeDeclStmt).Name.Sym)
	case enumDeclPtr:
		w.mapTypeDecl(v.Interface().(*ir.EnumDeclStmt).Name.Sym)
	case ifaceDeclPtr:
		w.mapTypeDecl(v.Interface().(*ir.InterfaceDeclStmt).Name.Sym)
	}
}

func (w *xrefWalker) addMemberChain(recv ir.TypID, fields []ir.FieldName, resolvedLast ir.SymID, owner ir.NodeID, writeLast bool) {
	for i, f := range fields {
		last := i == len(fields)-1
		sym, next := memberOf(w.types, recv, f.Name)
		if last && resolvedLast != 0 {
			sym = resolvedLast
		}

		w.addSymKind(sym, f.Span, owner, last && writeLast)
		recv = next
	}
}

func memberOf(types *ir.TypeTable, recv ir.TypID, name string) (ir.SymID, ir.TypID) {
	for depth := 0; recv != 0 && depth < 4; depth++ {
		ty, ok := types.GetByID(recv)
		if !ok {
			return 0, 0
		}

		switch ty.Kind {
		case ir.TK_Struct:
			for _, f := range ty.Struct.Fields {
				if f.Name == name {
					return f.Sym, f.Type
				}
			}

			for _, m := range ty.Struct.Methods {
				if m.Name == name {
					return m.Sym, 0
				}
			}

			return 0, 0
		case ir.TK_Option:
			recv = ty.ElemType
		default:
			return 0, 0
		}
	}

	return 0, 0
}

func (x *xrefIndex) symbolAt(file string, line, col int) (ir.SymID, diag.TextSpan) {
	if x == nil {
		return 0, diag.TextSpan{}
	}

	for _, entry := range x.byFile[file] {
		sp := entry.span
		if sp.StartLn == line && sp.EndLn == line && col >= sp.StartCol && col <= sp.EndCol {
			return entry.sym, sp
		}
	}

	return 0, diag.TextSpan{}
}

func (w *xrefWalker) mapTypeDecl(sym ir.SymID) {
	if s, ok := w.idx.symbols[sym]; ok && s.Typ != 0 {
		w.idx.typeSym[s.Typ] = sym
	}
}

func typeNameSpan(tr *ir.TypeRef) diag.TextSpan {
	span := tr.Span()
	if tr.CustomQualifier != "" {
		span.StartCol += utf8.RuneCountInString(tr.CustomQualifier) + 1
	}

	span.EndLn = span.StartLn
	span.EndCol = span.StartCol + utf8.RuneCountInString(tr.CustomName)
	return span
}

func spanOf(v reflect.Value) diag.TextSpan {
	return diag.TextSpan{
		File:     v.FieldByName("File").String(),
		StartLn:  int(v.FieldByName("StartLn").Int()),
		StartCol: int(v.FieldByName("StartCol").Int()),
		EndLn:    int(v.FieldByName("EndLn").Int()),
		EndCol:   int(v.FieldByName("EndCol").Int()),
	}
}

func (x *xrefIndex) occurrences(sym ir.SymID) []occurrence {
	if x == nil || sym == 0 {
		return nil
	}

	out := append([]occurrence(nil), x.refs[sym]...)
	if s, ok := x.symbols[sym]; ok && s.Typ != 0 && x.typeSym[s.Typ] == sym {
		out = append(out, x.types[s.Typ]...)
		sortOccurrences(out)
	}

	return out
}

func symbolAtCursor(c *compiler.CompilerContext, docURI uri.URI, pos protocol.Position) (ir.SymID, diag.TextSpan) {
	_, file, _ := lookupFileByURI(c, docURI)
	if file == nil {
		return 0, diag.TextSpan{}
	}

	name := filenameForHir(c, file)
	if sym, span := xrefsOf(c).symbolAt(name, int(pos.Line)+1, runeColumn(c, file, pos)+1); sym != 0 {
		return sym, span
	}

	if target := findCursorTarget(c, docURI, pos.Line, pos.Character); target != nil && target.sym != 0 {
		return target.sym, target.span
	}

	return 0, diag.TextSpan{}
}

func filenameForHir(c *compiler.CompilerContext, file *ir.File) string {
	for _, pkg := range c.Packages {
		for _, f := range pkg.Files {
			if f.Hir == file {
				return f.Filename
			}
		}
	}

	return ""
}
