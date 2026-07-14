// Package frontend hosts the DAP <-> CDP bridge that lets an
// IDE debug the browser side of a Sova program. This is Phase 2
// of PLAN-debugger.md.
//
// Milestone A landed the skeleton: initialize / launch / threads
// / disconnect route through, a real Chromium spawns, and the
// wiring is exercised end-to-end by an in-process test that
// swaps in a fake browser. Subsequent milestones layer
// breakpoints, stack frames, variables, and Sova-expression
// evaluate on top.
package frontend

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"sova/internal/debug/browser"
	"sova/internal/debug/dap"
)

// Options configures an adapter run. Reader / Writer are
// typically wired to os.Stdin / os.Stdout so the IDE can spawn
// the adapter as a stdio child; Browser is either a real rod
// browser (production) or a fake (tests). Logger, if set,
// receives adapter-side diagnostics — never bounce these back
// through Writer, which is reserved for DAP frames.
type Options struct {
	Reader io.Reader

	Writer io.Writer

	Browser browser.Browser

	Logger func(format string, args ...any)
}

// Run drives the adapter until the client disconnects, the
// reader returns EOF, or ctx is cancelled. Blocks the calling
// goroutine.
func Run(ctx context.Context, opts Options) error {
	if opts.Reader == nil || opts.Writer == nil {
		return errors.New("frontend: Reader and Writer are required")
	}

	if opts.Browser == nil {
		return errors.New("frontend: Browser is required")
	}

	a := &adapter{
		opts:    opts,
		reader:  bufio.NewReader(opts.Reader),
		out:     opts.Writer,
		nextSeq: 1,
		log:     opts.Logger,
	}
	if a.log == nil {
		a.log = func(string, ...any) {}
	}

	return a.loop(ctx)
}

type adapter struct {
	opts   Options
	reader *bufio.Reader

	outMu sync.Mutex
	out   io.Writer

	seqMu   sync.Mutex
	nextSeq int

	log func(format string, args ...any)

	launched bool
}

func (a *adapter) loop(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		raw, err := dap.ReadMessage(a.reader)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}

			return err
		}

		var head dap.Message
		if err := json.Unmarshal(raw, &head); err != nil {
			a.log("frontend: bad frame: %v", err)
			continue
		}

		if head.Type != "request" {
			a.log("frontend: dropping non-request %q", head.Type)
			continue
		}

		var req dap.Request
		if err := json.Unmarshal(raw, &req); err != nil {
			a.log("frontend: bad request frame: %v", err)
			continue
		}

		done, err := a.dispatch(ctx, &req)
		if err != nil {
			a.log("frontend: dispatch %q: %v", req.Command, err)
		}

		if done {
			return nil
		}
	}
}

func (a *adapter) dispatch(ctx context.Context, req *dap.Request) (bool, error) {
	switch req.Command {
	case "initialize":
		return false, a.handleInitialize(req)
	case "launch":
		return false, a.handleLaunch(ctx, req)
	case "configurationDone":
		return false, a.respondOK(req, nil)
	case "threads":
		return false, a.handleThreads(req)
	case "disconnect":
		return true, a.handleDisconnect(ctx, req)
	default:
		return false, a.respondError(req, "unsupported", fmt.Sprintf("command %q is not implemented yet", req.Command))
	}
}

func (a *adapter) handleInitialize(req *dap.Request) error {
	caps := dap.Capabilities{
		SupportsConfigurationDoneRequest: true,
		SupportsTerminateRequest:         true,
	}

	if err := a.respondOK(req, caps); err != nil {
		return err
	}

	return a.sendEvent("initialized", nil)
}

func (a *adapter) handleLaunch(ctx context.Context, req *dap.Request) error {
	var args dap.LaunchArguments
	if len(req.Arguments) > 0 {
		if err := json.Unmarshal(req.Arguments, &args); err != nil {
			return a.respondError(req, "invalidArgs", fmt.Sprintf("cannot decode launch arguments: %v", err))
		}
	}

	if args.URL == "" {
		return a.respondError(req, "missingURL", "launch arguments must include \"url\"")
	}

	if a.launched {
		return a.respondError(req, "alreadyLaunched", "session already launched")
	}

	if err := a.opts.Browser.Launch(ctx); err != nil {
		return a.respondError(req, "browserLaunchFailed", err.Error())
	}

	if err := a.opts.Browser.Navigate(ctx, args.URL); err != nil {
		_ = a.opts.Browser.Close(ctx)
		return a.respondError(req, "browserNavigateFailed", err.Error())
	}

	a.launched = true
	return a.respondOK(req, nil)
}

func (a *adapter) handleThreads(req *dap.Request) error {
	return a.respondOK(req, dap.ThreadsResponseBody{
		Threads: []dap.Thread{{ID: 1, Name: "Frontend"}},
	})
}

func (a *adapter) handleDisconnect(ctx context.Context, req *dap.Request) error {
	if a.launched {
		if err := a.opts.Browser.Close(ctx); err != nil {
			a.log("frontend: close browser: %v", err)
		}

		a.launched = false
	}

	if err := a.respondOK(req, nil); err != nil {
		return err
	}

	return a.sendEvent("terminated", dap.TerminatedEventBody{})
}

func (a *adapter) respondOK(req *dap.Request, body any) error {
	return a.writeResponse(req, true, "", body)
}

func (a *adapter) respondError(req *dap.Request, short, long string) error {
	if long != "" {
		_ = a.sendEvent("output", dap.OutputEventBody{Category: "stderr", Output: long + "\n"})
	}

	return a.writeResponse(req, false, short, nil)
}

func (a *adapter) writeResponse(req *dap.Request, success bool, message string, body any) error {
	resp := dap.Response{
		Seq:        a.takeSeq(),
		Type:       "response",
		RequestSeq: req.Seq,
		Success:    success,
		Command:    req.Command,
		Message:    message,
		Body:       body,
	}

	return a.writeFrame(resp)
}

func (a *adapter) sendEvent(name string, body any) error {
	ev := dap.Event{
		Message: dap.Message{Seq: a.takeSeq(), Type: "event"},
		Event:   name,
		Body:    body,
	}

	return a.writeFrame(ev)
}

func (a *adapter) writeFrame(v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}

	a.outMu.Lock()
	defer a.outMu.Unlock()
	return dap.WriteMessage(a.out, payload)
}

func (a *adapter) takeSeq() int {
	a.seqMu.Lock()
	defer a.seqMu.Unlock()
	n := a.nextSeq
	a.nextSeq++
	return n
}
