package lsp

import (
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"

	"sova/internal/services/compiler"
)

func benchmarkWorkspace(b testing.TB) (*Server, *Session) {
	root, err := filepath.Abs(filepath.Join("..", "..", "..", "testsuite", "lang"))
	if err != nil {
		b.Fatal(err)
	}

	srv := &Server{logger: zap.NewNop(), parseCache: compiler.NewParseCache(), files: newFileCache()}
	session := NewSession(nil, zap.NewNop())
	session.SetRoot(pathToURI(root), session.clientCapabilities)
	srv.session = session
	return srv, session
}

func BenchmarkCompileWorkspace(b *testing.B) {
	srv, session := benchmarkWorkspace(b)
	doc := pathToURI(filepath.Join(uriToPath(session.Root()), "src", "main.sova"))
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
	doc := pathToURI(filepath.Join(uriToPath(session.Root()), "src", "main.sova"))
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
	doc := pathToURI(filepath.Join(uriToPath(session.Root()), "src", "main.sova"))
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
