package ir

import (
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"

	"sova/internal/diag"
	"sova/internal/parser"
)

func parseForTest(t *testing.T, src string) (*File, *diag.DiagnosticsBag) {
	t.Helper()
	bag := diag.NewBag()
	lexer := parser.NewSovaLexer(antlr.NewInputStream(src))
	lexer.RemoveErrorListeners()
	lexer.AddErrorListener(diag.NewAntlrErrorListener("test.sova", bag))
	psr := parser.NewSovaParser(antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel))
	psr.RemoveErrorListeners()
	psr.AddErrorListener(diag.NewAntlrErrorListener("test.sova", bag))
	file, _ := NewVisitor("test.sova", NewIdAlloc(), bag).Visit(psr.File()).(*File)
	return file, bag
}

func requireClean(t *testing.T, src string) *File {
	t.Helper()
	file, bag := parseForTest(t, src)
	if bag.Errored() || file == nil {
		var msgs []string
		for _, d := range bag.Diagnostics() {
			msgs = append(msgs, d.Msg)
		}

		t.Fatalf("unexpected diagnostics for:\n%s\n%s", src, strings.Join(msgs, "\n"))
	}

	return file
}

func renderTypeRef(ref *TypeRef) string {
	if ref == nil {
		return ""
	}

	switch ref.Kind {
	case TK_PrimitiveInt:
		return "int"
	case TK_PrimitiveString:
		return "string"
	case TK_Option:
		return "option<" + renderTypeRef(ref.Elem) + ">"
	case TK_Slice:
		return "[]" + renderTypeRef(ref.Elem)
	case TK_Map:
		return "map<" + renderTypeRef(ref.Key) + "," + renderTypeRef(ref.Value) + ">"
	case TK_Chan:
		return "chan<" + renderTypeRef(ref.Elem) + ">"
	}

	if len(ref.TypeArgs) == 0 {
		return ref.CustomName
	}

	args := make([]string, len(ref.TypeArgs))
	for i, arg := range ref.TypeArgs {
		args[i] = renderTypeRef(arg)
	}

	return ref.CustomName + "<" + strings.Join(args, ",") + ">"
}

func TestNestedGenericClosersInVarAnnotations(t *testing.T) {
	cases := map[string]string{
		"let a: option<option<int>> = none":              "option<option<int>>",
		"let a: map<string, option<int>> = {}":           "map<string,option<int>>",
		"let a: Box<Box<int>> = none":                    "Box<Box<int>>",
		"let a: []option<map<string, int>> = []":         "[]option<map<string,int>>",
		"let a: A<B<C<int>>> = none":                     "A<B<C<int>>>",
		"let a: A<B<C<D<int>>>> = none":                  "A<B<C<D<int>>>>",
		"let a: option<option<int> > = none":             "option<option<int>>",
		"let a: Pair<Box<int>, Box<string>> = none":      "Pair<Box<int>,Box<string>>",
		"let a: chan<option<int>> = none":                "chan<option<int>>",
		"let a: map<string, map<string, Box<int>>> = {}": "map<string,map<string,Box<int>>>",
	}

	for src, want := range cases {
		file := requireClean(t, src)
		decl, ok := file.Statements[0].(*VarDeclStmt)
		if !ok {
			t.Fatalf("%s: expected VarDeclStmt, got %T", src, file.Statements[0])
		}

		if got := renderTypeRef(decl.Targets[0].TypeAnn); got != want {
			t.Fatalf("%s: got type %s, want %s", src, got, want)
		}
	}
}

func TestNestedGenericClosersInDeclarations(t *testing.T) {
	sources := []string{
		"func f(b: Box<Box<int>>): option<option<int>> { return none }",
		"func f<T>(b: Box<Box<T>>): Box<Box<T>> { return b }",
		"type Holder<T> {\n    inner: Box<Box<T>>\n    func get(): option<Box<T>> { return none }\n}",
		"interface Source<T> {\n    func next(): option<Box<T>>\n}",
		"using Nested = Box<Box<int>>",
		"extern \"strings\" {\n    func Split(s: string): option<Box<int>> = \"Split\"\n}",
		"wire func load(): option<map<string, Box<int>>> { return none }",
		"let f: func(x: Box<int>): option<option<int>> = none",
	}

	for _, src := range sources {
		requireClean(t, src)
	}
}

func TestNestedGenericClosersInExpressions(t *testing.T) {
	sources := []string{
		"func main() { let b = new Box<Box<int>>(new Box<int>(3)) }",
		"func main() { let b = id::<Box<int>>(x) }",
		"func main() { let b = id::<Box<Box<int>>>(x) }",
		"func main() { let b = id<Box<Box<int>>>(x) }",
		"func main() { id<option<option<int>>>(x) }",
		"func main() { let c = chan<option<int>>(2) }",
		"func main() { let ok = x as option<Box<int>> }",
		"func main() { let ok = x instanceof Box<Box<int>> }",
	}

	for _, src := range sources {
		requireClean(t, src)
	}
}

func TestShiftOperatorsStillParse(t *testing.T) {
	file := requireClean(t, "let a = 8 >> 1\nlet b = 8 > 1\nlet c = 1 << 3\nlet d = 8 >= 1\nlet e = a >> b >> c\nlet f = 1 < 2 >> 1")
	wantOps := []Op{OpShr, OpGt, OpShl, OpGte, OpShr, OpLt}
	for i, want := range wantOps {
		decl := file.Statements[i].(*VarDeclStmt)
		bin, ok := decl.Init.(*BinaryExpr)
		if !ok {
			t.Fatalf("statement %d: expected BinaryExpr, got %T", i, decl.Init)
		}

		if bin.Op != want {
			t.Fatalf("statement %d: got op %s, want %s", i, bin.Op, want)
		}
	}
}

func TestShiftAssignStillParses(t *testing.T) {
	file := requireClean(t, "func main() {\n    x >>= 1\n    x <<= 2\n    this.y >>= 3\n    xs[0] >>= 4\n}")
	body := file.Statements[0].(*FuncDeclStmt).Body.Stmts
	assign := body[0].(*ExprStmt).Expr.(*AssignmentExpr)
	if assign.Op != OpShrEq {
		t.Fatalf("got op %s, want %s", assign.Op, OpShrEq)
	}

	field := body[2].(*FieldAssignmentStmt)
	if field.Op != OpShrEq {
		t.Fatalf("got field op %s, want %s", field.Op, OpShrEq)
	}
}

func TestSplitShiftOperatorsAreRejected(t *testing.T) {
	for _, src := range []string{"let a = 8 > > 1", "func main() { x > >= 1 }"} {
		_, bag := parseForTest(t, src)
		found := false
		for _, d := range bag.Diagnostics() {
			if d.DiagnosticCode == diag.ErrInvalidOperator {
				found = true
			}
		}

		if !found {
			t.Fatalf("%s: expected an invalid operator diagnostic", src)
		}
	}
}

func TestSplitShiftInExpressionPositionsDoesNotPanic(t *testing.T) {
	sources := []string{
		"func main() { print(8 > > 1) }",
		"func main() { let a = [1 > > 1] }",
		"func main() { return 1 > > 2 }",
	}

	for _, src := range sources {
		_, bag := parseForTest(t, src)
		if !bag.Errored() {
			t.Fatalf("%s: expected diagnostics", src)
		}
	}
}
