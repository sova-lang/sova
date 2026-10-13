package delve

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

const PinnedVersion = "v1.27.0"

func EnsureBinary(ctx context.Context, sovaHome, override string, allowAutoInstall bool, notice io.Writer) (string, error) {
	if override != "" {
		if _, err := os.Stat(override); err != nil {
			return "", fmt.Errorf("delve: --dlv %q: %w", override, err)
		}

		return override, nil
	}

	toolsDir := filepath.Join(sovaHome, "tools")
	binName := "dlv-" + PinnedVersion
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}

	pinnedPath := filepath.Join(toolsDir, binName)
	if _, err := os.Stat(pinnedPath); err == nil {
		return pinnedPath, nil
	}

	if p, err := exec.LookPath("dlv"); err == nil {
		return p, nil
	}

	if !allowAutoInstall {
		return "", fmt.Errorf("delve: dlv not on PATH and no cached %s (pass --dlv, install dlv manually, or re-run with --auto-install-dlv)", pinnedPath)
	}

	if notice == nil {
		notice = io.Discard
	}

	fmt.Fprintf(notice, "sova debug: installing Delve %s (one-time, ~40MB) …\n", PinnedVersion)

	if err := installPinned(ctx, toolsDir, pinnedPath); err != nil {
		return "", err
	}

	fmt.Fprintf(notice, "sova debug: installed dlv → %s\n", pinnedPath)
	return pinnedPath, nil
}

func installPinned(ctx context.Context, toolsDir, pinnedPath string) error {
	if err := os.MkdirAll(toolsDir, 0o755); err != nil {
		return fmt.Errorf("delve: mkdir %s: %w", toolsDir, err)
	}

	if _, err := exec.LookPath("go"); err != nil {
		return errors.New("delve: cannot auto-install - go toolchain not on PATH")
	}

	stageDir, err := os.MkdirTemp("", "sova-dlv-install-*")
	if err != nil {
		return fmt.Errorf("delve: mktemp: %w", err)
	}

	defer os.RemoveAll(stageDir)

	cmd := exec.CommandContext(ctx, "go", "install", "github.com/go-delve/delve/cmd/dlv@"+PinnedVersion)
	cmd.Env = append(os.Environ(), "GOBIN="+stageDir)

	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("delve: go install failed:\n%s", out.String())
	}

	src := filepath.Join(stageDir, "dlv")
	if runtime.GOOS == "windows" {
		src = filepath.Join(stageDir, "dlv.exe")
	}

	if err := moveFile(src, pinnedPath); err != nil {
		return fmt.Errorf("delve: promote binary to %s: %w", pinnedPath, err)
	}

	if err := os.Chmod(pinnedPath, 0o755); err != nil {
		return fmt.Errorf("delve: chmod %s: %w", pinnedPath, err)
	}

	return nil
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}

	in, err := os.Open(src)
	if err != nil {
		return err
	}

	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}

	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}

	return out.Close()
}
