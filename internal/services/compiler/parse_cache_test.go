package compiler

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"

	"sova/internal/diag"
	"sova/internal/ir"
	"sova/internal/parser"
)

func parseLL(content string) string {
	lexer := parser.NewSovaLexer(antlr.NewInputStream(content))
	lexer.RemoveErrorListeners()
	tokens := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	p := parser.NewSovaParser(tokens)
	p.RemoveErrorListeners()
	tree := p.File()
	return tree.ToStringTree(nil, p)
}

func sllErrors(content string) int {
	lexer := parser.NewSovaLexer(antlr.NewInputStream(content))
	lexer.RemoveErrorListeners()
	tokens := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	counter := &syntaxErrorCounter{DefaultErrorListener: antlr.NewDefaultErrorListener()}
	p := parser.NewSovaParser(tokens)
	p.RemoveErrorListeners()
	p.AddErrorListener(counter)
	p.GetInterpreter().SetPredictionMode(antlr.PredictionModeSLL)
	p.File()
	return counter.count
}

func TestSLLHandlesCallsBeforeBlocks(t *testing.T) {
	bodies := []string{
		"if ok() {\n g()\n}",
		"if a.ok(x) {\n g()\n} else if b() {\n h()\n}",
		"while more() {\n g()\n}",
		"for x in keys(m) {\n g(x)\n}",
		"for x in 0..count() {\n g(x)\n}",
		"switch kind() {\ncase 1:\n g()\n}",
		"g()\nh(1)\nm.n()",
		"if ok() {\n return Div() {\n Text(\"x\")\n }\n}",
	}

	for _, body := range bodies {
		src := "on shared\n\nfunc f() {\n" + body + "\n}\n"
		if n := sllErrors(src); n > 0 {
			t.Errorf("%q: SLL reported %d errors", body, n)
		}
	}
}

func TestComposableBodyAfterReturnSurvivesConditions(t *testing.T) {
	c := New()
	c.AddSource("view.sova", "on frontend\n\nfunc view() {\n    if ready() {\n        return Div() {\n            Text(\"x\")\n        }\n    }\n}\n")
	if c.Diag.Errored() {
		t.Fatalf("unexpected diagnostics: %v", c.Diag.Diagnostics())
	}

	var fn *ir.FuncDeclStmt
	for _, pkg := range c.Packages {
		for _, f := range pkg.Files {
			if f.Filename != "view.sova" {
				continue
			}

			for _, st := range f.Hir.Statements {
				if decl, ok := st.(*ir.FuncDeclStmt); ok {
					fn = decl
				}
			}
		}
	}

	if fn == nil || len(fn.Body.Stmts) != 1 {
		t.Fatalf("want one statement in view(), got %+v", fn)
	}

	ifStmt, ok := fn.Body.Stmts[0].(*ir.IfStmt)
	if !ok {
		t.Fatalf("want IfStmt, got %T", fn.Body.Stmts[0])
	}

	if _, ok := ifStmt.Cond.(*ir.FuncCallExpr); !ok {
		t.Fatalf("condition should be a plain call, got %T", ifStmt.Cond)
	}

	ret, ok := ifStmt.Then.Stmts[0].(*ir.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		t.Fatalf("want return with one result, got %T", ifStmt.Then.Stmts[0])
	}

	if _, ok := ret.Results[0].(*ir.ComposableCallExpr); !ok {
		t.Fatalf("return value should be a composable call, got %T", ret.Results[0])
	}
}

func TestNonCallExpressionStatementIsRejected(t *testing.T) {
	c := New()
	c.AddSource("bad.sova", "on shared\n\nfunc f() {\n    1 + 2\n}\n")
	for _, d := range c.Diag.Diagnostics() {
		if d.DiagnosticCode == diag.ErrNotAStatement {
			return
		}
	}

	t.Fatalf("want ErrNotAStatement, got %v", c.Diag.Diagnostics())
}

