// Package backend hosts the DAP-to-DAP bridge that lets an IDE
// debug the Go side of a Sova program by forwarding through a
// dlv dap subprocess. This is Phase 3 of PLAN-debugger.md.
//
// Milestone B landed the pure-proxy skeleton. Milestone C layers
// Sova <-> Go translation on top:
//
//   * IDE -> dlv: setBreakpoints has its source and lines
//     rewritten so a Sova breakpoint lands at the right Go line
//     inside output.go. evaluate has its expression's leading
//     identifier demangled from Sova to Go via the sidecar.
//
//   * dlv -> IDE: setBreakpoints, stackTrace, and variables
//     responses have every Go position rewritten back to Sova
//     via the GoMapper, and every mangled variable name shown
//     as its Sova original.
//
// Frames the adapter doesn't recognise pass through byte-
// identical, so the surface stays a proxy — we intercept only
// what we translate.
package backend

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"

	"sova/internal/debug/dap"
	"sova/internal/debug/mapping"
)

// Options configures an adapter run. Reader / Writer speak DAP
// with the IDE (typically os.Stdin / os.Stdout). Delve is the
// far-side peer already connected and DAP-ready — production
// code hands in a *delve.Client; tests use an in-memory pipe so
// the adapter can be exercised without a real dlv. Mapper, when
// non-nil, enables Sova <-> Go translation; leaving it nil
// degrades cleanly to milestone B's pure-proxy behaviour.
type Options struct {
	Reader io.Reader

	Writer io.Writer

	Delve io.ReadWriter

	Mapper *mapping.GoMapper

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

	a := &adapter{
		opts:        opts,
		log:         log,
		ideReader:   bufio.NewReader(opts.Reader),
		dlvReader:   bufio.NewReader(opts.Delve),
		pendingBP:   map[int]bpContext{},
		disconnect:  make(chan struct{}),
	}

	errCh := make(chan error, 2)
	go func() { errCh <- a.ideToDelve() }()
	go func() { errCh <- a.delveToIDE() }()

	select {
	case err := <-errCh:
		return err
	case <-a.disconnect:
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

type adapter struct {
	opts Options
	log  func(string, ...any)

	ideReader *bufio.Reader
	dlvReader *bufio.Reader

	ideWriteMu sync.Mutex
	dlvWriteMu sync.Mutex

	pendingBPMu sync.Mutex
	pendingBP   map[int]bpContext

	discOnce   sync.Once
	disconnect chan struct{}
}

type bpContext struct {
	source     map[string]any
	sovaLines  []int
	sovaCols   []int
}

func (a *adapter) ideToDelve() error {
	for {
		payload, err := dap.ReadMessage(a.ideReader)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}

			return fmt.Errorf("ide read: %w", err)
		}

		payload = a.preprocessIDEFrame(payload)

		a.dlvWriteMu.Lock()
		werr := dap.WriteMessage(a.opts.Delve, payload)
		a.dlvWriteMu.Unlock()

		if werr != nil {
			return fmt.Errorf("dlv write: %w", werr)
		}

		if isDAPDisconnect(payload) {
			a.discOnce.Do(func() { close(a.disconnect) })
		}
	}
}

func (a *adapter) delveToIDE() error {
	for {
		payload, err := dap.ReadMessage(a.dlvReader)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}

			return fmt.Errorf("dlv read: %w", err)
		}

		payload = a.postprocessDelveFrame(payload)

		a.ideWriteMu.Lock()
		werr := dap.WriteMessage(a.opts.Writer, payload)
		a.ideWriteMu.Unlock()

		if werr != nil {
			return fmt.Errorf("ide write: %w", werr)
		}
	}
}

func (a *adapter) preprocessIDEFrame(payload []byte) []byte {
	if a.opts.Mapper == nil {
		return payload
	}

	var msg map[string]any
	if err := json.Unmarshal(payload, &msg); err != nil {
		return payload
	}

	if strAt(msg, "type") != "request" {
		return payload
	}

	switch strAt(msg, "command") {
	case "setBreakpoints":
		return a.rewriteSetBreakpointsRequest(payload, msg)
	case "evaluate":
		return a.rewriteEvaluateRequest(payload, msg)
	}

	return payload
}

func (a *adapter) postprocessDelveFrame(payload []byte) []byte {
	if a.opts.Mapper == nil {
		return payload
	}

	var msg map[string]any
	if err := json.Unmarshal(payload, &msg); err != nil {
		return payload
	}

	if strAt(msg, "type") != "response" {
		return payload
	}

	switch strAt(msg, "command") {
	case "setBreakpoints":
		return a.rewriteSetBreakpointsResponse(payload, msg)
	case "stackTrace":
		return a.rewriteStackTraceResponse(payload, msg)
	case "variables":
		return a.rewriteVariablesResponse(payload, msg)
	}

	return payload
}

