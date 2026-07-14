package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"sova/internal/debug/adapter/frontend"
	"sova/internal/debug/browser"

	"github.com/spf13/cobra"
)

func newDebugFrontendCmd() *cobra.Command {
	var (
		headed     bool
		browserBin string
	)

	cmd := &cobra.Command{
		Use:   "frontend",
		Short: "DAP adapter for the frontend (browser) side of a Sova app",
		Long: `Speaks Debug Adapter Protocol on stdio and drives a Chromium
instance over CDP. Point your IDE at ` + "`sova debug frontend`" + ` as
the debug adapter, then provide a launch config with the URL the
running Sova dev server serves.

Milestone A wires: initialize, launch, threads, disconnect.
Later milestones layer breakpoints, stack frames, variables, and
Sova-expression evaluate on top.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer cancel()

			headlessDefault := !headed

			err := frontend.Run(ctx, frontend.Options{
				Reader: os.Stdin,
				Writer: os.Stdout,
				NewBrowser: func(headlessFromArgs bool) browser.Browser {
					headless := headlessDefault
					if cmd.Flags().Changed("headed") {
						headless = !headed
					} else {
						headless = headlessFromArgs
					}

					return browser.NewRod(browser.Options{
						Headless:   headless,
						BinaryPath: browserBin,
					})
				},
				Logger: func(format string, args ...any) {
					fmt.Fprintf(os.Stderr, "sova debug frontend: "+format+"\n", args...)
				},
			})
			if err != nil && ctx.Err() == nil {
				return err
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&headed, "headed", false, "spawn Chromium with a visible window (default: headless)")
	cmd.Flags().StringVar(&browserBin, "browser", "", "path to a Chromium/Chrome binary (default: auto-detected)")
	return cmd
}