func TestTwoStageParseMatchesFullLL(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	var files []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}

		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".git" || d.Name() == ".output") {
			return fs.SkipDir
		}

		if !d.IsDir() && strings.HasSuffix(path, ".sova") {
			files = append(files, path)
		}

		return nil
	})

	if len(files) == 0 {
		t.Fatal("no .sova files found")
	}

	p := parser.NewSovaParser(nil)
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		parsed := parseSource(path, string(data))
		if got, want := parsed.tree.ToStringTree(nil, p), parseLL(string(data)); got != want {
			t.Errorf("%s: two-stage parse tree differs from full LL", path)
		}

		if len(parsed.diags) == 0 && sllErrors(string(data)) > 0 {
			t.Errorf("%s: SLL mispredicts and needs the LL fallback", path)
		}
	}

	t.Logf("compared %d files", len(files))
}

func TestParseCacheReusesAndSweeps(t *testing.T) {
	cache := NewParseCache()
	first := cache.get("a.sova", "on shared\n")
	if again := cache.get("a.sova", "on shared\n"); again != first {
		t.Fatal("identical content should hit the cache")
	}

	if other := cache.get("a.sova", "on backend\n"); other == first {
		t.Fatal("changed content must miss the cache")
	}

	for i := 0; i < 3; i++ {
		cache.Sweep()
	}

	if n := cache.Len(); n != 0 {
		t.Fatalf("unused entries should be swept, %d left", n)
	}
}

func TestCachedParseReplaysSyntaxErrors(t *testing.T) {
	cache := NewParseCache()
	for i := 0; i < 2; i++ {
		c := New()
		c.ParseCache = cache
		c.AddSource("broken.sova", "on shared\n\nfunc f() {\n    let = 1\n}\n")
		if !c.Diag.Errored() {
			t.Fatalf("run %d: syntax error not reported", i)
		}
	}
}

func TestEmptyFileDoesNotPanicTheVisitor(t *testing.T) {
	for _, content := range []string{"", "\n\n", "// only a comment\n"} {
		c := New()
		c.AddSource("empty.sova", content)
		for _, d := range c.Diag.Diagnostics() {
			if d.DiagnosticCode == diag.ErrVisitorPanic || d.DiagnosticCode == diag.ErrPreparsingFailed {
				t.Fatalf("%q: %s", content, d.Msg)
			}
		}
	}
}

func TestSubpackageImportResolvesRegardlessOfOrder(t *testing.T) {
	loader := func(c *CompilerContext, pkgPath string) error {
		if IsStdImport(pkgPath) {
			return nil
		}

		if pkgPath != "dep" {
			return fmt.Errorf("import %q: package not found", pkgPath)
		}

		c.AddSource("dep/a.sova", "package dep on shared\n\nfunc a(): int {\n    return 1\n}\n")
		c.AddSource("dep/client/b.sova", "package dep/client on shared\n\nfunc b(): int {\n    return 2\n}\n")
		return nil
	}

	for i := 0; i < 25; i++ {
		c := New()
		c.Loader = loader
		c.AddSource("app/main.sova", "package app on shared\n\nimport \"dep/client\"\nimport \"dep\"\n\nfunc main() {}\n")
		_ = c.Check()
		for _, d := range c.Diag.Diagnostics() {
			if d.DiagnosticCode == diag.ErrImportNotResolved {
				t.Fatalf("run %d: %s", i, d.Msg)
			}
		}

		if _, ok := c.Packages["dep/client"]; !ok {
			t.Fatalf("run %d: dep/client not loaded", i)
		}
	}
}

func TestMissingImportIsReportedAtTheImport(t *testing.T) {
	c := New()
	c.Loader = func(c *CompilerContext, pkgPath string) error {
		if IsStdImport(pkgPath) {
			return nil
		}

		return fmt.Errorf("import %q: package not found", pkgPath)
	}

	c.AddSource("app/main.sova", "package app on shared\n\nimport \"nowhere\"\n\nfunc main() {}\n")
	_ = c.Check()
	for _, d := range c.Diag.Diagnostics() {
		if d.DiagnosticCode == diag.ErrImportNotResolved && d.S.StartLn == 3 {
			return
		}
	}

	t.Fatalf("want ErrImportNotResolved on line 3, got %v", c.Diag.Diagnostics())
}