func (a *adapter) rewriteSetBreakpointsRequest(orig []byte, msg map[string]any) []byte {
	args, ok := msg["arguments"].(map[string]any)
	if !ok {
		return orig
	}

	source, _ := args["source"].(map[string]any)
	if source == nil {
		return orig
	}

	sovaPath, _ := source["path"].(string)
	if sovaPath == "" {
		sovaPath, _ = source["name"].(string)
	}

	bps, _ := args["breakpoints"].([]any)

	sovaLines := make([]int, 0, len(bps))
	sovaCols := make([]int, 0, len(bps))
	for _, raw := range bps {
		bp, ok := raw.(map[string]any)
		if !ok {
			sovaLines = append(sovaLines, 0)
			sovaCols = append(sovaCols, 0)
			continue
		}

		line := intAt(bp, "line")
		col := intAt(bp, "column")

		sovaLines = append(sovaLines, line)
		sovaCols = append(sovaCols, col)

		if line <= 0 {
			continue
		}

		gen, ok := a.opts.Mapper.SovaToTarget(mapping.Position{File: sovaPath, Line: line, Column: max0(col - 1)})
		if !ok {
			continue
		}

		bp["line"] = gen.Line
		if col > 0 {
			bp["column"] = 1
		}
	}

	source["path"] = a.opts.Mapper.GoFile()
	source["name"] = a.opts.Mapper.TargetFileMarker()

	delete(args, "lines")

	seq := intAt(msg, "seq")
	if seq > 0 {
		a.pendingBPMu.Lock()
		a.pendingBP[seq] = bpContext{
			source:    origSource(sovaPath),
			sovaLines: sovaLines,
			sovaCols:  sovaCols,
		}

		a.pendingBPMu.Unlock()
	}

	return remarshal(orig, msg)
}

func origSource(path string) map[string]any {
	return map[string]any{"path": path, "name": filepath.Base(path)}
}

func (a *adapter) rewriteSetBreakpointsResponse(orig []byte, msg map[string]any) []byte {
	body, ok := msg["body"].(map[string]any)
	if !ok {
		return orig
	}

	bps, _ := body["breakpoints"].([]any)
	reqSeq := intAt(msg, "request_seq")

	a.pendingBPMu.Lock()
	ctx, hadCtx := a.pendingBP[reqSeq]
	delete(a.pendingBP, reqSeq)
	a.pendingBPMu.Unlock()

	for i, raw := range bps {
		bp, ok := raw.(map[string]any)
		if !ok {
			continue
		}

		if hadCtx && i < len(ctx.sovaLines) && ctx.sovaLines[i] > 0 {
			bp["line"] = ctx.sovaLines[i]
			if ctx.sovaCols[i] > 0 {
				bp["column"] = ctx.sovaCols[i]
			}

			bp["source"] = ctx.source
			continue
		}

		if src, ok := bp["source"].(map[string]any); ok {
			line := intAt(bp, "line")
			if line > 0 {
				if sova, ok := a.opts.Mapper.TargetToSova(mapping.Position{Line: line}); ok {
					src["path"] = sova.File
					src["name"] = filepath.Base(sova.File)
					bp["line"] = sova.Line
				}
			}
		}
	}

	return remarshal(orig, msg)
}

func (a *adapter) rewriteStackTraceResponse(orig []byte, msg map[string]any) []byte {
	body, ok := msg["body"].(map[string]any)
	if !ok {
		return orig
	}

	frames, _ := body["stackFrames"].([]any)
	for _, raw := range frames {
		frame, ok := raw.(map[string]any)
		if !ok {
			continue
		}

		line := intAt(frame, "line")
		if line <= 0 {
			continue
		}

		sova, ok := a.opts.Mapper.TargetToSova(mapping.Position{Line: line})
		if !ok {
			continue
		}

		frame["line"] = sova.Line
		if sova.Column > 0 {
			frame["column"] = sova.Column + 1
		}

		src, _ := frame["source"].(map[string]any)
		if src == nil {
			src = map[string]any{}
			frame["source"] = src
		}

		src["path"] = sova.File
		src["name"] = filepath.Base(sova.File)
	}

	return remarshal(orig, msg)
}

func (a *adapter) rewriteVariablesResponse(orig []byte, msg map[string]any) []byte {
	body, ok := msg["body"].(map[string]any)
	if !ok {
		return orig
	}

	vars, _ := body["variables"].([]any)
	for _, raw := range vars {
		v, ok := raw.(map[string]any)
		if !ok {
			continue
		}

		mangled, _ := v["name"].(string)
		if mangled == "" {
			continue
		}

		sym, ok := a.opts.Mapper.ResolveSym(mangled)
		if !ok {
			continue
		}

		if sym.Original != "" {
			v["name"] = sym.Original
		}

		if sym.Type != "" {
			v["type"] = sym.Type
		}

		if sym.Original != "" && v["evaluateName"] == nil {
			v["evaluateName"] = sym.Original
		}
	}

	return remarshal(orig, msg)
}

func (a *adapter) rewriteEvaluateRequest(orig []byte, msg map[string]any) []byte {
	args, ok := msg["arguments"].(map[string]any)
	if !ok {
		return orig
	}

	expr, _ := args["expression"].(string)
	if expr == "" {
		return orig
	}

	trimmed := strings.TrimSpace(expr)

	i := 0
	for i < len(trimmed) && isIdentByte(trimmed[i], i == 0) {
		i++
	}

	if i == 0 {
		return orig
	}

	head := trimmed[:i]
	rest := trimmed[i:]

	mangled, ok := a.opts.Mapper.FindMangled(head, "", 0)
	if !ok {
		return orig
	}

	args["expression"] = mangled + rest
	return remarshal(orig, msg)
}

func isIdentByte(b byte, first bool) bool {
	if b == '_' {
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

func remarshal(fallback []byte, msg map[string]any) []byte {
	out, err := json.Marshal(msg)
	if err != nil {
		return fallback
	}

	return out
}

func strAt(m map[string]any, key string) string {
	if m == nil {
		return ""
	}

	s, _ := m[key].(string)
	return s
}

func intAt(m map[string]any, key string) int {
	if m == nil {
		return 0
	}

	switch v := m[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		i, _ := v.Int64()
		return int(i)
	}

	return 0
}

func max0(n int) int {
	if n < 0 {
		return 0
	}

	return n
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
