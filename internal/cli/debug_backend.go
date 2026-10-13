package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"sova/internal/debug/adapter/backend"
	"sova/internal/debug/delve"
	"sova/internal/debug/mapping"
	"sova/internal/debug/sidecar"
	"sova/internal/services/pkgmgr"

	"github.com/spf13/cobra"
)

func newDebugBackendCmd() *cobra.Command {
	var (
		dlvBinary   string
		projectRoot string
		outputDir   string
		autoInstall bool
	)

	cmd := &cobra.Command{
		Use:   "backend",
		Short: "DAP adapter for the Go side of a Sova app (via dlv dap)",
		Long: `Spawns a headless dlv dap subprocess, forwards DAP frames
between the IDE (on stdio) and dlv (on a TCP loopback socket),
and rewrites setBreakpoints / stackTrace / variables / evaluate
so the IDE sees .sova sources and Sova identifiers while dlv
continues to speak Go.

Requires dlv on $PATH. Auto-install lands in a later milestone.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer cancel()

			mapper, err := loadBackendMapper(projectRoot, outputDir)
			if err != nil {
				fmt.Fprintf(os.Stderr, "sova debug backend: %v - running as pure proxy without translation\n", err)
			}

			sovaHome, err := pkgmgr.SovaHome()
			if err != nil {
				return err
			}

			resolvedDlv, err := delve.EnsureBinary(ctx, sovaHome, dlvBinary, autoInstall, os.Stderr)
			if err != nil {
				return err
			}

			client, err := delve.Spawn(ctx, delve.Options{
				Binary: resolvedDlv,
				Log:    os.Stderr,
			})
			if err != nil {
				return err
			}

			defer client.Close()

			return backend.Run(ctx, backend.Options{
				Reader: os.Stdin,
				Writer: os.Stdout,
				Delve:  client,
				Mapper: mapper,
				Logger: func(format string, a ...any) {
					fmt.Fprintf(os.Stderr, "sova debug backend: "+format+"\n", a...)
				},
			})
		},
	}

	cmd.Flags().StringVar(&dlvBinary, "dlv", "", "path to dlv binary (default: auto-discovered on PATH or $SOVA_HOME/tools)")
	cmd.Flags().StringVar(&projectRoot, "project", "", "Sova project root (default: current working directory)")
	cmd.Flags().StringVar(&outputDir, "output-dir", ".output", "output directory containing output.go + output.go.sova-debug.json, relative to --project")
	cmd.Flags().BoolVar(&autoInstall, "auto-install-dlv", false, "auto-install a pinned Delve into $SOVA_HOME/tools when no dlv is available")
	return cmd
}

func loadBackendMapper(projectRoot, outputDir string) (*mapping.GoMapper, error) {
	if projectRoot == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("resolve cwd: %w", err)
		}

		projectRoot = cwd
	}

	goFile := filepath.Join(projectRoot, outputDir, "output.go")
	if _, err := os.Stat(goFile); err != nil {
		return nil, fmt.Errorf("cannot find %s (run `sova build --with-debug-info` first): %w", goFile, err)
	}

	var doc *sidecar.Doc
	sidecarPath := filepath.Join(projectRoot, outputDir, "output.go.sova-debug.json")
	if _, err := os.Stat(sidecarPath); err == nil {
		if d, err := sidecar.ParseFile(sidecarPath); err == nil {
			doc = d
		}
	}

	return mapping.NewGo(goFile, doc)
}
