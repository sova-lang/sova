package bundler

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBundleInPlaceResolvesBareImportsFromNodePaths(t *testing.T) {
	dir := t.TempDir()
	nodeModules := filepath.Join(dir, "node_modules")
	pkgDir := filepath.Join(nodeModules, "tinypkg")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	if err := os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(`{"name":"tinypkg","main":"index.js"}`), 0o644); err != nil {
		t.Fatalf("write package.json: %v", err)
	}

	if err := os.WriteFile(filepath.Join(pkgDir, "index.js"), []byte(`exports.shout = (s) => s.toUpperCase() + "!";`), 0o644); err != nil {
		t.Fatalf("write index.js: %v", err)
	}

	outDir := filepath.Join(dir, ".output")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	entry := filepath.Join(outDir, "output.js")
	if err := os.WriteFile(entry, []byte(`import * as __sova_mod_tinypkg from "tinypkg";
console.log(__sova_mod_tinypkg.shout("hi"));
`), 0o644); err != nil {
		t.Fatalf("write entry: %v", err)
	}

	if err := BundleInPlace(entry, []string{nodeModules}); err != nil {
		t.Fatalf("bundle in place: %v", err)
	}

	data, err := os.ReadFile(entry)
	if err != nil {
		t.Fatalf("read bundled entry: %v", err)
	}

	bundled := string(data)
	if strings.Contains(bundled, `from "tinypkg"`) {
		t.Fatalf("bare import should have been resolved:\n%s", bundled)
	}

	if !strings.Contains(bundled, "toUpperCase") {
		t.Fatalf("bundled entry should inline the npm package:\n%s", bundled)
	}

	if _, err := os.Stat(entry + ".map"); err != nil {
		t.Fatalf("bundled entry should have a linked source map: %v", err)
	}
}

func TestBundlerProducesHashedEntryAndManifest(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "output.js")
	if err := os.WriteFile(entry, []byte(`export const hello = () => "world";
console.log(hello());`), 0o644); err != nil {
		t.Fatalf("write entry: %v", err)
	}

	res, err := Run(Options{
		EntryJS:   entry,
		OutputDir: dir,
		Minify:    true,
	})
	if err != nil {
		t.Fatalf("bundler: %v", err)
	}

	if res.EntryJS == "" {
		t.Fatalf("entry filename should be populated")
	}

	if !strings.HasPrefix(res.EntryJS, "runtime.") || !strings.HasSuffix(res.EntryJS, ".js") {
		t.Errorf("entry filename should be runtime.[hash].js, got %q", res.EntryJS)
	}

	entryPath := filepath.Join(res.AssetsDir, res.EntryJS)
	if info, err := os.Stat(entryPath); err != nil || info.Size() == 0 {
		t.Fatalf("entry file should exist and be non-empty at %s", entryPath)
	}

	manifestData, err := os.ReadFile(res.ManifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}

	var manifest Manifest
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		t.Fatalf("manifest json: %v", err)
	}

	if manifest.Entry != res.EntryJS {
		t.Errorf("manifest entry %q != result entry %q", manifest.Entry, res.EntryJS)
	}

	if manifest.EntryMap == "" || !strings.HasSuffix(manifest.EntryMap, ".js.map") {
		t.Errorf("manifest should contain a sourcemap path, got %q", manifest.EntryMap)
	}
}

func TestBundlerMinifiesAndDropsWhitespace(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "output.js")
	verbose := `
		const computeSomethingExpensive = (input) => {
			const intermediate = input * 2;
			const result = intermediate + 1;
			return result;
		};
		console.log(computeSomethingExpensive(21));
	`
	if err := os.WriteFile(entry, []byte(verbose), 0o644); err != nil {
		t.Fatalf("write entry: %v", err)
	}

	res, err := Run(Options{EntryJS: entry, OutputDir: dir, Minify: true})
	if err != nil {
		t.Fatalf("bundler: %v", err)
	}

	bundled, err := os.ReadFile(filepath.Join(res.AssetsDir, res.EntryJS))
	if err != nil {
		t.Fatalf("read bundled: %v", err)
	}

	bundledStr := string(bundled)
	if len(bundledStr) >= len(verbose) {
		t.Errorf("minified bundle should be smaller than source; src=%d bundle=%d", len(verbose), len(bundledStr))
	}

	if strings.Contains(bundledStr, "computeSomethingExpensive") {
		t.Errorf("minified bundle should rename or inline the identifier, got verbatim: %s", bundledStr)
	}
}

func TestBundlerErrorsSurfaceAsGoError(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "output.js")
	if err := os.WriteFile(entry, []byte(`import { missing } from "./does-not-exist";`), 0o644); err != nil {
		t.Fatalf("write entry: %v", err)
	}

	_, err := Run(Options{EntryJS: entry, OutputDir: dir, Minify: false})
	if err == nil {
		t.Fatalf("expected esbuild error for missing import, got nil")
	}

	if !strings.Contains(err.Error(), "esbuild") {
		t.Errorf("error should mention esbuild, got: %v", err)
	}
}

func TestBundleTestInPlaceProducesAClassicScriptWithGlobals(t *testing.T) {
	dir := t.TempDir()
	nodeModules := filepath.Join(dir, "node_modules")
	pkgDir := filepath.Join(nodeModules, "tinypkg")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	if err := os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(`{"name":"tinypkg","main":"index.js"}`), 0o644); err != nil {
		t.Fatalf("write package.json: %v", err)
	}

	if err := os.WriteFile(filepath.Join(pkgDir, "index.js"), []byte(`exports.shout = (s) => s.toUpperCase() + "!";`), 0o644); err != nil {
		t.Fatalf("write index.js: %v", err)
	}

	outDir := filepath.Join(dir, ".output")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	entry := filepath.Join(outDir, "output.js")
	if err := os.WriteFile(entry, []byte(`import * as __sova_mod_tinypkg from "tinypkg";
async function __sovaJSTestRun(name) { return __sova_mod_tinypkg.shout(name); }
globalThis.__sovaJSTestRun = __sovaJSTestRun;
`), 0o644); err != nil {
		t.Fatalf("write entry: %v", err)
	}

	if err := BundleTestInPlace(entry, []string{nodeModules}); err != nil {
		t.Fatalf("bundle test in place: %v", err)
	}

	data, err := os.ReadFile(entry)
	if err != nil {
		t.Fatalf("read bundled entry: %v", err)
	}

	bundled := string(data)
	for _, line := range strings.Split(bundled, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "import ") || strings.HasPrefix(trimmed, "export ") {
			t.Fatalf("test bundle must be a classic script, found module syntax %q", trimmed)
		}
	}

	if !strings.Contains(bundled, "toUpperCase") {
		t.Fatalf("test bundle should inline the npm package:\n%s", bundled)
	}

	if !strings.Contains(bundled, "globalThis.__sovaJSTestRun") {
		t.Fatalf("test bundle should keep the runner on globalThis:\n%s", bundled)
	}
}
