package passes_test

import (
	"strings"
	"testing"

	"sova/internal/diag"
	"sova/internal/services/compiler"
)

func diagnosticsWithCode(t *testing.T, files map[string]string, code diag.DiagnosticCode) []string {
	t.Helper()
	c := compiler.New()
	for name, src := range files {
		c.AddSource(name, src)
	}

	_ = c.Check()
	var out []string
	for _, d := range c.Diag.Diagnostics() {
		if d.DiagnosticCode == code {
			out = append(out, d.Msg)
		}
	}

	return out
}

func TestConstReassignmentIsReported(t *testing.T) {
	src := "package app\n\nconst limit = 3\n\nfunc pair(): (int, int) {\n    return 1, 2\n}\n\nfunc main() {\n    const local = 1\n    let other = 2\n    other = 3\n    local = 2\n    limit += 1\n    limit++\n    local, other = pair()\n    println(local + other + limit)\n}\n"
	errs := diagnosticsWithCode(t, map[string]string{"main.sova": src}, diag.ErrConstReassignment)
	if len(errs) != 4 {
		t.Fatalf("want 4 const reassignment errors, got %d: %q", len(errs), errs)
	}
}

func TestLetReassignmentIsAllowed(t *testing.T) {
	src := "package app\n\nfunc main() {\n    let counter = 1\n    counter = 2\n    counter++\n    println(counter)\n}\n"
	if errs := diagnosticsWithCode(t, map[string]string{"main.sova": src}, diag.ErrConstReassignment); len(errs) != 0 {
		t.Fatalf("unexpected const reassignment errors: %q", errs)
	}
}

func TestSharedFileMethodsMayUseBareFields(t *testing.T) {
	src := "package app on shared\n\ntype Counter {\n    count: int = 0\n\n    func bump(): int {\n        count = count + 1\n        return count\n    }\n}\n"
	if errs := diagnosticsWithCode(t, map[string]string{"shared.sova": src}, diag.ErrSharedReferencesBackendField); len(errs) != 0 {
		t.Fatalf("unexpected shared field errors in a shared file: %q", errs)
	}
}

func TestSharedMethodStillRejectsNonSharedBareField(t *testing.T) {
	src := "package app on backend\n\ntype Box {\n    shared label: string = \"b\"\n    secret: int = 1\n\n    shared func show(): string {\n        return label + (secret as string)\n    }\n}\n"
	errs := diagnosticsWithCode(t, map[string]string{"backend.sova": src}, diag.ErrSharedReferencesBackendField)
	if len(errs) != 1 || !strings.Contains(errs[0], "'secret'") {
		t.Fatalf("want exactly the non-shared secret field reported, got %q", errs)
	}
}

func TestUnknownTupleFieldIsReported(t *testing.T) {
	src := "package app\n\nfunc main() {\n    let a = 1\n    let p: (x: int, y: int) = (a, a)\n    println(p.z)\n}\n"
	errs := diagnosticsWithCode(t, map[string]string{"main.sova": src}, diag.ErrTypeNotIndexable)
	if len(errs) != 1 || !strings.Contains(errs[0], "no field 'z'") {
		t.Fatalf("want one unknown tuple field error, got %q", errs)
	}
}
