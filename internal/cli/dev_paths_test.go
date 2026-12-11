package cli

import (
	"path/filepath"
	"testing"
)

func TestResolveWebDirIsAbsoluteAgainstSourceDir(t *testing.T) {
	root := t.TempDir()
	cfg := BuildConfig{SourceDir: root, ServeWebDir: "web"}

	got := resolveWebDir(cfg)
	want := filepath.Join(root, "web")
	if got != want {
		t.Fatalf("resolveWebDir = %q, want %q", got, want)
	}
}

func TestResolveWebDirKeepsAbsoluteAndEmpty(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "static")
	if got := resolveWebDir(BuildConfig{SourceDir: "/elsewhere", ServeWebDir: abs}); got != abs {
		t.Fatalf("absolute web dir changed to %q", got)
	}

	if got := resolveWebDir(BuildConfig{SourceDir: "/elsewhere"}); got != "" {
		t.Fatalf("empty web dir became %q", got)
	}
}

func TestDevBundlePathFollowsOutputName(t *testing.T) {
	outputGo := filepath.Join(t.TempDir(), ".output", "spike.go")

	got := devBundlePath(outputGo)
	want := filepath.Join(filepath.Dir(outputGo), "spike.js")
	if got != want {
		t.Fatalf("devBundlePath = %q, want %q", got, want)
	}
}
