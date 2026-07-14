package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"sova/internal/debug/browser"
	"sova/internal/debug/mapping"
	"sova/internal/debug/sidecar"
	"sova/internal/debug/sourcemap"

	"github.com/spf13/cobra"
)

func newDebugReplCmd() *cobra.Command {
	var (
		url         string
		projectRoot string
		outputDir   string
		browserBin  string
		headed      bool
	)

	cmd := &cobra.Command{
		Use:   "repl",
		Short: "Interactive Sova expression REPL attached to a running app",
		Long: `Attach a Chromium instance to a running Sova app, wait for a
breakpoint (or type '.pause' to trigger one), then evaluate any
Sova expression at the paused frame. The compiler-emitted
sidecar handles identifier demangling — 'msg.length' resolves
through to the correct JS variable regardless of the emit's
mangled names.

Commands:
    .help           list REPL commands
    .pause          pause the running app in Chromium
    .continue       resume execution
    .frame          show the current top frame
    .quit / .exit   leave the REPL (browser closes)

Anything else is evaluated as a Sova expression in the top
paused frame (or in the global scope when not paused).`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if url == "" {
				return errors.New("--url is required — point the REPL at the URL your Sova app is served at")
			}

			ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer cancel()

			m, err := loadReplMapper(projectRoot, outputDir)
			if err != nil {
				fmt.Fprintf(os.Stderr, "sova debug repl: %v — Sova identifier demangling disabled\n", err)
			}

			b := browser.NewRod(browser.Options{Headless: !headed, BinaryPath: browserBin})

			if err := b.Launch(ctx); err != nil {
				return fmt.Errorf("launch chromium: %w", err)
			}

			defer b.Close(context.Background())

			if err := b.Navigate(ctx, url); err != nil {
				return fmt.Errorf("navigate %s: %w", url, err)
			}

			state := &replState{}

			b.OnPaused(func(_ context.Context, ev browser.PausedEvent) {
				state.setPaused(ev)
				fmt.Fprintln(os.Stderr, "\n(paused)")
				fmt.Fprint(os.Stderr, replPrompt)
			})

			b.OnResumed(func(_ context.Context) {
				state.setResumed()
				fmt.Fprintln(os.Stderr, "\n(running)")
				fmt.Fprint(os.Stderr, replPrompt)
			})

			if err := b.EnableDebugger(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "sova debug repl: Debugger.enable failed: %v — hover/pause may not work\n", err)
			}

			fmt.Fprintln(os.Stderr, "sova debug repl — type .help for commands, .quit to exit")
			fmt.Fprint(os.Stderr, replPrompt)

			scanner := bufio.NewScanner(os.Stdin)
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				if line == "" {
					fmt.Fprint(os.Stderr, replPrompt)
					continue
				}

				if isReplCmd, done := handleReplCommand(ctx, b, state, line); isReplCmd {
					if done {
						return nil
					}

					fmt.Fprint(os.Stderr, replPrompt)
					continue
				}

				result := evaluateReplExpression(ctx, b, m, state, line)
				fmt.Fprintln(os.Stdout, result)
				fmt.Fprint(os.Stderr, replPrompt)
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&url, "url", "", "URL the Sova app is served at (required)")
	cmd.Flags().StringVar(&projectRoot, "project", "", "Sova project root (default: cwd)")
	cmd.Flags().StringVar(&outputDir, "output-dir", ".output", "output directory containing output.js.map + output.js.sova-debug.json")
	cmd.Flags().StringVar(&browserBin, "browser", "", "path to a Chromium/Chrome binary (default: auto-detected)")
	cmd.Flags().BoolVar(&headed, "headed", true, "spawn Chromium with a visible window (default true — REPL usually wants a visible page)")
	return cmd
}

const replPrompt = "sova> "

type replState struct {
	mu       sync.Mutex
	paused   bool
	topFrame *browser.CDPFrame
}

func (s *replState) setPaused(ev browser.PausedEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.paused = true
	if len(ev.CallFrames) > 0 {
		f := ev.CallFrames[0]
		s.topFrame = &f
	}
}

func (s *replState) setResumed() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.paused = false
	s.topFrame = nil
}

func (s *replState) snapshot() (paused bool, top *browser.CDPFrame) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.topFrame == nil {
		return s.paused, nil
	}

	f := *s.topFrame
	return s.paused, &f
}

