package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"sova/internal/debug/browser"
	"sova/internal/debug/mapping"
	"sova/internal/debug/sidecar"
	"sova/internal/debug/sourcemap"
)

func TestReplRewriteDemanglesLeadingIdentifier(t *testing.T) {
	project := buildReplFixture(t)

	sm, err := sourcemap.ParseFile(filepath.Join(project, ".output", "output.js.map"))
	if err != nil {
		t.Fatalf("sourcemap: %v", err)
	}

	doc, err := sidecar.ParseFile(filepath.Join(project, ".output", "output.js.sova-debug.json"))
	if err != nil {
		t.Fatalf("sidecar: %v", err)
	}

	m := mapping.NewJS(sm, doc)

	var mangledC string
	for k, v := range doc.Syms {
		if v.Original == "c" && v.Kind == "local" {
			mangledC = k
			break
		}
	}

	if mangledC == "" {
		t.Skip("no 'c' local in sidecar")
	}

	got := rewriteReplExpression("c.length", m, nil)
	if !strings.HasPrefix(got, mangledC+".length") {
		t.Errorf("REPL rewrite = %q; want prefix %s.length", got, mangledC)
	}
}

func TestReplRewriteNoMapperPassesThrough(t *testing.T) {
	got := rewriteReplExpression("foo.bar + 1", nil, nil)
	if got != "foo.bar + 1" {
		t.Errorf("no-mapper rewrite = %q; want passthrough", got)
	}
}

func TestReplRewriteUnknownIdentifierPassesThrough(t *testing.T) {
	m := mapping.NewJS(nil, &sidecar.Doc{Syms: map[string]sidecar.SymInfo{}})

	got := rewriteReplExpression("zzzz", m, nil)
	if got != "zzzz" {
		t.Errorf("unknown ident rewrite = %q; want passthrough", got)
	}
}

func TestReplRenderValue(t *testing.T) {
	cases := []struct {
		name string
		ro   *browser.CDPRemoteObject
		want string
	}{
		{"nil", nil, "(nil)"},
		{"description only", &browser.CDPRemoteObject{Description: `"hello"`}, `"hello"`},
		{"object with class", &browser.CDPRemoteObject{Type: "object", ClassName: "Character", Description: "Character"}, "Character: Character"},
		{"raw value fallback", &browser.CDPRemoteObject{Value: []byte("42")}, "42"},
		{"type fallback", &browser.CDPRemoteObject{Type: "undefined"}, "undefined"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := renderReplValue(tc.ro); got != tc.want {
				t.Errorf("got %q; want %q", got, tc.want)
			}
		})
	}
}

func TestReplStateSetPausedCapturesTopFrame(t *testing.T) {
	s := &replState{}

	s.setPaused(browser.PausedEvent{
		CallFrames: []browser.CDPFrame{
			{CallFrameID: "cf-0", FunctionName: "top"},
			{CallFrameID: "cf-1", FunctionName: "bot"},
		},
	})

	paused, top := s.snapshot()
	if !paused {
		t.Error("state not marked paused")
	}

	if top == nil || top.CallFrameID != "cf-0" {
		t.Errorf("top frame = %+v; want cf-0", top)
	}

	s.setResumed()

	paused, top = s.snapshot()
	if paused || top != nil {
		t.Errorf("state not cleared after resume: paused=%v top=%+v", paused, top)
	}
}

func buildReplFixture(t *testing.T) string {
	t.Helper()

	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}

	_, self, _, _ := runtime.Caller(0)
	compilerRoot := filepath.Clean(filepath.Join(filepath.Dir(self), "..", ".."))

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
