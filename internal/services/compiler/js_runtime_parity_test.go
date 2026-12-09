package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func compileAndRunJS(t *testing.T, src string) string {
	t.Helper()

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
	c.AddSource("app.sova", src)

	if err := c.Compile(); err != nil {
		t.Fatalf("compile: %v", err)
	}

	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("compile produced errors")
	}

	outPath := filepath.Join(dir, ".output", "output.js")
	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("emitted js missing: %v", err)
	}

	out, err := exec.Command(node, outPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node failed: %v\n%s", err, out)
	}

	return string(out)
}

func TestJSPrintFormatsLikeGo(t *testing.T) {
	got := compileAndRunJS(t, `package app on frontend

type Point {
    x: int = 0
    y: int = 0

    func toString(): string {
        return "P(" + (this.x as string) + "," + (this.y as string) + ")"
    }
}

func main() {
    print("a")
    print("b")
    println("")
    println(new Point(x: 1, y: 2))
    println([1, 2, 3])
    println(none)
    println(2.5)
}
`)

	want := "ab\nP(1,2)\n[1 2 3]\n<nil>\n2.5\n"
	if got != want {
		t.Fatalf("unexpected output\nwant: %q\ngot:  %q", want, got)
	}
}

func TestJSRunsTopLevelStatementsAndGoFuncLiterals(t *testing.T) {
	got := compileAndRunJS(t, `package app on frontend

let counter = 1
println("top")
counter += 5
for i in 0..2 {
    println(i)
}

func main() {
    println(counter)
    go func() {
        println("in go")
    }()
}
`)

	want := "top\n0\n1\n6\nin go\n"
	if got != want {
		t.Fatalf("unexpected output\nwant: %q\ngot:  %q", want, got)
	}
}

func TestJSComposableChildrenKeepSourceOrder(t *testing.T) {
	got := compileAndRunJS(t, `package app on frontend

type Box with Composable {
}

func label(s: string): string {
    return s
}

func main() {
    let show = true
    let b = Box() {
        "A"
        if show {
            label("B")
        }
        "C"
    }
    println(b.children)
}
`)

	want := "[A B C]\n"
	if got != want {
		t.Fatalf("unexpected output\nwant: %q\ngot:  %q", want, got)
	}
}
