package golang

import (
	"sova/internal/codegen"
	"sova/internal/ir"

	"github.com/dave/jennifer/jen"
)

func emitSovaErrorType(block *jen.Group) {
	block.Add(jen.Type().Id("sovaError").Struct(
		jen.Id("Message").String().Tag(map[string]string{"json": "message"}),
	))
	block.Add(jen.Func().Params(jen.Id("e").Op("*").Id("sovaError")).Id("message").Params().String().Block(
		jen.Return(jen.Id("e").Dot("Message")),
	))
	block.Add(jen.Func().Params(jen.Id("e").Op("*").Id("sovaError")).Id("Error").Params().String().Block(
		jen.Return(jen.Id("e").Dot("Message")),
	))
}

func emitSovaAnyIndex(block *jen.Group) {
	block.Add(jen.Func().Id("__sovaAnyIndex").Params(
		jen.Id("value").Any(),
		jen.Id("key").Any(),
	).Any().Block(
		jen.If(jen.Id("value").Op("==").Nil()).Block(jen.Return(jen.Nil())),
		jen.Switch(jen.Id("v").Op(":=").Id("value").Assert(jen.Id("type"))).Block(
			jen.Case(jen.Map(jen.String()).Any()).Block(
				jen.If(jen.List(jen.Id("k"), jen.Id("ok")).Op(":=").Id("key").Assert(jen.String()), jen.Id("ok")).Block(
					jen.Return(jen.Id("v").Index(jen.Id("k"))),
				),
				jen.Return(jen.Nil()),
			),
			jen.Case(jen.Map(jen.Any()).Any()).Block(
				jen.Return(jen.Id("v").Index(jen.Id("key"))),
			),
			jen.Case(jen.Index().Any()).Block(
				jen.Var().Id("idx").Int(),
				jen.Switch(jen.Id("k").Op(":=").Id("key").Assert(jen.Id("type"))).Block(
					jen.Case(jen.Int()).Block(jen.Id("idx").Op("=").Id("k")),
					jen.Case(jen.Int64()).Block(jen.Id("idx").Op("=").Int().Parens(jen.Id("k"))),
					jen.Default().Block(jen.Return(jen.Nil())),
				),
				jen.If(jen.Id("idx").Op("<").Lit(0).Op("||").Id("idx").Op(">=").Qual("", "len").Call(jen.Id("v"))).Block(
					jen.Return(jen.Nil()),
				),
				jen.Return(jen.Id("v").Index(jen.Id("idx"))),
			),
		),
		jen.Return(jen.Nil()),
	))
}

func emitSovaPrintable(block *jen.Group) {
	reflectType := func(name string) *jen.Statement { return jen.Qual("reflect", name) }
	value := jen.Id("v")
	typ := jen.Id("t")

	block.Add(jen.Func().Id("__sovaPrintable").Params(jen.Id("value").Any()).Any().Block(
		jen.If(jen.Id("value").Op("==").Nil()).Block(jen.Return(jen.Nil())),
		jen.Return(jen.Id("__sovaPrintableValue").Call(jen.Qual("reflect", "ValueOf").Call(jen.Id("value")))),
	))

	block.Add(jen.Func().Id("__sovaFormatsItself").Params(typ.Clone().Add(reflectType("Type"))).Bool().Block(
		jen.Id("stringer").Op(":=").Qual("reflect", "TypeOf").Call(jen.Parens(jen.Op("*").Qual("fmt", "Stringer")).Call(jen.Nil())).Dot("Elem").Call(),
		jen.Id("errorType").Op(":=").Qual("reflect", "TypeOf").Call(jen.Parens(jen.Op("*").Error()).Call(jen.Nil())).Dot("Elem").Call(),
		jen.Return(typ.Clone().Dot("Implements").Call(jen.Id("stringer")).Op("||").Add(typ.Clone()).Dot("Implements").Call(jen.Id("errorType"))),
	))

	block.Add(jen.Func().Id("__sovaNeedsPrintable").Params(typ.Clone().Add(reflectType("Type"))).Bool().Block(
		jen.Switch(typ.Clone().Dot("Kind").Call()).Block(
			jen.Case(reflectType("Pointer")).Block(
				jen.Return(jen.Op("!").Id("__sovaFormatsItself").Call(typ.Clone()).Op("&&").Add(typ.Clone()).Dot("Elem").Call().Dot("Kind").Call().Op("!=").Add(reflectType("Struct"))),
			),
			jen.Case(reflectType("Interface")).Block(jen.Return(jen.True())),
			jen.Case(reflectType("Slice"), reflectType("Array"), reflectType("Map")).Block(
				jen.Return(jen.Op("!").Id("__sovaFormatsItself").Call(typ.Clone()).Op("&&").Id("__sovaNeedsPrintable").Call(typ.Clone().Dot("Elem").Call())),
			),
		),
		jen.Return(jen.False()),
	))

	block.Add(jen.Func().Id("__sovaPrintableValue").Params(value.Clone().Add(reflectType("Value"))).Any().Block(
		jen.Switch(value.Clone().Dot("Kind").Call()).Block(
			jen.Case(reflectType("Pointer"), reflectType("Interface")).Block(
				jen.If(value.Clone().Dot("IsNil").Call()).Block(jen.Return(jen.Nil())),
				jen.If(value.Clone().Dot("Kind").Call().Op("==").Add(reflectType("Pointer")).Op("&&").Op("!").Id("__sovaNeedsPrintable").Call(value.Clone().Dot("Type").Call())).Block(
					jen.Return(value.Clone().Dot("Interface").Call()),
				),
				jen.Return(jen.Id("__sovaPrintableValue").Call(value.Clone().Dot("Elem").Call())),
			),
			jen.Case(reflectType("Slice"), reflectType("Array")).Block(
				jen.If(jen.Op("!").Id("__sovaNeedsPrintable").Call(value.Clone().Dot("Type").Call())).Block(
					jen.Return(value.Clone().Dot("Interface").Call()),
				),
				jen.Id("items").Op(":=").Make(jen.Index().Any(), value.Clone().Dot("Len").Call()),
				jen.For(jen.Id("i").Op(":=").Range().Id("items")).Block(
					jen.Id("items").Index(jen.Id("i")).Op("=").Id("__sovaPrintableValue").Call(value.Clone().Dot("Index").Call(jen.Id("i"))),
				),
				jen.Return(jen.Id("items")),
			),
			jen.Case(reflectType("Map")).Block(
				jen.If(jen.Op("!").Id("__sovaNeedsPrintable").Call(value.Clone().Dot("Type").Call())).Block(
					jen.Return(value.Clone().Dot("Interface").Call()),
				),
				jen.Id("anyType").Op(":=").Qual("reflect", "TypeOf").Call(jen.Parens(jen.Op("*").Any()).Call(jen.Nil())).Dot("Elem").Call(),
				jen.Id("out").Op(":=").Qual("reflect", "MakeMapWithSize").Call(
					jen.Qual("reflect", "MapOf").Call(value.Clone().Dot("Type").Call().Dot("Key").Call(), jen.Id("anyType")),
					value.Clone().Dot("Len").Call(),
				),
				jen.Id("iter").Op(":=").Add(value.Clone()).Dot("MapRange").Call(),
				jen.For(jen.Id("iter").Dot("Next").Call()).Block(
					jen.Id("item").Op(":=").Id("__sovaPrintableValue").Call(jen.Id("iter").Dot("Value").Call()),
					jen.Id("out").Dot("SetMapIndex").Call(jen.Id("iter").Dot("Key").Call(), jen.Qual("reflect", "ValueOf").Call(jen.Op("&").Id("item")).Dot("Elem").Call()),
				),
				jen.Return(jen.Id("out").Dot("Interface").Call()),
			),
		),
		jen.Return(value.Clone().Dot("Interface").Call()),
	))
}

