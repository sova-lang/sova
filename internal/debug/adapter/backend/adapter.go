// Package backend hosts the DAP-to-DAP bridge that lets an IDE
// debug the Go side of a Sova program by forwarding through a
// dlv dap subprocess. This is Phase 3 of PLAN-debugger.md.
//
// Milestone B landed the pure-proxy skeleton. Milestone C layers
// the translations that actually add value on top of it — those
// that dlv itself cannot do:
//
//   * IDE -> dlv: evaluate has its expression's leading
//     identifier rewritten from Sova to the emitted Go name
//     via mapping.GoMapper.FindMangled, so 'msg.length' becomes
//     '<mangled>.length' before dlv sees it.
//
//   * dlv -> IDE: variables responses have each variable's
//     mangled name shown as its Sova original + Sova type via
//     mapping.GoMapper.ResolveSym; evaluateName gets populated
//     with the Sova identifier so watch-add round-trips.
//
// setBreakpoints and stackTrace pass through untouched: the
// Phase-1 //line pragmas already put .sova entries into DWARF,
// so dlv sets breakpoints on Sova files natively and reports
// stack frames in Sova source terms without help.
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
		opts:         opts,
		log:          log,
		ideReader:    bufio.NewReader(opts.Reader),
		dlvReader:    bufio.NewReader(opts.Delve),
		disconnect:   make(chan struct{}),
		probePending: map[int]func(payload []byte){},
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

	discOnce   sync.Once
	disconnect chan struct{}

	probeMu      sync.Mutex
	probePending map[int]func(payload []byte)
	nextProbeSeq int
}

// probeSeqBase is a large offset added to every internal probe
// sequence number so it can't collide with anything the IDE
// might use. If your IDE picks seq 900_000_000 as its own DAP
// seq you have bigger problems than this collision.
const probeSeqBase = 900_000_000

func (a *adapter) ideToDelve() error {
	for {
		payload, err := dap.ReadMessage(a.ideReader)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}

			return fmt.Errorf("ide read: %w", err)
		}

		if handled := a.maybeAnswerLocally(payload); handled {
			continue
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

		if handled := a.consumeProbeResponse(payload); handled {
			continue
		}

		payload = a.postprocessDelveFrame(payload)

		a.ideWriteMu.Lock()
		werr := dap.WriteMessage(a.opts.Writer, payload)
		a.ideWriteMu.Unlock()

		if werr != nil {
			return fmt.Errorf("ide write: %w", werr)
		}

		a.maybeKickWireTraceProbe(payload)
	}
}

// maybeAnswerLocally intercepts Sova-specific DAP requests
// that dlv doesn't understand and answers them from the adapter
// itself so the mux's broadcast+first-success routing gets a
// well-formed response from both sides instead of a dlv error.
// Returns true iff the frame was handled locally.
func (a *adapter) maybeAnswerLocally(payload []byte) bool {
	var msg map[string]any
	if err := json.Unmarshal(payload, &msg); err != nil {
		return false
	}

	if strAt(msg, "type") != "request" {
		return false
	}

	switch strAt(msg, "command") {
	case "sovaReactiveFields":
		return a.answerSovaReactiveFields(msg)
	case "sovaComposableTree":
		return a.answerLocalOK(msg, "sovaComposableTree", map[string]any{
			"tree":      nil,
			"installed": false,
			"reason":    "composable tree is a frontend concern",
		})
	}

	return false
}

func (a *adapter) answerLocalOK(msg map[string]any, command string, body any) bool {
	resp := map[string]any{
		"seq":         0,
		"type":        "response",
		"request_seq": intAt(msg, "seq"),
		"success":     true,
		"command":     command,
		"body":        body,
	}

	out, err := json.Marshal(resp)
	if err != nil {
		return true
	}

	a.ideWriteMu.Lock()
	defer a.ideWriteMu.Unlock()

	if err := dap.WriteMessage(a.opts.Writer, out); err != nil {
		a.log("backend: send %s: %v", command, err)
	}

	return true
}

func (a *adapter) answerSovaReactiveFields(msg map[string]any) bool {
	fields := []map[string]any{}
	if a.opts.Mapper != nil {
		for _, r := range a.opts.Mapper.ReactiveFields() {
			fields = append(fields, map[string]any{
				"owner":    r.Owner,
				"field":    r.Field,
				"setter":   r.Setter,
				"observer": r.Observer,
			})
		}
	}

	resp := map[string]any{
		"seq":         0,
		"type":        "response",
		"request_seq": intAt(msg, "seq"),
		"success":     true,
		"command":     "sovaReactiveFields",
		"body":        map[string]any{"fields": fields},
	}

	out, err := json.Marshal(resp)
	if err != nil {
		return true
	}

	a.ideWriteMu.Lock()
	defer a.ideWriteMu.Unlock()

	if err := dap.WriteMessage(a.opts.Writer, out); err != nil {
		a.log("backend: send sovaReactiveFields: %v", err)
	}

	return true
}

