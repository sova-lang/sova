package cli

import (
	"os"
	"path/filepath"
	"testing"

	"sova/internal/services/pkgmgr"

	"github.com/dop251/goja"
)

func TestHandwrittenNPMDepsAreInstalledWithoutBindings(t *testing.T) {
	handwritten := false
	deps := map[string]pkgmgr.NPMDepSpec{
		"generated": {Version: "^1.0"},
		"editor":    {Version: "^3.0", Package: "@scope/editor", Bindings: &handwritten},
	}

	bound := boundNPMDeps(deps)
	if _, ok := bound["generated"]; !ok {
		t.Fatalf("a dependency without the bindings key keeps its generated bindings")
	}

	if _, ok := bound["editor"]; ok {
		t.Fatalf("a dependency with bindings = false must not get generated bindings")
	}

	if len(deps) != 2 {
		t.Fatalf("both dependencies stay in the install set, got %d", len(deps))
	}
}

func TestSwitchingToHandwrittenBindingsChangesTheCacheKey(t *testing.T) {
	handwritten := false
	generated := map[string]pkgmgr.NPMDepSpec{"editor": {Version: "^3.0"}}
	manual := map[string]pkgmgr.NPMDepSpec{"editor": {Version: "^3.0", Bindings: &handwritten}}

	if computeNPMCacheKey(generated) == computeNPMCacheKey(manual) {
		t.Fatalf("the cache key must change when a dependency stops generating bindings")
	}
}

func TestStaleGeneratedBindingsAreRemoved(t *testing.T) {
	bindingsRoot := filepath.Join(t.TempDir(), "bindings")
	for _, alias := range []string{"generated", "editor"} {
		dir := filepath.Join(bindingsRoot, alias)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}

		if err := os.WriteFile(filepath.Join(dir, alias+".sova"), []byte("package "+alias+" on frontend\n"), 0o644); err != nil {
			t.Fatalf("write binding: %v", err)
		}
	}

	bound := map[string]pkgmgr.NPMDepSpec{"generated": {Version: "^1.0"}}
	if err := removeStaleBindings(bindingsRoot, bound); err != nil {
		t.Fatalf("remove stale bindings: %v", err)
	}

	if _, err := os.Stat(filepath.Join(bindingsRoot, "generated", "generated.sova")); err != nil {
		t.Fatalf("bindings of a bound dependency must stay: %v", err)
	}

	if _, err := os.Stat(filepath.Join(bindingsRoot, "editor")); !os.IsNotExist(err) {
		t.Fatalf("bindings of a handwritten dependency must be removed, stat error: %v", err)
	}
}

func TestLazyModuleImportsLoadPackagesOnFirstUse(t *testing.T) {
	dir := t.TempDir()
	nodeModules := filepath.Join(dir, "node_modules")
	packages := map[string]string{
		"tinypkg":    `exports.shout = (s) => s.toUpperCase() + "!";`,
		"domonly":    `document.title = "needs a page"; exports.render = () => "rendered";`,
		"defaultpkg": `module.exports = function greet(name) { return "hello " + name; };`,
	}

	for name, body := range packages {
		pkgDir := filepath.Join(nodeModules, name)
		if err := os.MkdirAll(pkgDir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}

		if err := os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(`{"name":"`+name+`","main":"index.js"}`), 0o644); err != nil {
			t.Fatalf("write package.json: %v", err)
		}

		if err := os.WriteFile(filepath.Join(pkgDir, "index.js"), []byte(body), 0o644); err != nil {
			t.Fatalf("write index.js: %v", err)
		}
	}

	outDir := filepath.Join(dir, ".output")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	emitted := `import * as __sova_mod_tinypkg from "tinypkg";
import * as __sova_mod_domonly from "domonly";
import __sova_mod_defaultpkg from "defaultpkg";
globalThis.__shout = () => __sova_mod_tinypkg.shout("hi");
globalThis.__greet = () => __sova_mod_defaultpkg("sova");
globalThis.__render = () => __sova_mod_domonly.render();
`
	if err := os.WriteFile(filepath.Join(outDir, "output.js"), []byte(emitted), 0o644); err != nil {
		t.Fatalf("write entry: %v", err)
	}

	cfg := BuildConfig{OutputDir: outDir, OutputName: "output"}
	if err := bundleNPMTestImports(cfg, &NPMResult{NodeModulesPath: nodeModules}, true); err != nil {
		t.Fatalf("bundle: %v", err)
	}

	bundled, err := os.ReadFile(filepath.Join(outDir, "output.js"))
	if err != nil {
		t.Fatalf("read bundle: %v", err)
	}

	rt := goja.New()
	if _, err := rt.RunString(string(bundled)); err != nil {
		t.Fatalf("a package that needs a page must not break loading the bundle: %v", err)
	}

	shout, err := rt.RunString(`__shout()`)
	if err != nil || shout.String() != "HI!" {
		t.Fatalf("namespace import: got %v, error %v", shout, err)
	}

	greet, err := rt.RunString(`__greet()`)
	if err != nil || greet.String() != "hello sova" {
		t.Fatalf("default import: got %v, error %v", greet, err)
	}

	if _, err := rt.RunString(`__render()`); err == nil {
		t.Fatalf("using the package that needs a page must fail when it is touched")
	}
}
