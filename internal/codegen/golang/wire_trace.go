package golang

import "github.com/dave/jennifer/jen"

const wireTraceHeader = "X-Sova-Wire-Trace"

func emitWireTraceHelpers(block *jen.Group) {
	block.Add(jen.Var().Id("__sovaWireTraceStore").Qual("sync", "Map"))

	block.Add(jen.Func().Id("__sovaGoID").Params().Int64().Block(
		jen.Var().Id("buf").Index(jen.Lit(64)).Byte(),
		jen.Id("n").Op(":=").Qual("runtime", "Stack").Call(jen.Id("buf").Index(jen.Empty(), jen.Empty()), jen.False()),
		jen.Id("s").Op(":=").String().Call(jen.Id("buf").Index(jen.Lit(0), jen.Id("n"))),
		jen.If(jen.Len(jen.Id("s")).Op("<").Lit(10)).Block(jen.Return(jen.Lit(0))),
		jen.Id("s").Op("=").Id("s").Index(jen.Lit(10), jen.Empty()),
		jen.Id("j").Op(":=").Lit(0),
		jen.For(jen.Id("j").Op("<").Len(jen.Id("s")).Op("&&").Id("s").Index(jen.Id("j")).Op(">=").LitRune('0').Op("&&").Id("s").Index(jen.Id("j")).Op("<=").LitRune('9')).Block(jen.Id("j").Op("++")),
		jen.List(jen.Id("id"), jen.Id("_")).Op(":=").Qual("strconv", "ParseInt").Call(jen.Id("s").Index(jen.Empty(), jen.Id("j")), jen.Lit(10), jen.Lit(64)),
		jen.Return(jen.Id("id")),
	))

	block.Add(jen.Func().Id("__sovaSetCurrentWireTrace").Params(jen.Id("trace").String()).Block(
		jen.If(jen.Id("trace").Op("==").Lit("")).Block(jen.Return()),
		jen.Id("__sovaWireTraceStore").Dot("Store").Call(jen.Id("__sovaGoID").Call(), jen.Id("trace")),
	))

	block.Add(jen.Func().Id("__sovaClearCurrentWireTrace").Params().Block(
		jen.Id("__sovaWireTraceStore").Dot("Delete").Call(jen.Id("__sovaGoID").Call()),
	))

	block.Add(jen.Func().Id("__sovaCurrentWireTrace").Params().String().Block(
		jen.If(jen.List(jen.Id("v"), jen.Id("ok")).Op(":=").Id("__sovaWireTraceStore").Dot("Load").Call(jen.Id("__sovaGoID").Call()).Op(";").Id("ok")).Block(
			jen.If(jen.List(jen.Id("s"), jen.Id("okStr")).Op(":=").Id("v").Assert(jen.String()).Op(";").Id("okStr")).Block(
				jen.Return(jen.Id("s")),
			),
		),
		jen.Return(jen.Lit("")),
	))
}
