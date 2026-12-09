package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func compileExternSource(t *testing.T, src string) (*CompilerContext, string) {
	t.Helper()

	dir := t.TempDir()

	c := New()
	c.SetBuildConfig("build_config", rawWireTestConfig{src: dir})
	c.AddSource("app.sova", src)

	if err := c.Compile(); err != nil && !c.Diag.Errored() {
		t.Fatalf("compile: %v", err)
	}

	if c.Diag.Errored() {
		return c, ""
	}

	out, err := os.ReadFile(filepath.Join(dir, ".output", "output.js"))
	if err != nil {
		t.Fatalf("read emitted js: %v", err)
	}

	return c, string(out)
}

func requireJS(t *testing.T, js string, wants []string, rejects []string) {
	t.Helper()

	for _, want := range wants {
		if !strings.Contains(js, want) {
			t.Fatalf("emitted JS missing %q\n--- output.js ---\n%s", want, js)
		}
	}

	for _, reject := range rejects {
		if strings.Contains(js, reject) {
			t.Fatalf("emitted JS unexpectedly contains %q\n--- output.js ---\n%s", reject, js)
		}
	}
}

func TestExternPerSideMappingSubstitutesModPlaceholder(t *testing.T) {
	c, js := compileExternSource(t, `package app on frontend

extern {
    func log(v: any) = "console.log"
}

extern "lodash" {
    func identity(a: int): int = { frontend: "@mod.identity" }
}

func main() { log(identity(1)) }
`)
	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("compile produced errors")
	}

	requireJS(t, js,
		[]string{`import * as __sova_mod_lodash from "lodash";`, "__sova_mod_lodash.identity("},
		[]string{"@mod"})
}

func TestExternPerSideFrontendModuleGeneratesImport(t *testing.T) {
	c, js := compileExternSource(t, `package app on shared

extern {
    func log(v: any) = { frontend: "console.log", backend("fmt"): "fmt.Println" }
}

extern {
    func chunkIt(a: []int, n: int): [][]int = {
        frontend("lodash"): "lodash.chunk",
        backend("slices"): "func(a []int64, n int64) [][]int64 { return nil }"
    }
    const lodashVersion: string = {
        frontend("lodash"): "@mod.VERSION",
        backend: "\"none\""
    }
}

func main() {
    log(chunkIt([1, 2, 3], 2))
    log(lodashVersion)
}
`)
	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("compile produced errors")
	}

	requireJS(t, js,
		[]string{`import * as __sova_mod_lodash from "lodash";`, "__sova_mod_lodash.chunk(", "= __sova_mod_lodash.VERSION"},
		[]string{"return lodash.chunk(", "@mod"})
}

func TestExternTypeConstructorEmitsHostNew(t *testing.T) {
	c, js := compileExternSource(t, `package app on frontend

extern {
    func log(v: any) = "console.log"
}

extern {
    type Date {
        new(s: string)
        func toISOString(): string
    }
}

extern "three" {
    type Vector3 {
        new(x: float, y: float, z: float)
    }
}

func main() {
    let d = new Date("2020-01-01")
    log(d.toISOString())
    let v = new Vector3(1.0, 2.0, 3.0)
    log(v)
}
`)
	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("compile produced errors")
	}

	requireJS(t, js,
		[]string{`new Date("2020-01-01")`, "new __sova_mod_three.Vector3(1"},
		nil)
}

func TestExternCalledFromFieldDefaultIsReachable(t *testing.T) {
	c, js := compileExternSource(t, `package app on frontend

extern {
    func newHandle(): any = "() => ({ tag: 'handle' })"
    func log(v: any) = "console.log"
}

type Holder {
    handle: any = newHandle()
    new() {}
}

func main() {
    let h = new Holder()
    log(h.handle)
}
`)
	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("compile produced errors")
	}

	requireJS(t, js, []string{"// Original name: newHandle", "tag: 'handle'"}, nil)
}

func TestSharedExternPerSideMappingMissingSideIsDiagnosed(t *testing.T) {
	c, _ := compileExternSource(t, `package app on shared

extern {
    func log(v: any) = { frontend: "console.log", backend("fmt"): "fmt.Println" }
}

extern {
    func onlyFrontend(a: int): int = { frontend: "(a) => a" }
}

func main() { log(onlyFrontend(1)) }
`)
	if !c.Diag.Errored() {
		t.Fatalf("expected ERR.SEM.0007 for a shared extern without a backend branch")
	}

	found := false
	for _, d := range c.Diag.Diagnostics() {
		if strings.Contains(d.Msg, "onlyFrontend") && strings.Contains(d.Msg, "both 'frontend' and 'backend'") {
			found = true
		}
	}

	if !found {
		c.Diag.Print()
		t.Fatalf("missing shared extern diagnostic")
	}
}
