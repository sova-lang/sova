package lsp

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"go.lsp.dev/uri"
	"go.uber.org/zap"

	"sova/internal/services/compiler"
)

func benchmarkWorkspace(b testing.TB) (*Server, *Session) {
	root, err := filepath.Abs(filepath.Join("..", "..", "..", "testsuite", "lang"))
	if custom := os.Getenv("SOVA_BENCH_ROOT"); custom != "" {
		root = custom
	}

	if err != nil {
		b.Fatal(err)
	}

	srv := &Server{logger: zap.NewNop(), parseCache: compiler.NewParseCache(), files: newFileCache()}
	session := NewSession(nil, zap.NewNop())
	session.SetRoot(pathToURI(root), session.clientCapabilities)
	srv.session = session
	return srv, session
}

func benchmarkDocument(b testing.TB, session *Session) uri.URI {
	files := map[string]string{}
	(*fileCache)(nil).walk(uriToPath(session.Root()), files, true)
	var names []string
	for name := range files {
		names = append(names, name)
	}

	if len(names) == 0 {
		b.Fatal("no .sova files in benchmark root")
	}

	sort.Strings(names)
	return pathToURI(names[0])
}

func BenchmarkCompileWorkspace(b *testing.B) {
	srv, session := benchmarkWorkspace(b)
	doc := benchmarkDocument(b, session)
	text, _ := (&Snapshot{}).ReadFile(doc)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snap := session.UpsertOverlay(doc, int32(i+1), text)
		c, _, err := snap.Compile(srv.compileSnapshot)
		if err != nil || c == nil {
			b.Fatalf("compile failed: %v", err)
		}
	}
}

func BenchmarkCompileWorkspaceCold(b *testing.B) {
	srv, session := benchmarkWorkspace(b)
	doc := benchmarkDocument(b, session)
	text, _ := (&Snapshot{}).ReadFile(doc)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		srv.parseCache = compiler.NewParseCache()
		srv.files = newFileCache()
		snap := session.UpsertOverlay(doc, int32(i+1), text)
		if c, _, err := snap.Compile(srv.compileSnapshot); err != nil || c == nil {
			b.Fatalf("compile failed: %v", err)
		}
	}
}

func BenchmarkCompileWorkspaceEdit(b *testing.B) {
	srv, session := benchmarkWorkspace(b)
	doc := benchmarkDocument(b, session)
	text, _ := (&Snapshot{}).ReadFile(doc)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		edited := text + strings.Repeat("\n", i%7+1)
		snap := session.UpsertOverlay(doc, int32(i+1), edited)
		if c, _, err := snap.Compile(srv.compileSnapshot); err != nil || c == nil {
			b.Fatalf("compile failed: %v", err)
		}
	}
}

func TestCompileIsDeterministic(t *testing.T) {
	srv, session := benchmarkWorkspace(t)
	srv.parseCache = compiler.NewParseCache()
	srv.files = newFileCache()
	doc := benchmarkDocument(t, session)
	text, _ := (&Snapshot{}).ReadFile(doc)
	var first string
	for i := 0; i < 5; i++ {
		snap := session.UpsertOverlay(doc, int32(i+1), text)
		c, diags, err := snap.Compile(srv.compileSnapshot)
		if err != nil || c == nil {
			t.Fatalf("compile %d failed: %v", i, err)
		}

		var lines []string
		for _, d := range diags {
			lines = append(lines, d.ID()+" "+d.Msg)
		}

		sort.Strings(lines)
		got := strings.Join(lines, "\n") + "\npackages " + strconv.Itoa(len(c.Packages))
		if i == 0 {
			first = got
		} else if got != first {
			t.Fatalf("compile %d differs:\n%s\nfirst:\n%s", i, got, first)
		}
	}
}
