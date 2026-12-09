package compiler

import (
	"os"
	"path/filepath"
	"testing"
)

func compileBackendWithoutWires(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()

	c := New()
	c.SetBuildConfig("build_config", rawWireTestConfig{src: dir})
	addGlobalsSource(t, c)
	c.AddSource("app.sova", src)

	if err := c.Compile(); err != nil {
		c.Diag.Print()
		t.Fatalf("compile: %v", err)
	}

	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("compile produced errors")
	}

	out, err := os.ReadFile(filepath.Join(dir, ".output", "output.go"))
	if err != nil {
		t.Fatalf("read emitted go: %v", err)
	}

	return string(out)
}
