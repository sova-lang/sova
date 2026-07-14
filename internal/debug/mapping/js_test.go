package mapping

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"sova/internal/debug/sidecar"
	"sova/internal/debug/sourcemap"
)

func TestJSMapperRoundTripsFixture(t *testing.T) {
	project := buildFixture(t)

	sm, err := sourcemap.ParseFile(filepath.Join(project, ".output", "output.js.map"))
	if err != nil {
		t.Fatalf("parse sourcemap: %v", err)
	}

	doc, err := sidecar.ParseFile(filepath.Join(project, ".output", "output.js.sova-debug.json"))
	if err != nil {
		t.Fatalf("parse sidecar: %v", err)
	}

	m := NewJS(sm, doc)

	sovaPath := filepath.Join(project, "src", "main.sova")

	gen, ok := m.SovaToTarget(Position{File: sovaPath, Line: 5, Column: 4})
	if !ok {
		t.Fatalf("SovaToTarget failed for %s:5:4", sovaPath)
	}

	if gen.Line <= 0 {
		t.Errorf("generated line is not positive: %+v", gen)
	}

	orig, ok := m.TargetToSova(Position{Line: gen.Line, Column: gen.Column})
	if !ok {
		t.Fatalf("TargetToSova failed for %+v", gen)
	}

	if !strings.HasSuffix(orig.File, "main.sova") {
		t.Errorf("round-trip: file = %q, want a .../main.sova", orig.File)
	}

	found := false
	for m, s := range doc.Syms {
		if s.Original == "c" && s.Kind == "local" {
			resolved, ok := NewJS(sm, doc).FindMangled("c", "", 0)
			if !ok || resolved != m {
				t.Errorf("FindMangled('c') = (%q,%v), want (%q,true)", resolved, ok, m)
			}

			found = true
			break
		}
	}

	if !found {
		t.Skip("no 'c' local in sidecar to test FindMangled with")
	}
}

func TestJSMapperNilSafety(t *testing.T) {
	var m *JSMapper
	if _, ok := m.SovaToTarget(Position{File: "x", Line: 1}); ok {
		t.Error("nil mapper should not succeed on SovaToTarget")
	}

	if _, ok := m.TargetToSova(Position{Line: 1}); ok {
		t.Error("nil mapper should not succeed on TargetToSova")
	}

	if _, ok := m.ResolveSym("x"); ok {
		t.Error("nil mapper should not succeed on ResolveSym")
	}

	if _, ok := m.FindMangled("x", "", 0); ok {
		t.Error("nil mapper should not succeed on FindMangled")
	}
}

func buildFixture(t *testing.T) string {
	t.Helper()

	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}

	_, self, _, _ := runtime.Caller(0)
	compilerRoot := filepath.Clean(filepath.Join(filepath.Dir(self), "..", "..", ".."))

	sovac := filepath.Join(t.TempDir(), "sovac")
	cmd := exec.Command("go", "build", "-o", sovac, ".")
	cmd.Dir = compilerRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build sovac:\n%s", out)
	}

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "sova.toml"), []byte(`[package]
name = "repro"
version = "0.1.0"

[project]
entry = "src/main.sova"

[dependencies]
`), 0o644); err != nil {
		t.Fatalf("write sova.toml: %v", err)
	}

	if err := os.Mkdir(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}

	main := `package repro on frontend

func hi(name: string): string {
    let a = 1
    let b = 2
    let c = name + " " + (a + b) as string
    return c
}

func main() {
    println(hi("world"))
}
`

	if err := os.WriteFile(filepath.Join(root, "src", "main.sova"), []byte(main), 0o644); err != nil {
		t.Fatalf("write main.sova: %v", err)
	}

	build := exec.Command(sovac, "build", "--with-debug-info")
	build.Dir = root
	build.Env = append(os.Environ(), "SOVA_HOME="+compilerRoot)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("sova build:\n%s", out)
	}

	return root
}
