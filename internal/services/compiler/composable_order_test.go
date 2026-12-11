package compiler

import "testing"

func TestComposableDeclaredInLaterFileResolves(t *testing.T) {
	c := New()
	c.AddSource("src/a_view.sova", `package ui on frontend
func view(): Panel {
    return Panel(title: "root") {
        Panel(title: "call")
        Blank()
        Blank() { "body" }
    }
}
`)
	c.AddSource("src/z_parts.sova", `package ui on frontend
mixin Composable {
    children: []any = [ ]
}
type Panel with Composable {
    title: string = ""
}
type Blank with Composable {
}
`)

	_ = c.Check()
	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("composables declared in a later file produced errors")
	}
}

func TestComposableDeclaredLaterInTheSameFileResolves(t *testing.T) {
	c := New()
	c.AddSource("src/main.sova", `package ui on frontend
mixin Composable {
    children: []any = [ ]
}
func view(): Panel {
    return Panel(title: "root") {
        Blank()
    }
}
type Panel with Composable {
    title: string = ""
}
type Blank with Composable {
}
`)

	_ = c.Check()
	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("composables declared later in the same file produced errors")
	}
}
