package golang

import (
	"strings"
	"testing"
)

func TestAddMissingImportsAddsReferencedPackage(t *testing.T) {
	src := []byte("package main\n\nfunc f(xs []string) bool { return slices.Contains(xs, \"a\") }\n")
	out := string(addMissingImports(src, map[string]string{"slices": "slices"}))
	if !strings.Contains(out, "import \"slices\"") {
		t.Fatalf("expected slices import, got:\n%s", out)
	}
	if strings.Contains(out, "var _ =") {
		t.Fatalf("unexpected keep-alive declaration:\n%s", out)
	}
}

func TestAddMissingImportsUsesAliasWhenNameDiffers(t *testing.T) {
	src := []byte("package main\n\nvar x = yaml.Marshal\n")
	out := string(addMissingImports(src, map[string]string{"gopkg.in/yaml.v3": "yaml"}))
	if !strings.Contains(out, "yaml \"gopkg.in/yaml.v3\"") {
		t.Fatalf("expected aliased import, got:\n%s", out)
	}
}

func TestAddMissingImportsKeepsExistingImport(t *testing.T) {
	src := []byte("package main\n\nimport \"slices\"\n\nvar x = slices.Contains[[]int]\n")
	out := string(addMissingImports(src, map[string]string{"slices": "slices"}))
	if strings.Count(out, "\"slices\"") != 1 {
		t.Fatalf("expected a single slices import, got:\n%s", out)
	}
}
