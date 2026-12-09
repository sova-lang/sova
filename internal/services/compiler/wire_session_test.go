package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sova/internal/diag"
)

type wireOutput struct {
	goSource string
	jsSource string
}

func addGlobalsSource(t *testing.T, c *CompilerContext) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "std", "__globals__.sova"))
	if err != nil {
		t.Fatalf("read std globals: %v", err)
	}

	c.AddSource("std/__globals__.sova", string(raw))
}

func compileWireSources(t *testing.T, files map[string]string) wireOutput {
	t.Helper()
	dir := t.TempDir()

	c := New()
	c.SetBuildConfig("build_config", rawWireTestConfig{src: dir})
	addGlobalsSource(t, c)
	for name, src := range files {
		c.AddSource(name, src)
	}

	if err := c.Compile(); err != nil {
		c.Diag.Print()
		t.Fatalf("compile: %v", err)
	}

	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("compile produced errors")
	}

	var out wireOutput
	if raw, err := os.ReadFile(filepath.Join(dir, ".output", "output.go")); err == nil {
		out.goSource = string(raw)
	}

	if raw, err := os.ReadFile(filepath.Join(dir, ".output", "output.js")); err == nil {
		out.jsSource = string(raw)
	}

	return out
}

func checkWireSources(t *testing.T, files map[string]string) []diag.Diagnostic {
	t.Helper()
	c := New()
	addGlobalsSource(t, c)
	for name, src := range files {
		c.AddSource(name, src)
	}

	_ = c.Check()
	var out []diag.Diagnostic
	for _, d := range c.Diag.Diagnostics() {
		if d.Level == diag.LevelError {
			out = append(out, d)
		}
	}

	return out
}

func requireContains(t *testing.T, source, label string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(source, want) {
			t.Fatalf("emitted %s missing %q\n--- %s ---\n%s", label, want, label, source)
		}
	}
}

func requireNotContains(t *testing.T, source, label string, unwanted ...string) {
	t.Helper()
	for _, bad := range unwanted {
		if strings.Contains(source, bad) {
			t.Fatalf("emitted %s unexpectedly contains %q\n--- %s ---\n%s", label, bad, label, source)
		}
	}
}

func TestSessionCookieIsSignedWithoutSessionManager(t *testing.T) {
	out := compileWireSources(t, map[string]string{"app.sova": `package app on backend

wire(authn: false) func login(user: string): bool {
    @.authenticate(user, {})
    return true
}

wire func me(): string {
    return @.user as string
}

func main() {
}
`})

	requireNotContains(t, out.goSource, "output.go", "__sovaSessionRegistry", "base64.StdEncoding")
	requireContains(t, out.goSource, "output.go", "__sovaSignSessionPayload", "hmac.Equal", "__sovaSessionSecret")
}

func TestSessionExprOutsideWiredBodyUsesCurrentSession(t *testing.T) {
	out := compileWireSources(t, map[string]string{"app.sova": `package app on backend

func whoIs(): string {
    return @.user as string
}

wire func me(): string {
    return whoIs() + (@.user as string)
}

func main() {
}
`})

	requireContains(t, out.goSource, "output.go", "__sovaSessionRegistry", "__sovaCurrentSessionOrEmpty().User", "__session.User")
}

func TestBackendCallsToWiredFuncsInvokeTheImplementation(t *testing.T) {
	out := compileWireSources(t, map[string]string{"app.sova": `package app on backend

wire(authn: false) func ping(n: int): int {
    return n + 1
}

wire(authn: false) func reset() {
}

wire(authn: false) func twice(n: int): int {
    let a, _ = ping(n)
    let b, st = ping(a)
    if st == WireState.Ok {
        return b
    }
    return 0
}

func main() {
    let v, st = ping(1)
    let _, rs = reset()
    if st == WireState.Ok && rs == WireState.Ok {
        println(v)
    }
}
`})

	requireContains(t, out.goSource, "output.go", "(__session, v__", "(__sovaCurrentSessionOrEmpty(), 1), WireStateOk}", "return []any{nil, WireStateOk}")
}
