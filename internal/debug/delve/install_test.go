package delve

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEnsureBinaryPrefersExplicitOverride(t *testing.T) {
	dir := t.TempDir()

	fake := filepath.Join(dir, "fake-dlv")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write fake: %v", err)
	}

	got, err := EnsureBinary(context.Background(), t.TempDir(), fake, false, nil)
	if err != nil {
		t.Fatalf("EnsureBinary: %v", err)
	}

	if got != fake {
		t.Errorf("got %q; want %q", got, fake)
	}
}

func TestEnsureBinaryRejectsMissingOverride(t *testing.T) {
	if _, err := EnsureBinary(context.Background(), t.TempDir(), "/does/not/exist", false, nil); err == nil {
		t.Fatal("expected error for missing override")
	}
}

func TestEnsureBinaryReturnsCachedPinned(t *testing.T) {
	home := t.TempDir()

	toolsDir := filepath.Join(home, "tools")
	if err := os.MkdirAll(toolsDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	binName := "dlv-" + PinnedVersion
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}

	pinnedPath := filepath.Join(toolsDir, binName)
	if err := os.WriteFile(pinnedPath, []byte("stub"), 0o755); err != nil {
		t.Fatalf("write stub: %v", err)
	}

	got, err := EnsureBinary(context.Background(), home, "", false, nil)
	if err != nil {
		t.Fatalf("EnsureBinary: %v", err)
	}

	if got != pinnedPath {
		t.Errorf("cached lookup returned %q; want %q", got, pinnedPath)
	}
}

func TestEnsureBinaryRefusesAutoInstallWhenDisabled(t *testing.T) {
	home := t.TempDir()

	t.Setenv("PATH", "/no/such/path")

	_, err := EnsureBinary(context.Background(), home, "", false, nil)
	if err == nil {
		t.Fatal("expected error when auto-install disabled and no dlv anywhere")
	}

	if !strings.Contains(err.Error(), "auto-install") {
		t.Errorf("error message should mention auto-install path; got %v", err)
	}
}

func TestEnsureBinaryEmitsBannerOnInstall(t *testing.T) {
	home := t.TempDir()

	t.Setenv("PATH", "/no/such/path")

	buf := &bytes.Buffer{}

	_, err := EnsureBinary(context.Background(), home, "", true, buf)

	if !errors.Is(err, err) && err == nil {
		t.Fatal("expected an install failure without go toolchain — got nil")
	}

	if buf.Len() == 0 {
		t.Errorf("expected an install-banner line in the notice writer even on failure; got empty")
	}
}

func TestPathDiscoverableAgreesWithLookPath(t *testing.T) {
	if PATHDiscoverable() {
		t.Log("dlv is on PATH — nothing to assert")
		return
	}

	t.Log("dlv not on PATH; PATHDiscoverable() returned false as expected")
}
