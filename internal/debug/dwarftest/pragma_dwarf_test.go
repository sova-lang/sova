// Package dwarftest is the regression harness for Phase 1 — it
// exercises the //line pragma emission end-to-end by shelling
// out to a freshly-built sovac against a fixture project and
// then poking at the resulting output.go / binary.
//
// End-to-end (not in-process) on purpose: the pragmas' whole
// point is to survive the emit → format → go build → DWARF
// chain intact, which we can only observe from outside.
package dwarftest

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// buildSovac produces a fresh sovac binary in the test's temp
// directory. Every test that needs the compiler asks for one via
// this helper; the result is cached per-test so multiple sub-
// tests share the same build.
func buildSovac(t *testing.T) string {
	t.Helper()

	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}

	// Locate the compiler root — the go.mod at the repo root
	// sits four levels up from internal/debug/dwarftest.
	_, self, _, _ := runtime.Caller(0)
	compilerRoot := filepath.Clean(filepath.Join(filepath.Dir(self), "..", "..", ".."))
	if _, err := os.Stat(filepath.Join(compilerRoot, "go.mod")); err != nil {
		t.Fatalf("cannot find compiler root (expected go.mod at %s): %v", compilerRoot, err)
	}

	dir := t.TempDir()
	binary := filepath.Join(dir, "sovac-test")

	cmd := exec.Command("go", "build", "-o", binary, ".")
	cmd.Dir = compilerRoot

	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("build sovac: %v\n%s", err, out.String())
	}

	return binary
}

// stageFixture stages a minimal single-file Sova project and
// returns the project root. Includes a working sova.toml and a
// main.sova that exercises multiple statement shapes (let,
// extern-call, return, println) so we can spot-check pragmas
// against several source lines.
func stageFixture(t *testing.T) string {
	t.Helper()

	root := t.TempDir()

	toml := `[package]
name = "repro"
version = "0.1.0"

[project]
entry = "src/main.sova"

[dependencies]
`

	if err := os.WriteFile(filepath.Join(root, "sova.toml"), []byte(toml), 0o644); err != nil {
		t.Fatalf("write sova.toml: %v", err)
	}

	src := filepath.Join(root, "src")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}

	main := `package repro on backend

import "std/time"

func greet(name: string): string {
    return "hi " + name
}

func main() {
    let now = time.instant().unix()
    let msg = greet("world")
    println(msg)
    println(now as string)
}
`

	if err := os.WriteFile(filepath.Join(src, "main.sova"), []byte(main), 0o644); err != nil {
		t.Fatalf("write main.sova: %v", err)
	}

	return root
}

// runSovac invokes the built sovac against the fixture project
// with debug info enabled and returns the working project root.
func runSovac(t *testing.T, sovac, project string, flags ...string) string {
	t.Helper()

	_, self, _, _ := runtime.Caller(0)
	compilerRoot := filepath.Clean(filepath.Join(filepath.Dir(self), "..", "..", ".."))

	args := append([]string{"build"}, flags...)

	cmd := exec.Command(sovac, args...)
	cmd.Dir = project
	cmd.Env = append(os.Environ(), "SOVA_HOME="+compilerRoot)

	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("sovac build:\n%s", out.String())
	}

	return project
}

// TestPragmasInEmittedGo asserts //line pragmas land in output.go
// pointing at .sova source files.
func TestPragmasInEmittedGo(t *testing.T) {
	sovac := buildSovac(t)
	project := stageFixture(t)
	runSovac(t, sovac, project, "--with-debug-info", "--strip=false")

	outputGo := filepath.Join(project, ".output", "output.go")
	data, err := os.ReadFile(outputGo)
	if err != nil {
		t.Fatalf("read output.go: %v", err)
	}

	body := string(data)

	if !strings.Contains(body, "//line ") {
		t.Fatalf("output.go has no //line pragmas at all")
	}

	if !strings.Contains(body, "/main.sova:") {
		t.Errorf("no //line ...main.sova: pragma found — pragmas exist but don't point at Sova source")
	}

	// Also confirm the guard fires when the user does NOT ask
	// for debug info: `sova build` alone must emit ZERO pragmas.
	// Cheap byte-size property that debuggers won't observe but
	// downstream tooling might.
	runSovac(t, sovac, project) // no flags — default prod build
	stripped, err := os.ReadFile(outputGo)
	if err != nil {
		t.Fatalf("read output.go (strip build): %v", err)
	}

	if strings.Contains(string(stripped), "//line ") {
		t.Errorf("prod build without --with-debug-info still emits //line pragmas — the gate is broken")
	}
}

