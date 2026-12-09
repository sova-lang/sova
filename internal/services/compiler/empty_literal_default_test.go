package compiler

import (
	"strings"
	"testing"
)

func TestEmptyLiteralFieldDefaultsUseDeclaredType(t *testing.T) {
	goSrc := compileBackendWithoutWires(t, `package app on backend

type Box {
    items: []string = []
    counts: map<string, int> = {}
}

func main() {
    let b = new Box()
    println(len(b.items) + len(b.counts))
}
`)

	for _, want := range []string{"[]string{}", "map[string]int64{}"} {
		if !strings.Contains(goSrc, want) {
			t.Fatalf("emitted Go missing %q\n--- output.go ---\n%s", want, goSrc)
		}
	}

	for _, unwanted := range []string{"[]any{}", "map[any]any{}"} {
		if strings.Contains(goSrc, unwanted) {
			t.Fatalf("emitted Go contains %q\n--- output.go ---\n%s", unwanted, goSrc)
		}
	}
}