func handleReplCommand(ctx context.Context, b browser.Browser, st *replState, line string) (isReplCmd, done bool) {
	switch line {
	case ".help":
		fmt.Fprintln(os.Stderr, "  .help              this list")
		fmt.Fprintln(os.Stderr, "  .pause             pause the app in Chromium")
		fmt.Fprintln(os.Stderr, "  .continue          resume execution")
		fmt.Fprintln(os.Stderr, "  .frame             show the current top frame")
		fmt.Fprintln(os.Stderr, "  .quit | .exit      close the browser and exit")
		fmt.Fprintln(os.Stderr, "  <anything else>    evaluate as a Sova expression")
		return true, false
	case ".pause":
		if err := b.Pause(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "pause failed: %v\n", err)
		}

		return true, false
	case ".continue":
		if err := b.Resume(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "resume failed: %v\n", err)
		}

		return true, false
	case ".frame":
		_, top := st.snapshot()
		if top == nil {
			fmt.Fprintln(os.Stderr, "(no paused frame)")
		} else {
			fmt.Fprintf(os.Stderr, "%s at %s:%d\n", top.FunctionName, top.URL, top.LineNumber+1)
		}

		return true, false
	case ".quit", ".exit":
		return true, true
	}

	return false, false
}

func evaluateReplExpression(ctx context.Context, b browser.Browser, m *mapping.JSMapper, st *replState, expr string) string {
	_, top := st.snapshot()

	js := rewriteReplExpression(expr, m, top)

	var (
		ro  *browser.CDPRemoteObject
		err error
	)

	if top != nil && top.CallFrameID != "" {
		ro, err = b.EvaluateOnCallFrame(ctx, top.CallFrameID, js)
	} else {
		ro, err = b.EvaluateGlobal(ctx, js)
	}

	if err != nil {
		return "error: " + err.Error()
	}

	return renderReplValue(ro)
}

func rewriteReplExpression(expr string, m *mapping.JSMapper, top *browser.CDPFrame) string {
	if m == nil {
		return expr
	}

	trimmed := strings.TrimSpace(expr)

	i := 0
	for i < len(trimmed) && isIdentChar(trimmed[i], i == 0) {
		i++
	}

	if i == 0 {
		return expr
	}

	head := trimmed[:i]
	rest := trimmed[i:]

	file, line := "", 0
	if top != nil {
		file = top.URL
		line = top.LineNumber + 1
	}

	if mangled, ok := m.FindMangled(head, file, line); ok {
		return mangled + rest
	}

	return expr
}

func isIdentChar(b byte, first bool) bool {
	if b == '_' || b == '$' {
		return true
	}

	if b >= 'a' && b <= 'z' {
		return true
	}

	if b >= 'A' && b <= 'Z' {
		return true
	}

	if !first && b >= '0' && b <= '9' {
		return true
	}

	return false
}

func renderReplValue(ro *browser.CDPRemoteObject) string {
	if ro == nil {
		return "(nil)"
	}

	if ro.Description != "" {
		if ro.ClassName != "" && ro.Type == "object" {
			return fmt.Sprintf("%s: %s", ro.ClassName, ro.Description)
		}

		return ro.Description
	}

	if len(ro.Value) > 0 {
		return string(ro.Value)
	}

	return ro.Type
}

func loadReplMapper(projectRoot, outputDir string) (*mapping.JSMapper, error) {
	if projectRoot == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("resolve cwd: %w", err)
		}

		projectRoot = cwd
	}

	smPath := filepath.Join(projectRoot, outputDir, "output.js.map")

	var sm *sourcemap.SourceMap
	if _, err := os.Stat(smPath); err == nil {
		if parsed, err := sourcemap.ParseFile(smPath); err == nil {
			sm = parsed
		}
	}

	scPath := filepath.Join(projectRoot, outputDir, "output.js.sova-debug.json")

	var doc *sidecar.Doc
	if _, err := os.Stat(scPath); err == nil {
		if parsed, err := sidecar.ParseFile(scPath); err == nil {
			doc = parsed
		}
	}

	if sm == nil && doc == nil {
		return nil, fmt.Errorf("no source map or sidecar under %s/%s (run `sova build --with-debug-info` first)", projectRoot, outputDir)
	}

	return mapping.NewJS(sm, doc), nil
}
