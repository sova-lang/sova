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
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"sova/internal/debug/browser"
	"sova/internal/debug/dap"
	"sova/internal/debug/sourcemap"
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
		opts:       opts,
		reader:     bufio.NewReader(opts.Reader),
		out:        opts.Writer,
		nextSeq:    1,
		log:        opts.Logger,
		bpBySource: map[string][]string{},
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

	sm             *sourcemap.SourceMap
	smIndex        *sourcemap.Index
	scriptURLRegex string

	bpMu       sync.Mutex
	bpBySource map[string][]string

	pausedMu    sync.Mutex
	pausedFrames []frameEntry
	nextFrameID  int
}

type frameEntry struct {
	id             int
	functionName   string
	file           string
	line           int
	column         int
	cdpCallFrameID string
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
	case "setBreakpoints":
		return false, a.handleSetBreakpoints(ctx, req)
	case "stackTrace":
		return false, a.handleStackTrace(req)
	case "continue":
		return false, a.handleContinue(ctx, req)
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

	if err := a.loadSourceMap(args); err != nil {
		return a.respondError(req, "sourceMapLoad", err.Error())
	}

	if err := a.opts.Browser.Launch(ctx); err != nil {
		return a.respondError(req, "browserLaunchFailed", err.Error())
	}

	if err := a.opts.Browser.Navigate(ctx, args.URL); err != nil {
		_ = a.opts.Browser.Close(ctx)
		return a.respondError(req, "browserNavigateFailed", err.Error())
	}

	a.opts.Browser.OnPaused(a.onPaused)
	a.opts.Browser.OnResumed(a.onResumed)

	if err := a.opts.Browser.EnableDebugger(ctx); err != nil {
		a.log("frontend: Debugger.enable failed: %v", err)
	}

	a.launched = true
	return a.respondOK(req, nil)
}

func (a *adapter) onPaused(ctx context.Context, ev browser.PausedEvent) {
	frames := make([]frameEntry, 0, len(ev.CallFrames))
	for _, f := range ev.CallFrames {
		fe := frameEntry{
			functionName:   f.FunctionName,
			file:           f.URL,
			line:           f.LineNumber + 1,
			column:         f.ColumnNumber + 1,
			cdpCallFrameID: f.CallFrameID,
		}

		if a.smIndex != nil {
			if sova, ok := a.smIndex.OriginalPositionFor(sourcemap.Position{
				Line:   f.LineNumber + 1,
				Column: f.ColumnNumber,
			}); ok {
				fe.file = sova.File
				fe.line = sova.Line
				fe.column = sova.Column + 1
			}
		}

		frames = append(frames, fe)
	}

	a.pausedMu.Lock()
	for i := range frames {
		a.nextFrameID++
		frames[i].id = a.nextFrameID
	}

	a.pausedFrames = frames
	a.pausedMu.Unlock()

	body := dap.StoppedEventBody{
		Reason:            dapStopReason(ev.Reason),
		ThreadID:          1,
		AllThreadsStopped: true,
	}

	if err := a.sendEvent("stopped", body); err != nil {
		a.log("frontend: send stopped: %v", err)
	}
}

func (a *adapter) onResumed(ctx context.Context) {
	a.pausedMu.Lock()
	a.pausedFrames = nil
	a.pausedMu.Unlock()

	if err := a.sendEvent("continued", dap.ContinuedEventBody{ThreadID: 1, AllThreadsContinued: true}); err != nil {
		a.log("frontend: send continued: %v", err)
	}
}

func dapStopReason(cdp string) string {
	switch cdp {
	case "":
		return "breakpoint"
	case "other", "assert", "OOM":
		return "exception"
	case "step", "stepInto", "stepOver", "stepOut":
		return "step"
	case "instrumentation", "ambiguous":
		return "breakpoint"
	default:
		return cdp
	}
}

func (a *adapter) handleStackTrace(req *dap.Request) error {
	var args dap.StackTraceArguments
	if len(req.Arguments) > 0 {
		if err := json.Unmarshal(req.Arguments, &args); err != nil {
			return a.respondError(req, "invalidArgs", err.Error())
		}
	}

	a.pausedMu.Lock()
	frames := append([]frameEntry(nil), a.pausedFrames...)
	a.pausedMu.Unlock()

	start := args.StartFrame
	if start < 0 {
		start = 0
	}

	if start > len(frames) {
		start = len(frames)
	}

	end := len(frames)
	if args.Levels > 0 && start+args.Levels < end {
		end = start + args.Levels
	}

	out := make([]dap.StackFrame, 0, end-start)
	for _, fe := range frames[start:end] {
		out = append(out, dap.StackFrame{
			ID:     fe.id,
			Name:   frameName(fe.functionName),
			Source: &dap.Source{Name: filepath.Base(fe.file), Path: fe.file},
			Line:   fe.line,
			Column: fe.column,
		})
	}

	return a.respondOK(req, dap.StackTraceResponseBody{
		StackFrames: out,
		TotalFrames: len(frames),
	})
}

func frameName(cdp string) string {
	if cdp == "" {
		return "(anonymous)"
	}

	return cdp
}

