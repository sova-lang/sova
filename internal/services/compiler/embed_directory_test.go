package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sova/internal/ir"
	"sova/internal/passes"
)

func writeEmbedDirectoryFixture(t *testing.T, dir string) {
	t.Helper()
	files := map[string]string{
		"migrations/0002_second.sql":    "create table b ();",
		"migrations/0001_first.sql":     "create table a ();",
		"migrations/seed/0001_data.sql": "insert into a default values;",
	}

	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}

		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
}

func embedDirectoryEntries(t *testing.T, init ir.Expr) map[string]string {
	t.Helper()
	literal, ok := init.(*ir.MapLiteral)
	if !ok {
		t.Fatalf("expected a map literal initializer, got %T", init)
	}

	out := map[string]string{}
	for _, entry := range literal.Entries {
		key, keyOk := entry.Key.(*ir.LitString)
		value, valueOk := entry.Value.(*ir.LitString)
		if !keyOk || !valueOk {
			t.Fatalf("expected string entries, got %T -> %T", entry.Key, entry.Value)
		}

		out[key.Value] = value.Value
	}

	return out
}

func TestEmbedDirectoryInlinesEveryFileByRelativePath(t *testing.T) {
	dir := t.TempDir()
	writeEmbedDirectoryFixture(t, dir)
	src := `package app on backend

@embed("./migrations")
const Migrations: map<string, string> = {}
`
	c := newEmbedTestContext(t, dir)
	c.AddSource("main.sova", src)
	if err := c.Check(); err != nil {
		t.Fatalf("check: %v", err)
	}

	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("compile produced errors")
	}

	var decl *ir.VarDeclStmt
	for _, f := range c.Packages["app"].Files {
		for _, st := range f.Hir.Statements {
			if v, ok := st.(*ir.VarDeclStmt); ok && len(v.Targets) == 1 && v.Targets[0].Name != nil && v.Targets[0].Name.Name == "Migrations" {
				decl = v
			}
		}
	}

	if decl == nil {
		t.Fatalf("Migrations decl missing")
	}

	entries := embedDirectoryEntries(t, decl.Init)
	want := map[string]string{
		"0001_first.sql":     "create table a ();",
		"0002_second.sql":    "create table b ();",
		"seed/0001_data.sql": "insert into a default values;",
	}

	if len(entries) != len(want) {
		t.Fatalf("want %d entries, got %d: %v", len(want), len(entries), entries)
	}

	for key, content := range want {
		if entries[key] != content {
			t.Fatalf("entry %q: want %q, got %q", key, content, entries[key])
		}
	}

	records, _ := c.Cache[passes.EmbedAssetsCacheKey].([]*passes.EmbedRecord)
	if len(records) != len(want) {
		t.Fatalf("want one embed record per file for the dev watcher, got %d", len(records))
	}
}

func TestEmbedDirectoryOnTypeFieldInlinesContent(t *testing.T) {
	dir := t.TempDir()
	writeEmbedDirectoryFixture(t, dir)
	src := `package app on backend

type Bundle {
    @embed("./migrations")
    files: map<string, string> = {}
}
`
	c := newEmbedTestContext(t, dir)
	c.AddSource("main.sova", src)
	if err := c.Check(); err != nil {
		t.Fatalf("check: %v", err)
	}

	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("compile produced errors")
	}

	var field *ir.TypeField
	for _, f := range c.Packages["app"].Files {
		for _, st := range f.Hir.Statements {
			if decl, ok := st.(*ir.TypeDeclStmt); ok {
				for _, fld := range decl.Fields {
					if fld.Name.Name == "files" {
						field = fld
					}
				}
			}
		}
	}

	if field == nil {
		t.Fatalf("files field missing")
	}

	if entries := embedDirectoryEntries(t, field.Default); len(entries) != 3 {
		t.Fatalf("want 3 entries, got %v", entries)
	}
}

func TestEmbedDirectoryIntoStringDiagnoses(t *testing.T) {
	dir := t.TempDir()
	writeEmbedDirectoryFixture(t, dir)
	src := `package app on backend

@embed("./migrations")
const Migrations: string = ""
`
	c := newEmbedTestContext(t, dir)
	c.AddSource("main.sova", src)
	_ = c.Check()
	expectEmbedDiagnostic(t, c, "is a directory")
}

func TestEmbedFileIntoMapDiagnoses(t *testing.T) {
	dir := t.TempDir()
	writeEmbedDirectoryFixture(t, dir)
	src := `package app on backend

@embed("./migrations/0001_first.sql")
const Migrations: map<string, string> = {}
`
	c := newEmbedTestContext(t, dir)
	c.AddSource("main.sova", src)
	_ = c.Check()
	expectEmbedDiagnostic(t, c, "is not a directory")
}

func TestEmbedDirectoryOverSizeCapDiagnoses(t *testing.T) {
	dir := t.TempDir()
	big := strings.Repeat("x", 5*1024*1024)
	for _, name := range []string{"a.txt", "b.txt"} {
		full := filepath.Join(dir, "data", name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}

		if err := os.WriteFile(full, []byte(big), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}

	src := `package app on backend

@embed("./data")
const Data: map<string, string> = {}
`
	c := newEmbedTestContext(t, dir)
	c.AddSource("main.sova", src)
	_ = c.Check()
	expectEmbedDiagnostic(t, c, "refuses to embed")
}

func expectEmbedDiagnostic(t *testing.T, c *CompilerContext, fragment string) {
	t.Helper()
	if !c.Diag.Errored() {
		t.Fatalf("expected a diagnostic containing %q, got none", fragment)
	}

	for _, d := range c.Diag.Diagnostics() {
		if strings.Contains(d.Msg, fragment) {
			return
		}
	}

	t.Fatalf("no diagnostic contains %q: %+v", fragment, c.Diag.Diagnostics())
}
