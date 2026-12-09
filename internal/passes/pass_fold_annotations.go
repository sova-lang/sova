package passes

import (
	"sova/internal/diag"
	"sova/internal/ir"
	"strconv"
	"strings"
)

type PassFoldAnnotations struct{}

func (p *PassFoldAnnotations) Name() string       { return "fold_annotations" }

func (p *PassFoldAnnotations) Scope() PassScope   { return PerPackage }

func (p *PassFoldAnnotations) Requires() []string { return []string{"infer_types"} }

func (p *PassFoldAnnotations) NoErrors() bool     { return false }

func (p *PassFoldAnnotations) Run(pc *PassContext) error {
	for _, f := range pc.Pkg.Files {
		for _, st := range f.Hir.Statements {
			p.walkStmt(pc, st)
		}
	}

	return nil
}

func (p *PassFoldAnnotations) walkStmt(pc *PassContext, st ir.Stmt) {
	switch s := st.(type) {
	case *ir.FuncDeclStmt:
		p.foldList(pc, s.Annotations)
		p.foldParams(pc, s.Params)
	case *ir.VarDeclStmt:
		p.foldList(pc, s.Annotations)
	case *ir.TypeDeclStmt:
		p.foldList(pc, s.Annotations)
		for _, fld := range s.Fields {
			p.foldList(pc, fld.Annotations)
			p.validateTagShape(pc, fld.Annotations, fld.Name.Name, s.Name.Name)
		}

		for _, m := range s.Methods {
			p.foldList(pc, m.Annotations)
			if m.Func != nil {
				p.foldList(pc, m.Func.Annotations)
			}
		}

		for _, c := range s.Ctors {
			p.foldList(pc, c.Annotations)
		}
	}
}

func (p *PassFoldAnnotations) foldParams(pc *PassContext, params []*ir.FuncParam) {
	for _, param := range params {
		if param == nil {
			continue
		}

		for i := range param.Annotations {
			if isWireBindingAnnotation(param.Annotations[i].Name.Name) {
				p.foldList(pc, param.Annotations[i:i+1])
			}
		}
	}
}

func isWireBindingAnnotation(name string) bool {
	switch name {
	case "query", "path", "header", "cookie", "body":
		return true
	}

	return false
}

func (p *PassFoldAnnotations) foldList(pc *PassContext, annos []ir.Annotation) {
	for i := range annos {
		a := &annos[i]
		a.ResolvedArgs = make([]ir.AnnotationValue, 0, len(a.Args))
		for _, arg := range a.Args {
			val, ok := foldAnnotationExpr(pc, arg)
			if !ok {
				pc.Diag.Report(diag.ErrAnnotationNotConst, arg.Span(), a.Name.Name)
				continue
			}

			a.ResolvedArgs = append(a.ResolvedArgs, val)
		}
	}
}

func (p *PassFoldAnnotations) validateTagShape(pc *PassContext, annos []ir.Annotation, fieldName, typeName string) {
	for i := range annos {
		a := &annos[i]
		if a.Name.Name != "structTag" {
			continue
		}

		ctx := fieldName
		if typeName != "" {
			ctx = typeName + "." + fieldName
		}

		if len(a.ResolvedArgs) != 2 {
			pc.Diag.Report(diag.ErrTagAnnotationMalformed, a.Name.Span, ctx)
			continue
		}

		if a.ResolvedArgs[0].Kind != ir.AnnotationValueString || a.ResolvedArgs[1].Kind != ir.AnnotationValueString {
			pc.Diag.Report(diag.ErrTagAnnotationMalformed, a.Name.Span, ctx)
			continue
		}

		if a.ResolvedArgs[0].Str == "" {
			pc.Diag.Report(diag.ErrTagAnnotationMalformed, a.Name.Span, ctx)
		}
	}
}

func foldAnnotationExpr(pc *PassContext, e ir.Expr) (ir.AnnotationValue, bool) {
	switch x := e.(type) {
	case *ir.LitString:
		return ir.AnnotationValue{Kind: ir.AnnotationValueString, Str: x.Value}, true
	case *ir.LitInt:
		return ir.AnnotationValue{Kind: ir.AnnotationValueInt, Int: x.Value}, true
	case *ir.LitBool:
		return ir.AnnotationValue{Kind: ir.AnnotationValueBool, Bool: x.Value}, true
	case *ir.BinaryExpr:
		if x.Op != ir.OpAdd {
			return ir.AnnotationValue{}, false
		}

		l, lok := foldAnnotationExpr(pc, x.Left)
		r, rok := foldAnnotationExpr(pc, x.Right)
		if !lok || !rok {
			return ir.AnnotationValue{}, false
		}

		if l.Kind == ir.AnnotationValueString && r.Kind == ir.AnnotationValueString {
			return ir.AnnotationValue{Kind: ir.AnnotationValueString, Str: l.Str + r.Str}, true
		}

		if l.Kind == ir.AnnotationValueInt && r.Kind == ir.AnnotationValueInt {
			return ir.AnnotationValue{Kind: ir.AnnotationValueInt, Int: l.Int + r.Int}, true
		}

		return ir.AnnotationValue{}, false
	case *ir.VarRef:
		if x.Ref.Sym == 0 {
			return ir.AnnotationValue{}, false
		}

		sym, ok := pc.Pkg.Syms.GetByID(x.Ref.Sym)
		if !ok || sym.Kind != ir.SK_Variable || !sym.IsConst() {
			return ir.AnnotationValue{}, false
		}

		init := findConstInitExpr(pc, sym.ID)
		if init == nil {
			return ir.AnnotationValue{}, false
		}

		return foldAnnotationExpr(pc, init)
	case *ir.GroupedExpr:
		return foldAnnotationExpr(pc, x.Expr)
	case *ir.StringTemplateExpr:
		var sb strings.Builder
		for _, part := range x.Parts {
			if part.Expr == nil {
				sb.WriteString(part.Lit)
				continue
			}

			val, ok := foldAnnotationExpr(pc, part.Expr)
			if !ok {
				return ir.AnnotationValue{}, false
			}

			switch val.Kind {
			case ir.AnnotationValueString:
				sb.WriteString(val.Str)
			case ir.AnnotationValueInt:
				sb.WriteString(strconv.FormatInt(val.Int, 10))
			case ir.AnnotationValueBool:
				sb.WriteString(strconv.FormatBool(val.Bool))
			default:
				return ir.AnnotationValue{}, false
			}
		}

		return ir.AnnotationValue{Kind: ir.AnnotationValueString, Str: sb.String()}, true
	}

	return ir.AnnotationValue{}, false
}

func findConstInitExpr(pc *PassContext, sym ir.SymID) ir.Expr {
	for _, f := range pc.Pkg.Files {
		for _, st := range f.Hir.Statements {
			vd, ok := st.(*ir.VarDeclStmt)
			if !ok || !vd.IsConst || len(vd.Targets) != 1 {
				continue
			}

			if vd.Targets[0].Name == nil || vd.Targets[0].Name.Sym != sym {
				continue
			}

			return vd.Init
		}
	}

	return nil
}
