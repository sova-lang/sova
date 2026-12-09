package compiler

import (
	"strings"
	"testing"
)

func TestWireStateEmittedWithoutWires(t *testing.T) {
	goSrc := compileBackendWithoutWires(t, `package app on backend

func main() {
    let s = WireState.Ok
    println(s)
}
`)

	for _, want := range []string{"type WireState int64", "WireStateOk"} {
		if !strings.Contains(goSrc, want) {
			t.Fatalf("emitted Go missing %q\n--- output.go ---\n%s", want, goSrc)
		}
	}
}
