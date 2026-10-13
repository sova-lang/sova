package passes_test

import (
	"strings"
	"testing"

	"sova/internal/diag"
	"sova/internal/services/compiler"
)

func crossSideErrors(t *testing.T, files map[string]string) []string {
	t.Helper()
	c := compiler.New()
	for name, src := range files {
		c.AddSource(name, src)
	}

	_ = c.Check()
	var out []string
	for _, d := range c.Diag.Diagnostics() {
		if d.DiagnosticCode == diag.ErrCrossSideReference {
			out = append(out, d.Msg)
		}
	}

	return out
}

func TestCrossSideReferencesNeedWire(t *testing.T) {
	backend := "package app on backend\n\nfunc secret(): int {\n    return 1\n}\n\nwire func open(): int {\n    return secret()\n}\n\nwire {\n    func grouped(): int {\n        return 2\n    }\n}\n"
	frontend := "package app on frontend\n\nfunc show(): int {\n    return secret() + open() + grouped()\n}\n"
	shared := "package app on shared\n\nfunc helper(): int {\n    return 3\n}\n"
	usesShared := "package app on frontend\n\nfunc other(): int {\n    return helper()\n}\n"
	errs := crossSideErrors(t, map[string]string{"backend.sova": backend, "frontend.sova": frontend, "shared.sova": shared, "uses.sova": usesShared})
	if len(errs) != 1 || !strings.Contains(errs[0], "'secret' is declared on the backend") {
		t.Fatalf("want exactly the unwired secret() call reported, got %q", errs)
	}
}

func TestWiredFixCompilesCleanly(t *testing.T) {
	backend := "package app on backend\n\nwire func secret(): int {\n    return 1\n}\n\nwire const limit: int = 3\n"
	frontend := "package app on frontend\n\nfunc show(): int {\n    return limit\n}\n\nfunc call() {\n    print(secret())\n}\n"
	c := compiler.New()
	c.AddSource("backend.sova", backend)
	c.AddSource("frontend.sova", frontend)
	_ = c.Check()
	for _, d := range c.Diag.Diagnostics() {
		if d.Level == diag.LevelError && !strings.Contains(d.Msg, "print") {
			t.Fatalf("unexpected error after applying the wire fix: %s", d.Msg)
		}
	}
}
