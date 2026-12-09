package passes_test

import (
	"strings"
	"testing"

	"sova/internal/diag"
	"sova/internal/services/compiler"
)

const genericBoxDecl = "func sink(x: any) {}\n\ntype Box<T> {\n    value: T\n    items: []T\n    func get(): T { return this.value }\n    func set(v: T) { this.value = v }\n}\n\n"

func errorMessages(t *testing.T, src string) []string {
	t.Helper()
	c := compiler.New()
	c.AddSource("main.sova", src)
	_ = c.Check()
	var out []string
	for _, d := range c.Diag.Diagnostics() {
		if d.Level == diag.LevelError {
			out = append(out, d.Msg)
		}
	}

	return out
}

func TestGenericTypeMembersAreSubstituted(t *testing.T) {
	src := "package app\n\n" + genericBoxDecl +
		"func takeInt(n: int): int { return n }\n\n" +
		"func shout(b: Box<string>): string { return b.get() + \"!\" }\n\n" +
		"func main() {\n" +
		"    let b = new Box<int>(value: 3, items: [1, 2])\n" +
		"    let sum = b.get() + b.value * 2 + takeInt(b.get())\n" +
		"    for x in b.items {\n        sum = sum + x\n    }\n" +
		"    let inferred = new Box(value: 4, items: [5])\n" +
		"    let same: Box<int> = inferred\n" +
		"    sink(sum + same.get())\n" +
		"    sink(shout(new Box<string>(value: \"a\", items: [])))\n" +
		"}\n"
	if errs := errorMessages(t, src); len(errs) != 0 {
		t.Fatalf("want no errors, got %q", errs)
	}
}

func TestGenericTypeInstancesWithDifferentArgsAreDistinct(t *testing.T) {
	src := "package app\n\n" + genericBoxDecl +
		"func main() {\n" +
		"    let b = new Box<int>(value: 3, items: [])\n" +
		"    let s: Box<string> = b\n" +
		"    b.set(\"x\")\n" +
		"    b.value = \"y\"\n" +
		"    let raw: Box = b\n" +
		"    let back: Box<int> = raw\n" +
		"    sink(s.value + back.value)\n" +
		"}\n"
	errs := errorMessages(t, src)
	joined := strings.Join(errs, "\n")
	for _, want := range []string{"expected app.Box<string>, got app.Box<int>", "wanted int, got string", "expected int, got string"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing diagnostic %q in %q", want, errs)
		}
	}

	if len(errs) != 3 {
		t.Fatalf("want exactly 3 errors, got %d: %q", len(errs), errs)
	}
}
