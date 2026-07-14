// Package mux is Phase 4 of PLAN-debugger.md — one DAP server
// the IDE talks to, two child DAP adapters (frontend + backend)
// internally, and the routing / thread namespacing / capability
// merging that makes them look like a single debug target.
//
// The frontend adapter (internal/debug/adapter/frontend) drives
// Chromium via CDP; the backend adapter
// (internal/debug/adapter/backend) drives a Go process via dlv.
// Both already speak DAP as a peer. Mux runs both in-process
// with io.Pipe stdios, wires an IDE-facing DAP surface on top,
// and dispatches every frame to the right side.
//
// Design:
//
//   * Every request the IDE sends is inspected. Some are
//     handled by mux itself (initialize, threads, disconnect —
//     they merge across sides). Some are routed to exactly one
//     child by threadId (stackTrace, scopes, variables, etc.).
//     Some are broadcast to both children with a merged
//     response (setBreakpoints — either side may claim the
//     source).
//   * Every event or response a child emits is inspected.
//     Backend-side threadIds get +BackendThreadOffset before
//     going to the IDE so they can't collide with the
//     frontend's synthetic thread 1.
//   * Sequence numbers between mux and children are decoupled:
//     mux uses its own counter for outgoing seq to each child,
//     and remembers a table from child_seq -> ide_seq so
//     request_seq round-trips correctly.
//
// M-A ships initialize / launch / disconnect / threads with the
// merge machinery; per-side routing of thread-scoped requests
// lands in M-B.
package mux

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

// BackendThreadOffset shifts every backend-side threadId before
// mux forwards it to the IDE, so a backend goroutine numbered 1
// doesn't collide with the frontend's synthetic thread 1. Also
// used in reverse when routing IDE requests: threadId >= offset
// implies backend.
const BackendThreadOffset = 10000

// ChildFactory spawns a child DAP adapter that reads DAP frames
// off r and writes them to w. Blocks the calling goroutine until
// the child returns (typical DAP-loop shape). Errors propagate
// to mux which shuts the session down.
type ChildFactory func(ctx context.Context, r io.Reader, w io.Writer) error

// Options configures a Run. Frontend / Backend must both be set
// — mux always runs both. If a project has only one side, the
// caller should invoke sova debug frontend or sova debug backend
// directly instead.
type Options struct {
	Reader io.Reader

	Writer io.Writer

	Frontend ChildFactory

	Backend ChildFactory

	Logger func(format string, args ...any)
}

// Run drives the mux until ctx is cancelled, the IDE disconnects,
// or either child fails terminally.
func Run(ctx context.Context, opts Options) error {
	if opts.Reader == nil || opts.Writer == nil {
		return errors.New("mux: Reader and Writer are required")
	}

	if opts.Frontend == nil || opts.Backend == nil {
		return errors.New("mux: Frontend and Backend factories are required")
	}

	log := opts.Logger
	if log == nil {
		log = func(string, ...any) {}
	}

	frontRxR, frontRxW := io.Pipe()
	frontTxR, frontTxW := io.Pipe()
	backRxR, backRxW := io.Pipe()
	backTxR, backTxW := io.Pipe()

	childCtx, cancelChildren := context.WithCancel(ctx)
	defer cancelChildren()

	childErr := make(chan error, 2)

	go func() {
		err := opts.Frontend(childCtx, frontRxR, frontTxW)
		if err != nil {
			log("mux: frontend child returned: %v", err)
		}

		_ = frontTxW.Close()
		childErr <- err
	}()

	go func() {
		err := opts.Backend(childCtx, backRxR, backTxW)
		if err != nil {
			log("mux: backend child returned: %v", err)
		}

		_ = backTxW.Close()
		childErr <- err
	}()

	m := &mux{
		out:      opts.Writer,
		frontIn:  frontRxW,
		backIn:   backRxW,
		log:      log,
		pending:  map[int]*pendingIDE{},
		nextSeq:  1000,
	}

	ideCh := readFramesInto(bufio.NewReader(opts.Reader))
	frontCh := readFramesInto(bufio.NewReader(frontTxR))
	backCh := readFramesInto(bufio.NewReader(backTxR))

	err := m.loop(ctx, ideCh, frontCh, backCh, childErr)

	_ = frontRxW.Close()
	_ = backRxW.Close()

	return err
}