// consumeProbeResponse routes dlv responses whose request_seq
// belongs to an internal probe (>= probeSeqBase) to the
// registered callback instead of forwarding to the IDE. Returns
// true iff the frame was handled internally.
func (a *adapter) consumeProbeResponse(payload []byte) bool {
	var head struct {
		Type       string `json:"type"`
		RequestSeq int    `json:"request_seq"`
	}

	if err := json.Unmarshal(payload, &head); err != nil {
		return false
	}

	if head.Type != "response" || head.RequestSeq < probeSeqBase {
		return false
	}

	a.probeMu.Lock()
	cb, ok := a.probePending[head.RequestSeq]
	delete(a.probePending, head.RequestSeq)
	a.probeMu.Unlock()

	if !ok {
		return true
	}

	cb(payload)
	return true
}

// maybeKickWireTraceProbe watches every frame forwarded to the
// IDE for a stopped event and, when it sees one, fires an
// asynchronous stackTrace -> evaluate chain against dlv to
// resolve the current wire trace. On success, emits a custom
// 'sova-wire-trace' event to the IDE with side='backend'.
func (a *adapter) maybeKickWireTraceProbe(payload []byte) {
	var head struct {
		Type  string         `json:"type"`
		Event string         `json:"event"`
		Body  map[string]any `json:"body"`
	}

	if err := json.Unmarshal(payload, &head); err != nil {
		return
	}

	if head.Type != "event" || head.Event != "stopped" {
		return
	}

	tid := intAtValStrict(head.Body["threadId"])
	if tid == 0 {
		return
	}

	go a.probeWireTrace(tid)
}

func (a *adapter) probeWireTrace(threadID int) {
	stackSeq := a.takeProbeSeq()

	a.probeMu.Lock()
	a.probePending[stackSeq] = func(stackPayload []byte) {
		frameID, ok := extractTopFrameID(stackPayload)
		if !ok {
			return
		}

		evalSeq := a.takeProbeSeq()

		a.probeMu.Lock()
		a.probePending[evalSeq] = func(evalPayload []byte) {
			trace := extractEvaluateStringResult(evalPayload)
			if trace == "" {
				return
			}

			a.emitWireTraceEvent(trace, threadID)
		}

		a.probeMu.Unlock()

		a.sendProbeRequest(evalSeq, "evaluate", map[string]any{
			"expression": "__sovaCurrentWireTrace()",
			"frameId":    frameID,
			"context":    "watch",
		})
	}

	a.probeMu.Unlock()

	a.sendProbeRequest(stackSeq, "stackTrace", map[string]any{
		"threadId":   threadID,
		"startFrame": 0,
		"levels":     1,
	})
}

func (a *adapter) takeProbeSeq() int {
	a.probeMu.Lock()
	defer a.probeMu.Unlock()

	a.nextProbeSeq++
	return probeSeqBase + a.nextProbeSeq
}

func (a *adapter) sendProbeRequest(seq int, command string, args any) {
	req := map[string]any{
		"seq":       seq,
		"type":      "request",
		"command":   command,
		"arguments": args,
	}

	payload, err := json.Marshal(req)
	if err != nil {
		return
	}

	a.dlvWriteMu.Lock()
	defer a.dlvWriteMu.Unlock()

	_ = dap.WriteMessage(a.opts.Delve, payload)
}

func (a *adapter) emitWireTraceEvent(trace string, threadID int) {
	ev := map[string]any{
		"seq":   0,
		"type":  "event",
		"event": "sova-wire-trace",
		"body": map[string]any{
			"side":     "backend",
			"trace":    trace,
			"threadId": threadID,
		},
	}

	payload, err := json.Marshal(ev)
	if err != nil {
		return
	}

	a.ideWriteMu.Lock()
	defer a.ideWriteMu.Unlock()

	if err := dap.WriteMessage(a.opts.Writer, payload); err != nil {
		a.log("backend: send sova-wire-trace: %v", err)
	}
}

func extractTopFrameID(payload []byte) (int, bool) {
	var msg map[string]any
	if err := json.Unmarshal(payload, &msg); err != nil {
		return 0, false
	}

	body, _ := msg["body"].(map[string]any)
	frames, _ := body["stackFrames"].([]any)
	if len(frames) == 0 {
		return 0, false
	}

	top, _ := frames[0].(map[string]any)
	if top == nil {
		return 0, false
	}

	return intAt(top, "id"), true
}

func extractEvaluateStringResult(payload []byte) string {
	var msg map[string]any
	if err := json.Unmarshal(payload, &msg); err != nil {
		return ""
	}

	body, _ := msg["body"].(map[string]any)
	if body == nil {
		return ""
	}

	res, _ := body["result"].(string)
	res = strings.TrimSpace(res)

	if len(res) >= 2 && res[0] == '"' && res[len(res)-1] == '"' {
		return res[1 : len(res)-1]
	}

	return res
}

func intAtValStrict(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}

	return 0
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
	case "variables":
		return a.rewriteVariablesResponse(payload, msg)
	}

	return payload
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
