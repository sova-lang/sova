package compiler

import "testing"

func TestCrossFileLetInNestedPackage(t *testing.T) {
	c := New()
	c.AddSource("src/main.sova", `package bug10 on backend
import "bug10/sub"
func main() { let _ = sub.readOne() }
`)
	c.AddSource("src/sub/oauth.sova", `package bug10/sub on backend
func readOne(): bool { return myFlag }
`)
	c.AddSource("src/sub/state.sova", `package bug10/sub on backend
let myFlag: bool = false
`)

	if err := c.Check(); err != nil {
		t.Fatalf("check: %v", err)
	}

	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("compile produced errors")
	}
}

func TestCrossFileLetWithoutAnnotationResolves(t *testing.T) {
	c := New()
	c.AddSource("src/a_reader.sova", `package app on backend
func describe(): string {
    registry.count = registry.count + step
    if enabled {
        return label + (registry.count as string)
    }
    return label
}
`)
	c.AddSource("src/z_state.sova", `package app on backend
type Registry {
    count: int = 0
}
let registry = new Registry()
let step = 2
let enabled = true
const label = "items "
`)

	if err := c.Check(); err != nil {
		t.Fatalf("check: %v", err)
	}

	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("compile produced errors")
	}
}
