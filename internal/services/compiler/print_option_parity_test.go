package compiler

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func compileAndRunBothBackends(t *testing.T, src string) (goOut string, jsOut string) {
	t.Helper()

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}

	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go not available")
	}

	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}

	t.Setenv("SOVA_HOME", root)

	dir := t.TempDir()
	c := New()
	c.SetBuildConfig("build_config", rawWireTestConfig{src: dir})
	c.AddSource("app.sova", src)

	if err := c.Compile(); err != nil {
		c.Diag.Print()
		t.Fatalf("compile: %v", err)
	}

	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("compile produced errors")
	}

	outDir := filepath.Join(dir, ".output")
	jsBytes, err := exec.Command(node, filepath.Join(outDir, "output.js")).CombinedOutput()
	if err != nil {
		t.Fatalf("node failed: %v\n%s", err, jsBytes)
	}

	goModPath := filepath.Join(outDir, "go.mod")
	if _, err := os.Stat(goModPath); err != nil {
		if err := os.WriteFile(goModPath, []byte("module sovaapp\n\ngo 1.23\n"), 0o644); err != nil {
			t.Fatalf("write go.mod: %v", err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, goTool, "run", ".")
	cmd.Dir = outDir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod")
	goBytes, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go run failed: %v\n%s", err, goBytes)
	}

	return string(goBytes), string(jsBytes)
}

func TestPrintOptionMatchesOnBothBackends(t *testing.T) {
	goOut, jsOut := compileAndRunBothBackends(t, `package app

type Point {
    x: int = 0
    y: int = 0

    func toString(): string {
        return "P(" + (this.x as string) + "," + (this.y as string) + ")"
    }
}

enum Color { Red, Green }

func main() {
    let a: option<int> = 5
    let b: option<int> = none
    let c: option<float> = 2.5
    let d: option<string> = "hi"
    let p: option<Point> = new Point(x: 1, y: 2)
    let q: option<Point> = none
    let g: option<[]int> = [1, 2, 3]
    let h: option<bool> = true
    let col: option<Color> = Color.Green
    println(a)
    println(b)
    println(c)
    println(d)
    println(p)
    println(q)
    println(g)
    println(h)
    println(col)
    print(a)
    print(b)
    println("")
    let s: []option<int> = [a, none, a]
    println(s)
    let m: map<string, option<int> > = {"x": a, "y": none}
    println(m)
    let nested: map<string, []option<int> > = {"k": [a, b]}
    println(nested)
    let boxed: any = a
    println(boxed)
    let empty: any = b
    println(empty)
    let mixed: []any = [a, b, "x", p]
    println(mixed)
    println((a, b, 3))
    println(new Point(x: 3, y: 4))
    println("a=" + a)
    println("b=" + b)
    println("p=" + p)
    println(`+"`a=${a} b=${b} c=${c} p=${p} q=${q}`"+`)
}
`)

	want := "5\n<nil>\n2.5\nhi\nP(1,2)\n<nil>\n[1 2 3]\ntrue\n1\n5<nil>\n" +
		"[5 <nil> 5]\nmap[x:5 y:<nil>]\nmap[k:[5 <nil>]]\n5\n<nil>\n[5 <nil> x P(1,2)]\n[5 <nil> 3]\nP(3,4)\n" +
		"a=5\nb=<nil>\np=P(1,2)\na=5 b=<nil> c=2.5 p=P(1,2) q=<nil>\n"

	if jsOut != want {
		t.Errorf("unexpected js output\nwant: %q\ngot:  %q", want, jsOut)
	}

	if goOut != want {
		t.Errorf("unexpected go output\nwant: %q\ngot:  %q", want, goOut)
	}
}
