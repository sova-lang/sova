package compiler

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"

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