type mux struct {
	out io.Writer

	outMu sync.Mutex

	frontIn io.Writer
	backIn  io.Writer

	log func(string, ...any)

	seqMu   sync.Mutex
	nextSeq int

	pendingMu sync.Mutex
	pending   map[int]*pendingIDE
}

type framedMessage struct {
	payload []byte
	err     error
}

// pendingIDE tracks a merge-needing IDE request in flight to
// both children. Each of frontSeq / backSeq is the seq we sent
// to that child; when a response comes back with request_seq
// equal to one of them, we record the child's body and check
// completeness.
type pendingIDE struct {
	ideSeq     int
	command    string
	needFront  bool
	needBack   bool
	frontResp  *dap.Response
	backResp   *dap.Response
	frontSeq   int
	backSeq    int
}

func readFramesInto(r *bufio.Reader) <-chan framedMessage {
	ch := make(chan framedMessage, 16)
	go func() {
		defer close(ch)
		for {
			payload, err := dap.ReadMessage(r)
			if err != nil {
				if !errors.Is(err, io.EOF) {
					ch <- framedMessage{err: err}
				}

				return
			}

			ch <- framedMessage{payload: payload}
		}
	}()

	return ch
}

func (m *mux) loop(
	ctx context.Context,
	ideCh, frontCh, backCh <-chan framedMessage,
	childErr <-chan error,
) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-ideCh:
			if !ok {
				return nil
			}

			if msg.err != nil {
				return fmt.Errorf("ide read: %w", msg.err)
			}

			m.handleIDEFrame(msg.payload)
		case msg, ok := <-frontCh:
			if !ok {
				frontCh = nil
				if frontCh == nil && backCh == nil {
					return nil
				}

				continue
			}

			if msg.err != nil {
				m.log("mux: frontend read: %v", msg.err)
				frontCh = nil
				continue
			}

			m.handleChildFrame(msg.payload, sideFront)
		case msg, ok := <-backCh:
			if !ok {
				backCh = nil
				if frontCh == nil && backCh == nil {
					return nil
				}

				continue
			}

			if msg.err != nil {
				m.log("mux: backend read: %v", msg.err)
				backCh = nil
				continue
			}

			m.handleChildFrame(msg.payload, sideBack)
		case err := <-childErr:
			if err != nil {
				return err
			}
		}
	}
}

type side int

const (
	sideFront side = iota
	sideBack
)

func (s side) String() string {
	if s == sideFront {
		return "frontend"
	}

	return "backend"
}

func (m *mux) handleIDEFrame(payload []byte) {
	var msg map[string]any
	if err := json.Unmarshal(payload, &msg); err != nil {
		m.log("mux: bad IDE frame: %v", err)
		return
	}

	if strAt(msg, "type") != "request" {
		return
	}

	ideSeq := intAt(msg, "seq")
	command := strAt(msg, "command")
	m.log("mux: ide -> %s (seq=%d)", command, ideSeq)

	switch command {
	case "initialize":
		m.dispatchMergeBoth(ideSeq, command, payload)
	case "launch":
		m.dispatchLaunch(ideSeq, msg)
	case "disconnect":
		m.dispatchMergeBoth(ideSeq, command, payload)
	case "threads":
		m.dispatchMergeBoth(ideSeq, command, payload)
	default:
		m.dispatchBroadcast(ideSeq, command, payload)
	}
}

// dispatchMergeBoth forwards one IDE request to both children
// and waits for both responses before answering the IDE.
func (m *mux) dispatchMergeBoth(ideSeq int, command string, payload []byte) {
	frontSeq := m.takeSeq()
	backSeq := m.takeSeq()

	pending := &pendingIDE{
		ideSeq:    ideSeq,
		command:   command,
		needFront: true,
		needBack:  true,
		frontSeq:  frontSeq,
		backSeq:   backSeq,
	}

	m.pendingMu.Lock()
	m.pending[frontSeq] = pending
	m.pending[backSeq] = pending
	m.pendingMu.Unlock()

	m.writeChildReseq(m.frontIn, payload, frontSeq)
	m.writeChildReseq(m.backIn, payload, backSeq)
}

