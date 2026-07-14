package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"sova/internal/debug/mapcheck"
	"sova/internal/debug/sourcemap"

	"github.com/spf13/cobra"
)

// newDebugCmd is the cobra root for `sova debug`. It's the parent
// command every debugger-related tool hangs off:
//
//   sova debug verify-sourcemap  — Phase 0.1 diagnostic
//   sova debug frontend          — (planned, Phase 2)
//   sova debug backend           — (planned, Phase 3)
//   sova debug                   — (planned, Phase 4, unified)
//
// Runnable subcommands are added progressively as they're built.
// The parent by itself just prints help.
func newDebugCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "debug",
		Short: "Sova debugger toolchain (work in progress; see PLAN-debugger.md)",
		Long:  "Debugger toolchain root. Individual subcommands become available as phases from PLAN-debugger.md land on main.",
	}

	cmd.AddCommand(newDebugVerifySourceMapCmd())
	cmd.AddCommand(newDebugFrontendCmd())
	cmd.AddCommand(newDebugBackendCmd())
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
