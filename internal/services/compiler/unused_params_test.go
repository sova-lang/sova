package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnusedParametersKeepDistinctNamesInStrictJavaScript(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}

	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}

	t.Setenv("SOVA_HOME", root)

	dir := t.TempDir()
	c := New()
	c.SetBuildConfig("build_config", rawWireTestConfig{src: dir})
	c.AddSource("app.sova", `package app on frontend

type Rule {
    name: string = ""

    func describe(state: any, node: any, parent: any, position: int): string {
        return this.name
    }
}

func pick(state: any, node: any, parent: any, position: int): string {
    return "picked"
}

func apply(rule: func(state: any, node: any, parent: any, position: int): string): string {
    return rule(none, none, none, 0)
}

func main() {
    println(apply(pick))
    println(apply(func(state: any, node: any, parent: any, position: int): string {
        return "literal"
    }))
    println(new Rule(name: "method").describe(none, none, none, 0))
}
`)

	if err := c.Compile(); err != nil {
		c.Diag.Print()
		t.Fatalf("compile: %v", err)
	}

	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("compile produced errors")
	}

	emitted, err := os.ReadFile(filepath.Join(dir, ".output", "output.js"))
	if err != nil {
		t.Fatalf("read emitted JS: %v", err)
	}

	strict := filepath.Join(dir, "strict.mjs")
	if err := os.WriteFile(strict, emitted, 0o644); err != nil {
		t.Fatalf("write strict module: %v", err)
	}

	out, err := exec.Command(node, strict).CombinedOutput()
	if err != nil {
		t.Fatalf("emitted JS must load as a strict module: %v\n%s", err, out)
	}

	for _, want := range []string{"picked", "literal", "method"} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("missing %q in output:\n%s", want, out)
		}
	}
}
