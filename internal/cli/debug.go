package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"sova/internal/debug/adapter/backend"
	"sova/internal/debug/adapter/frontend"
	"sova/internal/debug/adapter/mux"
	"sova/internal/debug/browser"
	"sova/internal/debug/delve"
	"sova/internal/debug/mapcheck"
	"sova/internal/debug/sourcemap"
	"sova/internal/services/pkgmgr"

	"github.com/spf13/cobra"
)

// newDebugCmd is the cobra root for `sova debug`. Invoked without
// a subcommand it runs the Phase 4 unified adapter — one DAP
// server for the IDE, both frontend + backend children under it.
// Subcommands:
//
//   sova debug frontend          — Phase 2: browser-only DAP adapter
//   sova debug backend           — Phase 3: Go-side DAP adapter (dlv)
//   sova debug verify-sourcemap  — Phase 0.1 diagnostic
func newDebugCmd() *cobra.Command {
	var (
		projectRoot string
		outputDir   string
		dlvBinary   string
		autoInstall bool
		browserBin  string
		headed      bool
	)

	cmd := &cobra.Command{
		Use:   "debug",
		Short: "Unified DAP adapter — one debug session across frontend + backend",
		Long: `Runs the frontend + backend DAP adapters in-process and
multiplexes them into a single DAP surface on stdio. Point your
IDE at ` + "`sova debug`" + ` and hit F5 — one debug session sees Sova
breakpoints, Sova stack frames, and Sova values on both sides
at once.

Launch args:
  {
    "frontend": { "url": "http://localhost:8080/", ... },
    "backend":  { "mode": "exec", "program": "./dist/output", ... }
  }

Individual sides remain available as subcommands (` + "`sova debug frontend`" + `
/ ` + "`sova debug backend`" + `) for IDEs / harnesses that want to open a
single-side session.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer cancel()

			log := func(format string, args ...any) {
				fmt.Fprintf(os.Stderr, "sova debug: "+format+"\n", args...)
			}

			frontendFactory := func(cctx context.Context, r io.Reader, w io.Writer) error {
				return frontend.Run(cctx, frontend.Options{
					Reader: r,
					Writer: w,
					NewBrowser: func(headlessFromArgs bool) browser.Browser {
						headless := !headed
						if !cmd.Flags().Changed("headed") {
							headless = headlessFromArgs
						}

						return browser.NewRod(browser.Options{Headless: headless, BinaryPath: browserBin})
					},
					Logger: func(f string, a ...any) { log("frontend: "+f, a...) },
				})
			}

			backendFactory := func(cctx context.Context, r io.Reader, w io.Writer) error {
				mapper, err := loadBackendMapper(projectRoot, outputDir)
				if err != nil {
					log("%v — backend running as pure proxy", err)
				}

				sovaHome, err := pkgmgr.SovaHome()
				if err != nil {
					return err
				}

				resolvedDlv, err := delve.EnsureBinary(cctx, sovaHome, dlvBinary, autoInstall, os.Stderr)
				if err != nil {
					return err
				}

				client, err := delve.Spawn(cctx, delve.Options{Binary: resolvedDlv, Log: os.Stderr})
				if err != nil {
					return err
				}

				defer client.Close()

				return backend.Run(cctx, backend.Options{
					Reader: r,
					Writer: w,
					Delve:  client,
					Mapper: mapper,
					Logger: func(f string, a ...any) { log("backend: "+f, a...) },
				})
			}

			return mux.Run(ctx, mux.Options{
				Reader:   os.Stdin,
				Writer:   os.Stdout,
				Frontend: frontendFactory,
				Backend:  backendFactory,
				Logger:   log,
			})
		},
	}

	cmd.Flags().StringVar(&projectRoot, "project", "", "Sova project root (default: current working directory)")
	cmd.Flags().StringVar(&outputDir, "output-dir", ".output", "output directory containing output.go + output.go.sova-debug.json, relative to --project")
	cmd.Flags().StringVar(&dlvBinary, "dlv", "", "path to dlv binary (default: PATH or $SOVA_HOME/tools)")
	cmd.Flags().BoolVar(&autoInstall, "auto-install-dlv", false, "auto-install a pinned Delve into $SOVA_HOME/tools when no dlv is available")
	cmd.Flags().StringVar(&browserBin, "browser", "", "path to a Chromium/Chrome binary (default: auto-detected)")
	cmd.Flags().BoolVar(&headed, "headed", false, "spawn Chromium with a visible window (default: headless)")

	cmd.AddCommand(newDebugVerifySourceMapCmd())
	cmd.AddCommand(newDebugFrontendCmd())
	cmd.AddCommand(newDebugBackendCmd())
	cmd.AddCommand(newDebugReplCmd())
	return cmd
}

func newDebugVerifySourceMapCmd() *cobra.Command {
	var (
		samples int
		seed    uint64
	)

	cmd := &cobra.Command{
		Use:   "verify-sourcemap <path>",
		Short: "Round-trip a source map to see how much of it a debugger can consume",
		Long: `Reads a Source Map v3 file, samples source positions across
every input listed in the map's sources, and probes each position
in both directions:

  Sova position ─ forward → generated position ─ reverse → Sova position

Reports coverage per source, plus a handful of examples where the
round-trip drifted. A perfectly-covered map round-trips every
sample; anything less tells us what Phase 0.2 needs to widen.

<path> is either the .map file directly, or a project root where
we look for output.js.map / .output/output.js.map / dist/.../map.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mapPath, err := resolveMapPath(args[0])
			if err != nil {
				return err
			}

			sm, err := sourcemap.ParseFile(mapPath)
			if err != nil {
				return err
			}

			v := mapcheck.New(sm, mapcheck.Options{
				SamplesPerFile: samples,
				Seed:           seed,
			})

			report := v.Run()

			fmt.Fprintf(cmd.OutOrStdout(), "reading %s\n\n", mapPath)
			fmt.Fprint(cmd.OutOrStdout(), report.Format())
			return nil
		},
	}

	cmd.Flags().IntVar(&samples, "samples", 50, "positions to draw per source file")
	cmd.Flags().Uint64Var(&seed, "seed", 0, "sampling seed (0 = deterministic default)")
	return cmd
}

// resolveMapPath accepts a direct path to a .map file or a project
// root and returns the canonical .map path. Search order matches
// what `sova build` produces.
func resolveMapPath(arg string) (string, error) {
	info, err := os.Stat(arg)
	if err != nil {
		return "", fmt.Errorf("verify-sourcemap: cannot open %q: %w", arg, err)
	}

	if !info.IsDir() {
		return arg, nil
	}

	candidates := []string{
		filepath.Join(arg, "output.js.map"),
		filepath.Join(arg, ".output", "output.js.map"),
		filepath.Join(arg, "dist", "output.js.map"),
	}

	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}

	return "", fmt.Errorf("verify-sourcemap: no source map found under %q (looked for %v)", arg, candidates)
}