// TestDWARFReferencesSovaSources builds the emitted output.go
// into a real binary and inspects the DWARF debug_line section
// to prove that .sova files landed there. Linux-only because
// we lean on readelf.
func TestDWARFReferencesSovaSources(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skipf("readelf-based DWARF probe is Linux-only; skipping on %s", runtime.GOOS)
	}

	if _, err := exec.LookPath("readelf"); err != nil {
		t.Skip("readelf not on PATH")
	}

	sovac := buildSovac(t)
	project := stageFixture(t)
	runSovac(t, sovac, project, "--with-debug-info", "--strip=false")

	binary := filepath.Join(t.TempDir(), "repro")
	build := exec.Command("go", "build", "-o", binary, ".")
	build.Dir = filepath.Join(project, ".output")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")

	var buildOut bytes.Buffer
	build.Stdout = &buildOut
	build.Stderr = &buildOut
	if err := build.Run(); err != nil {
		t.Fatalf("go build:\n%s", buildOut.String())
	}

	elf := exec.Command("readelf", "--debug-dump=decodedline", binary)

	var elfOut bytes.Buffer
	elf.Stdout = &elfOut
	elf.Stderr = &elfOut
	if err := elf.Run(); err != nil {
		t.Fatalf("readelf: %v\n%s", err, elfOut.String())
	}

	if !strings.Contains(elfOut.String(), ".sova") {
		t.Errorf("DWARF debug_line section carries no .sova references — pragmas didn't reach the binary")
	}

	if !strings.Contains(elfOut.String(), "main.sova") {
		t.Errorf("DWARF references some .sova file but not the fixture's main.sova — mapping is present but wrong")
	}
}

// TestAutogeneratedMarkerOnCompilerMethods asserts that
// reactive setters + auto toString/hashCode carry
// //line <autogenerated>:1 markers so a debugger steps past
// them instead of falsely attributing the setter body to
// whatever Sova line came before it. Uses a struct with a
// reactive field to force the setter emit.
func TestAutogeneratedMarkerOnCompilerMethods(t *testing.T) {
	sovac := buildSovac(t)

	root := t.TempDir()

	if err := os.WriteFile(filepath.Join(root, "sova.toml"), []byte(`[package]
name = "repro"
version = "0.1.0"

[project]
entry = "src/main.sova"

[dependencies]
`), 0o644); err != nil {
		t.Fatalf("write sova.toml: %v", err)
	}

	if err := os.Mkdir(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}

	// Struct with a reactive field forces reactive-setter +
	// observer emission; a plain type forces auto-toString /
	// hashCode.
	main := `package repro on backend

type Counter {
    @reactive count: int = 0
}

func main() {
    let c = new Counter()
    c.count = 42
    println(c.count as string)
}
`

	if err := os.WriteFile(filepath.Join(root, "src", "main.sova"), []byte(main), 0o644); err != nil {
		t.Fatalf("write main.sova: %v", err)
	}

	runSovac(t, sovac, root, "--with-debug-info", "--strip=false")

	data, err := os.ReadFile(filepath.Join(root, ".output", "output.go"))
	if err != nil {
		t.Fatalf("read output.go: %v", err)
	}

	body := string(data)

	if !strings.Contains(body, "//line <autogenerated>:1") {
		t.Errorf("no //line <autogenerated>:1 markers found — reactive-setter/observer/auto-toString/hashCode aren't being tagged")
	}
}

// TestBuildFlagCouplingKeepsDWARF asserts that `sova build
// --with-debug-info` alone (without explicit --strip=false)
// leaves DWARF intact in the emitted binary. This is the
// coupling logic from newBuildCmd: --with-debug-info implies
// --strip=false unless the user overrode strip.
func TestBuildFlagCouplingKeepsDWARF(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skipf("Linux-only")
	}

	if _, err := exec.LookPath("readelf"); err != nil {
		t.Skip("readelf not on PATH")
	}

	sovac := buildSovac(t)
	project := stageFixture(t)

	// No explicit --strip flag — just --with-debug-info. The
	// coupling in cli.newBuildCmd should silently flip
	// stripDebug=false so DWARF survives the linker.
	runSovac(t, sovac, project, "--with-debug-info")

	binary := filepath.Join(t.TempDir(), "repro")
	build := exec.Command("go", "build", "-o", binary, ".")
	build.Dir = filepath.Join(project, ".output")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")

	var buildOut bytes.Buffer
	build.Stdout = &buildOut
	build.Stderr = &buildOut
	if err := build.Run(); err != nil {
		t.Fatalf("go build:\n%s", buildOut.String())
	}

	elf := exec.Command("readelf", "--debug-dump=decodedline", binary)

	var elfOut bytes.Buffer
	elf.Stdout = &elfOut
	elf.Stderr = &elfOut
	if err := elf.Run(); err != nil {
		t.Fatalf("readelf: %v\n%s", err, elfOut.String())
	}

	if !strings.Contains(elfOut.String(), ".sova") {
		t.Errorf("`sova build --with-debug-info` without --strip=false stripped DWARF — the flag coupling is broken")
	}
}
