package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"sova/internal/debug/adapter/backend"
	"sova/internal/debug/delve"

	"github.com/spf13/cobra"
)

func newDebugBackendCmd() *cobra.Command {
	var (
		dlvBinary string
	)

	cmd := &cobra.Command{
		Use:   "backend",
		Short: "DAP adapter for the Go side of a Sova app (via dlv dap)",
		Long: `Spawns a headless dlv dap subprocess and forwards DAP frames
between the IDE (on stdio) and dlv (on a TCP loopback socket).
Milestone B forwards frames unchanged in both directions; later
milestones layer Sova <-> Go position and identifier translation
on top so the IDE sees .sova sources instead of output.go.

Requires dlv on $PATH. Auto-install lands in a later milestone.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer cancel()

			client, err := delve.Spawn(ctx, delve.Options{
				Binary: dlvBinary,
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
				Logger: func(format string, a ...any) {
					fmt.Fprintf(os.Stderr, "sova debug backend: "+format+"\n", a...)
				},
			})
		},
	}

	cmd.Flags().StringVar(&dlvBinary, "dlv", "", "path to dlv binary (default: auto-discovered on PATH)")
	return cmd
}
