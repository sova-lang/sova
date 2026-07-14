// Package wiretrace is the Phase-5 regression harness for the
// X-Sova-Wire-Trace propagation compiler-side plumbing. It
// compiles a two-file wire fixture and asserts the emitted
// output.go / output.js carry the runtime hooks the debugger
// adapters key off of.
package wiretrace

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGoWireHandlersInstallTraceOnEveryHandler(t *testing.T) {
	project := buildWireFixture(t)

	data, err := os.ReadFile(filepath.Join(project, ".output", "output.go"))
	if err != nil {
		t.Fatalf("read output.go: %v", err)
	}

	body := string(data)

	assertContains := func(needle string) {
		if !strings.Contains(body, needle) {
			t.Errorf("output.go missing %q", needle)
		}
	}

	assertContains("__sovaSetCurrentWireTrace")
	assertContains("__sovaClearCurrentWireTrace")
	assertContains("__sovaCurrentWireTrace")
	assertContains("__sovaWireTraceStore")
	assertContains(`"X-Sova-Wire-Trace"`)

	setCalls := strings.Count(body, "__sovaSetCurrentWireTrace(")
	if setCalls < 2 {
		t.Errorf("__sovaSetCurrentWireTrace appears %d times; want >= 2 (one helper decl + one per wire handler)", setCalls)
	}

	clearDeferCount := strings.Count(body, "defer __sovaClearCurrentWireTrace()")
	if clearDeferCount < 1 {
		t.Errorf("no `defer __sovaClearCurrentWireTrace()` in output.go; wire handlers not instrumented")
	}
}

func TestJSWireClientAttachesTraceHeader(t *testing.T) {
	project := buildWireFixture(t)

	data, err := os.ReadFile(filepath.Join(project, ".output", "output.js"))
	if err != nil {
		t.Fatalf("read output.js: %v", err)
	}

	body := string(data)

	assertContains := func(needle string) {
		if !strings.Contains(body, needle) {
			t.Errorf("output.js missing %q", needle)
		}
	}

	assertContains("__sovaWireTraceHeader")
	assertContains("X-Sova-Wire-Trace")
	assertContains("__sovaCurrentWireTrace")
	assertContains("__sovaNewWireTrace")
	assertContains("__sovaAttachTraceHeader")
	assertContains("globalThis.__sovaCurrentWireTrace")
}

func TestGoWireHandlerBuildsCleanly(t *testing.T) {
	project := buildWireFixture(t)

	build := exec.Command("go", "build", "-o", filepath.Join(t.TempDir(), "repro"), ".")
	build.Dir = filepath.Join(project, ".output")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")

	var out bytes.Buffer
	build.Stdout = &out
	build.Stderr = &out
	if err := build.Run(); err != nil {
		t.Fatalf("go build failed — trace-helper emit produced invalid Go:\n%s", out.String())
	}
}

func buildWireFixture(t *testing.T) string {
	t.Helper()

	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}

	_, self, _, _ := runtime.Caller(0)
	compilerRoot := filepath.Clean(filepath.Join(filepath.Dir(self), "..", "..", ".."))

	sovac := filepath.Join(t.TempDir(), "sovac")
	cmd := exec.Command("go", "build", "-o", sovac, ".")
	cmd.Dir = compilerRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build sovac:\n%s", out)
	}

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "sova.toml"), []byte(`[package]
name = "repro"
version = "0.1.0"

[project]
entry = "src/backend.sova"

[dependencies]
`), 0o644); err != nil {
		t.Fatalf("write sova.toml: %v", err)
	}

	if err := os.Mkdir(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}

	backend := `package repro on backend

wire func hello(name: string): string {
    return "hi " + name
}

wire func greet(msg: string): string {
    return msg + "!"
}

func main() {
    println("boot")
}
`

	if err := os.WriteFile(filepath.Join(root, "src", "backend.sova"), []byte(backend), 0o644); err != nil {
		t.Fatalf("write backend.sova: %v", err)
	}

	frontend := `package repro on frontend

func app() {
    let out = hello("world")
    println(out)
}
`

	if err := os.WriteFile(filepath.Join(root, "src", "frontend.sova"), []byte(frontend), 0o644); err != nil {
		t.Fatalf("write frontend.sova: %v", err)
	}

	build := exec.Command(sovac, "build")
	build.Dir = root
	build.Env = append(os.Environ(), "SOVA_HOME="+compilerRoot)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("sova build:\n%s", out)
	}

	return root
}