func (a *adapter) handleContinue(ctx context.Context, req *dap.Request) error {
	if a.launched {
		if err := a.opts.Browser.Resume(ctx); err != nil {
			return a.respondError(req, "resumeFailed", err.Error())
		}
	}

	a.pausedMu.Lock()
	a.pausedFrames = nil
	a.pausedMu.Unlock()

	return a.respondOK(req, dap.ContinueResponseBody{AllThreadsContinued: true})
}

func (a *adapter) loadSourceMap(args dap.LaunchArguments) error {
	path := args.SourceMap
	if path == "" && args.ProjectRoot != "" {
		path = filepath.Join(args.ProjectRoot, ".output", "output.js.map")
	}

	if path == "" {
		return nil
	}

	sm, err := sourcemap.ParseFile(path)
	if err != nil {
		return fmt.Errorf("load %s: %w", path, err)
	}

	a.sm = sm
	a.smIndex = sourcemap.NewIndex(sm)

	fileMarker := sm.File
	if fileMarker == "" {
		fileMarker = filepath.Base(strings.TrimSuffix(path, ".map"))
	}

	a.scriptURLRegex = ".*" + regexp.QuoteMeta(fileMarker) + `(\?.*)?$`
	a.log("frontend: source map loaded (%s, %d sources)", path, len(sm.Sources))
	return nil
}

func (a *adapter) handleSetBreakpoints(ctx context.Context, req *dap.Request) error {
	var args dap.SetBreakpointsArguments
	if len(req.Arguments) > 0 {
		if err := json.Unmarshal(req.Arguments, &args); err != nil {
			return a.respondError(req, "invalidArgs", err.Error())
		}
	}

	if a.smIndex == nil {
		out := make([]dap.Breakpoint, len(args.Breakpoints))
		for i, bp := range args.Breakpoints {
			out[i] = dap.Breakpoint{Verified: false, Line: bp.Line, Message: "no source map loaded"}
		}

		return a.respondOK(req, dap.SetBreakpointsResponseBody{Breakpoints: out})
	}

	if !a.launched {
		out := make([]dap.Breakpoint, len(args.Breakpoints))
		for i, bp := range args.Breakpoints {
			out[i] = dap.Breakpoint{Verified: false, Line: bp.Line, Message: "session not launched"}
		}

		return a.respondOK(req, dap.SetBreakpointsResponseBody{Breakpoints: out})
	}

	sourceKey := args.Source.Path
	if sourceKey == "" {
		sourceKey = args.Source.Name
	}

	a.bpMu.Lock()
	if old := a.bpBySource[sourceKey]; len(old) > 0 {
		for _, id := range old {
			if err := a.opts.Browser.RemoveBreakpoint(ctx, id); err != nil {
				a.log("frontend: RemoveBreakpoint %s: %v", id, err)
			}
		}

		delete(a.bpBySource, sourceKey)
	}

	a.bpMu.Unlock()

	resolved := a.resolveSource(sourceKey)

	body := dap.SetBreakpointsResponseBody{Breakpoints: make([]dap.Breakpoint, 0, len(args.Breakpoints))}
	ids := make([]string, 0, len(args.Breakpoints))
	for _, bp := range args.Breakpoints {
		if resolved == "" {
			body.Breakpoints = append(body.Breakpoints, dap.Breakpoint{
				Verified: false, Line: bp.Line,
				Message: fmt.Sprintf("source %q not in source map", sourceKey),
			})

			continue
		}

		col := bp.Column - 1
		if col < 0 {
			col = 0
		}

		gen, ok := a.smIndex.GeneratedPositionFor(sourcemap.Position{
			File:   resolved,
			Line:   bp.Line,
			Column: col,
		})
		if !ok {
			body.Breakpoints = append(body.Breakpoints, dap.Breakpoint{
				Verified: false, Line: bp.Line,
				Message: "no mapping for this position",
			})

			continue
		}

		handle, err := a.opts.Browser.SetBreakpointByURL(ctx, browser.BreakpointSpec{
			URLRegex:     a.scriptURLRegex,
			LineNumber:   gen.Line - 1,
			ColumnNumber: gen.Column,
			Condition:    bp.Condition,
		})
		if err != nil {
			body.Breakpoints = append(body.Breakpoints, dap.Breakpoint{
				Verified: false, Line: bp.Line, Message: err.Error(),
			})

			continue
		}

		ids = append(ids, handle.ID)

		body.Breakpoints = append(body.Breakpoints, dap.Breakpoint{
			Verified: true,
			Line:     bp.Line,
			Column:   bp.Column,
		})
	}

	if len(ids) > 0 {
		a.bpMu.Lock()
		a.bpBySource[sourceKey] = ids
		a.bpMu.Unlock()
	}

	return a.respondOK(req, body)
}

func (a *adapter) resolveSource(path string) string {
	if a.sm == nil || path == "" {
		return ""
	}

	for _, s := range a.sm.Sources {
		if s == path {
			return s
		}
	}

	clean := filepath.Clean(path)
	for _, s := range a.sm.Sources {
		sc := filepath.Clean(s)
		if strings.HasSuffix(clean, sc) || strings.HasSuffix(sc, clean) {
			return s
		}
	}

	base := filepath.Base(path)
	for _, s := range a.sm.Sources {
		if filepath.Base(s) == base {
			return s
		}
	}

	return ""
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
