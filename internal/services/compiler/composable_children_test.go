package compiler

import (
	"testing"

	"sova/internal/diag"
)

const composableUiPackage = `package ui/kit on frontend
mixin Composable {
    children: []any = [ ]
}
type Box with Composable {
    label: string = ""
}
`

func TestQualifiedComposablesResolve(t *testing.T) {
	c := New()
	c.AddSource("src/kit/kit.sova", composableUiPackage)
	c.AddSource("src/main.sova", `package ui on frontend
import "ui/kit"
func view(): kit.Box {
    return kit.Box(label: "root") {
        kit.Box(label: "call")
        kit.Box { "bare" }
        kit.Box() { "body" }
    }
}
`)

	_ = c.Check()
	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("qualified composables produced errors")
	}
}

func TestControlFlowComposableChildren(t *testing.T) {
	c := New()
	c.AddSource("src/kit/kit.sova", composableUiPackage)
	c.AddSource("src/main.sova", `package ui on frontend
import "ui/kit" using *
func view(show: bool, items: []string): Box {
    return Box(label: "root") {
        if show {
            Box { "bare" }
            Box(label: "call") { "body" }
            "literal"
        } else {
            Box()
        }
        for item in items {
            item
            Box { item }
        }
        while false {
            "never"
        }
    }
}
`)

	_ = c.Check()
	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("control-flow composable children produced errors")
	}
}

func TestBareComposableOutsideBodyIsRejected(t *testing.T) {
	c := New()
	c.AddSource("bad.sova", "on frontend\n\nmixin Composable {\n    children: []any = [ ]\n}\n\ntype Box with Composable {\n}\n\nfunc f() {\n    Box { }\n    \"text\"\n}\n")
	count := 0
	for _, d := range c.Diag.Diagnostics() {
		if d.DiagnosticCode == diag.ErrNotAStatement {
			count++
		}
	}

	if count != 2 {
		t.Fatalf("want 2 ErrNotAStatement diagnostics, got %v", c.Diag.Diagnostics())
	}
}