func printableArg(ctx *codegen.EmitContext, arg jen.Code, typ ir.TypID) jen.Code {
	if ctx != nil && !codegen.NeedsRuntimeFormat(ctx.Types, typ) {
		return arg
	}

	return jen.Id("__sovaPrintable").Call(arg)
}

func printableArgs(ctx *codegen.EmitContext, args []jen.Code, argTypes []ir.TypID) []jen.Code {
	out := make([]jen.Code, len(args))
	for i, arg := range args {
		var typ ir.TypID
		if i < len(argTypes) {
			typ = argTypes[i]
		}

		out[i] = printableArg(ctx, arg, typ)
	}

	return out
}

func lookupBuiltinIntrinsic(ctx *codegen.EmitContext, callee ir.Expr) string {
	if ctx == nil || ctx.Cache == nil {
		return ""
	}

	raw, ok := ctx.Cache["builtin_intrinsics"]
	if !ok {
		return ""
	}

	intrinsics, ok := raw.(map[ir.SymID]string)
	if !ok {
		return ""
	}

	vr, ok := callee.(*ir.VarRef)
	if !ok || vr.Ref.Sym == 0 {
		return ""
	}

	return intrinsics[vr.Ref.Sym]
}

func emitBuiltinIntrinsicCall(ctx *codegen.EmitContext, intrinsic string, args []jen.Code, argTypes []ir.TypID) *jen.Statement {
	switch intrinsic {
	case "print":
		return jen.Qual("fmt", "Print").Call(printableArgs(ctx, args, argTypes)...)
	case "println":
		return jen.Qual("fmt", "Println").Call(printableArgs(ctx, args, argTypes)...)
	case "len":
		if len(args) != 1 {
			return nil
		}

		return jen.Id("int64").Call(jen.Qual("", "len").Call(args[0]))
	case "error":
		if len(args) != 1 {
			return nil
		}

		return jen.Op("&").Id("sovaError").Values(jen.Dict{
			jen.Id("Message"): args[0],
		})
	case "after":
		if len(args) != 1 {
			return nil
		}

		return jen.Func().Params().Chan().Any().Block(
			jen.Id("ch").Op(":=").Make(jen.Chan().Any(), jen.Lit(1)),
			jen.Qual("time", "AfterFunc").Call(
				jen.Qual("time", "Duration").Call(args[0]).Op("*").Qual("time", "Millisecond"),
				jen.Func().Params().Block(jen.Id("ch").Op("<-").Nil()),
			),
			jen.Return(jen.Id("ch")),
		).Call()
	case "every":
		if len(args) != 1 {
			return nil
		}

		return jen.Func().Params().Chan().Any().Block(
			jen.Id("ch").Op(":=").Make(jen.Chan().Any(), jen.Lit(1)),
			jen.Id("ticker").Op(":=").Qual("time", "NewTicker").Call(
				jen.Qual("time", "Duration").Call(args[0]).Op("*").Qual("time", "Millisecond"),
			),
			jen.Go().Func().Params().Block(
				jen.For().Range().Id("ticker").Dot("C").Block(
					jen.Select().Block(
						jen.Case(jen.Id("ch").Op("<-").Nil()).Empty(),
						jen.Default().Empty(),
					),
				),
			).Call(),
			jen.Return(jen.Id("ch")),
		).Call()
	}

	return nil
}
