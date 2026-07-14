// Package backend hosts the DAP-to-DAP bridge that lets an IDE
// debug the Go side of a Sova program by forwarding through a
// dlv dap subprocess. This is Phase 3 of PLAN-debugger.md.
//
// Milestone B landed the skeleton: initialize / launch /
// disconnect / setBreakpoints / stackTrace / variables all flow
// unchanged in both directions, and shutdown propagates cleanly
// when either side closes. Later milestones layer Sova <-> Go
// translation (via mapping.GoMapper) on top so the IDE sees
// .sova sources instead of output.go.
package backend

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"sova/internal/debug/dap"
)

// Options configures an adapter run. Reader / Writer speak DAP
// with the IDE (typically os.Stdin / os.Stdout). Delve is the
// far-side peer already connected and DAP-ready — production
// code hands in a *delve.Client; tests use an in-memory pipe so
// the adapter can be exercised without a real dlv.
type Options struct {
	Reader io.Reader

	Writer io.Writer

	Delve io.ReadWriter

	Logger func(format string, args ...any)
}

// Run drives the bidirectional forward until either side closes
// or ctx is cancelled. Blocks the calling goroutine. Returns
// nil on clean IDE disconnect; otherwise the first error either
// side reported.
func Run(ctx context.Context, opts Options) error {
	if opts.Reader == nil || opts.Writer == nil {
		return errors.New("backend: Reader and Writer are required")
	}

	if opts.Delve == nil {
		return errors.New("backend: Delve is required")
	}

	log := opts.Logger
	if log == nil {
		log = func(string, ...any) {}
	}

	ideReader := bufio.NewReader(opts.Reader)
	dlvReader := bufio.NewReader(opts.Delve)

	var (
		writeMu   sync.Mutex
		disconnected sync.Once
		disconnectCh = make(chan struct{})
	)

	forward := func(src *bufio.Reader, dst io.Writer, tag string, sinkMu *sync.Mutex) error {
		for {
			payload, err := dap.ReadMessage(src)
			if err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}

				return fmt.Errorf("%s: read: %w", tag, err)
			}

			log("backend: %s -> %d bytes", tag, len(payload))

			sinkMu.Lock()
			werr := dap.WriteMessage(dst, payload)
			sinkMu.Unlock()

			if werr != nil {
				return fmt.Errorf("%s: write: %w", tag, werr)
			}

			if tag == "ide->dlv" && isDAPDisconnect(payload) {
				disconnected.Do(func() { close(disconnectCh) })
			}
		}
	}

	errCh := make(chan error, 2)
	go func() { errCh <- forward(ideReader, opts.Delve, "ide->dlv", &writeMu) }()
	go func() { errCh <- forward(dlvReader, opts.Writer, "dlv->ide", &writeMu) }()

	select {
	case err := <-errCh:
		return err
	case <-disconnectCh:
		select {
		case err := <-errCh:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	case <-ctx.Done():
		return ctx.Err()
	}
}

// isDAPDisconnect returns true iff payload is a request with
// command="disconnect". Used to trigger orderly shutdown after
// the IDE asked to detach and dlv had a chance to respond.
func isDAPDisconnect(payload []byte) bool {
	var head struct {
		Type    string `json:"type"`
		Command string `json:"command"`
	}

	if err := json.Unmarshal(payload, &head); err != nil {
		return false
	}

	return head.Type == "request" && head.Command == "disconnect"
}