// dispatchLaunch splits launch args into { frontend: {...},
// backend: {...} } and sends each half to the corresponding
// child. Missing halves get an empty {} so the child still sees
// a launch request. Mux waits for both responses before it
// answers the IDE.
func (m *mux) dispatchLaunch(ideSeq int, msg map[string]any) {
	args, _ := msg["arguments"].(map[string]any)
	if args == nil {
		args = map[string]any{}
	}

	frontArgs, _ := args["frontend"].(map[string]any)
	backArgs, _ := args["backend"].(map[string]any)

	if frontArgs == nil {
		frontArgs = map[string]any{}
	}

	if backArgs == nil {
		backArgs = map[string]any{}
	}

	frontSeq := m.takeSeq()
	backSeq := m.takeSeq()

	pending := &pendingIDE{
		ideSeq:    ideSeq,
		command:   "launch",
		needFront: true,
		needBack:  true,
		frontSeq:  frontSeq,
		backSeq:   backSeq,
	}

	m.pendingMu.Lock()
	m.pending[frontSeq] = pending
	m.pending[backSeq] = pending
	m.pendingMu.Unlock()

	writeRequest(m.frontIn, frontSeq, "launch", frontArgs)
	writeRequest(m.backIn, backSeq, "launch", backArgs)
}

// dispatchBroadcast forwards the request to both children and
// takes the first successful response. M-B will replace the
// "broadcast" default with proper per-command routing.
func (m *mux) dispatchBroadcast(ideSeq int, command string, payload []byte) {
	frontSeq := m.takeSeq()
	backSeq := m.takeSeq()

	pending := &pendingIDE{
		ideSeq:    ideSeq,
		command:   command,
		needFront: true,
		needBack:  true,
		frontSeq:  frontSeq,
		backSeq:   backSeq,
	}

	m.pendingMu.Lock()
	m.pending[frontSeq] = pending
	m.pending[backSeq] = pending
	m.pendingMu.Unlock()

	m.writeChildReseq(m.frontIn, payload, frontSeq)
	m.writeChildReseq(m.backIn, payload, backSeq)
}

func (m *mux) handleChildFrame(payload []byte, from side) {
	var msg map[string]any
	if err := json.Unmarshal(payload, &msg); err != nil {
		m.log("mux: bad %s frame: %v", from, err)
		return
	}

	switch strAt(msg, "type") {
	case "response":
		m.handleChildResponse(msg, from, payload)
	case "event":
		m.handleChildEvent(msg, from)
	}
}

func (m *mux) handleChildResponse(msg map[string]any, from side, payload []byte) {
	reqSeq := intAt(msg, "request_seq")

	m.pendingMu.Lock()
	pending, ok := m.pending[reqSeq]
	if ok {
		delete(m.pending, reqSeq)
	}

	m.pendingMu.Unlock()

	if !ok {
		m.log("mux: dropped %s response with unknown request_seq %d", from, reqSeq)
		return
	}

	var resp dap.Response
	if err := json.Unmarshal(payload, &resp); err != nil {
		m.log("mux: bad %s response frame: %v", from, err)
		return
	}

	if from == sideFront {
		pending.frontResp = &resp
	} else {
		pending.backResp = &resp
	}

	if pending.frontResp == nil || pending.backResp == nil {
		m.pendingMu.Lock()
		other := pending.backSeq
		if from == sideBack {
			other = pending.frontSeq
		}

		m.pending[other] = pending
		m.pendingMu.Unlock()
		return
	}

	m.emitMergedResponse(pending)
}

func (m *mux) emitMergedResponse(p *pendingIDE) {
	success := true

	messages := []string{}
	if !p.frontResp.Success {
		success = false
		if p.frontResp.Message != "" {
			messages = append(messages, "frontend: "+p.frontResp.Message)
		}
	}

	if !p.backResp.Success {
		success = false
		if p.backResp.Message != "" {
			messages = append(messages, "backend: "+p.backResp.Message)
		}
	}

	msg := ""
	for i, mm := range messages {
		if i > 0 {
			msg += "; "
		}

		msg += mm
	}

	body := m.mergeBody(p.command, p.frontResp.Body, p.backResp.Body)

	resp := dap.Response{
		Seq:        m.takeSeq(),
		Type:       "response",
		RequestSeq: p.ideSeq,
		Success:    success,
		Command:    p.command,
		Message:    msg,
		Body:       body,
	}

	m.writeIDEFrame(resp)
}

func (m *mux) mergeBody(command string, frontBody, backBody any) any {
	switch command {
	case "initialize":
		front, _ := frontBody.(map[string]any)
		back, _ := backBody.(map[string]any)
		return intersectCapabilities(front, back)
	case "threads":
		front, _ := frontBody.(map[string]any)
		back, _ := backBody.(map[string]any)
		return mergeThreadsBodies(front, back)
	default:
		if frontBody != nil {
			return frontBody
		}

		return backBody
	}
}

func intersectCapabilities(front, back map[string]any) map[string]any {
	if front == nil {
		return back
	}

	if back == nil {
		return front
	}

	out := map[string]any{}
	for k, v := range front {
		if bv, ok := back[k]; ok {
			if boolsBoth(v, bv) {
				out[k] = true
				continue
			}

			out[k] = v
		}
	}

	return out
}

func boolsBoth(a, b any) bool {
	ab, aok := a.(bool)
	bb, bok := b.(bool)
	return aok && bok && ab && bb
}

func mergeThreadsBodies(front, back map[string]any) map[string]any {
	all := []any{}
	if front != nil {
		if ts, ok := front["threads"].([]any); ok {
			for _, t := range ts {
				all = append(all, prefixThreadName(t, "frontend"))
			}
		}
	}

	if back != nil {
		if ts, ok := back["threads"].([]any); ok {
			for _, t := range ts {
				bumped := bumpThreadID(t, BackendThreadOffset)
				all = append(all, prefixThreadName(bumped, "backend"))
			}
		}
	}

	return map[string]any{"threads": all}
}

func prefixThreadName(t any, prefix string) any {
	tm, ok := t.(map[string]any)
	if !ok {
		return t
	}

	if name, _ := tm["name"].(string); name != "" {
		tm["name"] = prefix + ": " + name
	} else {
		tm["name"] = prefix
	}

	return tm
}

func bumpThreadID(t any, offset int) any {
	tm, ok := t.(map[string]any)
	if !ok {
		return t
	}

	tm["id"] = intAt(tm, "id") + offset
	return tm
}

func (m *mux) handleChildEvent(msg map[string]any, from side) {
	if from == sideBack {
		bumpEventThreadID(msg, BackendThreadOffset)
	}

	msg["seq"] = m.takeSeq()
	m.writeIDEFrame(msg)
}

func bumpEventThreadID(msg map[string]any, offset int) {
	body, _ := msg["body"].(map[string]any)
	if body == nil {
		return
	}

	if _, ok := body["threadId"]; ok {
		body["threadId"] = intAt(body, "threadId") + offset
	}

	if ts, ok := body["threadIds"].([]any); ok {
		out := make([]any, 0, len(ts))
		for _, t := range ts {
			out = append(out, intAtVal(t)+offset)
		}

		body["threadIds"] = out
	}
}

func intAtVal(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}

	return 0
}

func (m *mux) writeChildReseq(w io.Writer, orig []byte, newSeq int) {
	var msg map[string]any
	if err := json.Unmarshal(orig, &msg); err != nil {
		return
	}

	msg["seq"] = newSeq

	payload, err := json.Marshal(msg)
	if err != nil {
		return
	}

	if err := dap.WriteMessage(w, payload); err != nil {
		m.log("mux: write child: %v", err)
	}
}

func writeRequest(w io.Writer, seq int, command string, args map[string]any) {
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

	_ = dap.WriteMessage(w, payload)
}

func (m *mux) writeIDEFrame(v any) {
	payload, err := json.Marshal(v)
	if err != nil {
		m.log("mux: marshal ide frame: %v", err)
		return
	}

	m.outMu.Lock()
	defer m.outMu.Unlock()

	if err := dap.WriteMessage(m.out, payload); err != nil {
		m.log("mux: write ide: %v", err)
	}
}

func (m *mux) takeSeq() int {
	m.seqMu.Lock()
	defer m.seqMu.Unlock()

	n := m.nextSeq
	m.nextSeq++
	return n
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
