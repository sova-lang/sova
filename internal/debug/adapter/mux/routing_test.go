package mux

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"sova/internal/debug/dap"
)

func TestStackTraceRoutesFrontendByThreadID(t *testing.T) {
	frontHits := &atomic.Int32{}
	backHits := &atomic.Int32{}

	ide, out, done := runHarness(t,
		recordingChild(frontHits, "stackTrace"),
		recordingChild(backHits, "stackTrace"),
	)

	sendReq(t, ide, 1, "initialize", map[string]any{})
	waitResponse(t, out, "initialize", 3*time.Second)

	sendReq(t, ide, 2, "stackTrace", map[string]any{"threadId": 1})
	waitResponse(t, out, "stackTrace", 3*time.Second)

	if frontHits.Load() != 1 {
		t.Errorf("frontend stackTrace hits = %d; want 1", frontHits.Load())
	}

	if backHits.Load() != 0 {
		t.Errorf("backend stackTrace hits = %d; want 0", backHits.Load())
	}

	sendReq(t, ide, 3, "disconnect", nil)
	waitResponse(t, out, "disconnect", 3*time.Second)
	closeHarness(t, ide, done)
}

func TestStackTraceRoutesBackendByOffsetThreadID(t *testing.T) {
	frontHits := &atomic.Int32{}
	backHits := &atomic.Int32{}

	var (
		mu             sync.Mutex
		lastBackTID    int
	)

	back := ChildFactory(func(ctx context.Context, r io.Reader, w io.Writer) error {
		reader := bufio.NewReader(r)
		for {
			payload, err := dap.ReadMessage(reader)
			if err != nil {
				return err
			}

			var req dap.Request
			if err := json.Unmarshal(payload, &req); err != nil {
				continue
			}

			if req.Command == "stackTrace" {
				backHits.Add(1)
				var args map[string]any
				_ = json.Unmarshal(req.Arguments, &args)
				mu.Lock()
				lastBackTID = intAtVal(args["threadId"])
				mu.Unlock()
			}

			resp := dap.Response{Seq: req.Seq + 100, Type: "response", RequestSeq: req.Seq, Success: true, Command: req.Command}
			payload, _ = json.Marshal(resp)
			_ = dap.WriteMessage(w, payload)

			if req.Command == "disconnect" {
				return nil
			}
		}
	})

	ide, out, done := runHarness(t,
		recordingChild(frontHits, "stackTrace"),
		back,
	)

	sendReq(t, ide, 1, "initialize", map[string]any{})
	waitResponse(t, out, "initialize", 3*time.Second)

	sendReq(t, ide, 2, "stackTrace", map[string]any{"threadId": 3 + BackendThreadOffset})
	waitResponse(t, out, "stackTrace", 3*time.Second)

	if frontHits.Load() != 0 {
		t.Errorf("frontend stackTrace hits = %d; want 0", frontHits.Load())
	}

	if backHits.Load() != 1 {
		t.Errorf("backend stackTrace hits = %d; want 1", backHits.Load())
	}

	mu.Lock()
	got := lastBackTID
	mu.Unlock()

	if got != 3 {
		t.Errorf("backend saw threadId = %d; want 3 (un-offset)", got)
	}

	sendReq(t, ide, 3, "disconnect", nil)
	waitResponse(t, out, "disconnect", 3*time.Second)
	closeHarness(t, ide, done)
}

func TestSetBreakpointsMergesBothChildrenBreakpointsArrays(t *testing.T) {
	front := ChildFactory(func(ctx context.Context, r io.Reader, w io.Writer) error {
		reader := bufio.NewReader(r)
		for {
			payload, err := dap.ReadMessage(reader)
			if err != nil {
				return err
			}

			var req dap.Request
			if err := json.Unmarshal(payload, &req); err != nil {
				continue
			}

			var body any
			if req.Command == "setBreakpoints" {
				body = map[string]any{
					"breakpoints": []any{
						map[string]any{"id": 1, "verified": true, "line": 10, "source": map[string]any{"path": "front.sova"}},
					},
				}
			}

			resp := dap.Response{Seq: req.Seq + 100, Type: "response", RequestSeq: req.Seq, Success: true, Command: req.Command, Body: body}
			payload, _ = json.Marshal(resp)
			_ = dap.WriteMessage(w, payload)

			if req.Command == "disconnect" {
				return nil
			}
		}
	})

	back := ChildFactory(func(ctx context.Context, r io.Reader, w io.Writer) error {
		reader := bufio.NewReader(r)
		for {
			payload, err := dap.ReadMessage(reader)
			if err != nil {
				return err
			}

			var req dap.Request
			if err := json.Unmarshal(payload, &req); err != nil {
				continue
			}

			var body any
			if req.Command == "setBreakpoints" {
				body = map[string]any{
					"breakpoints": []any{
						map[string]any{"id": 2, "verified": true, "line": 20, "source": map[string]any{"path": "back.sova"}},
					},
				}
			}

			resp := dap.Response{Seq: req.Seq + 100, Type: "response", RequestSeq: req.Seq, Success: true, Command: req.Command, Body: body}
			payload, _ = json.Marshal(resp)
			_ = dap.WriteMessage(w, payload)

			if req.Command == "disconnect" {
				return nil
			}
		}
	})

	ide, out, done := runHarness(t, front, back)

	sendReq(t, ide, 1, "initialize", map[string]any{})
	waitResponse(t, out, "initialize", 3*time.Second)

	sendReq(t, ide, 2, "setBreakpoints", map[string]any{
		"source":      map[string]any{"path": "some.sova"},
		"breakpoints": []any{map[string]any{"line": 10}},
	})

	resp := waitResponse(t, out, "setBreakpoints", 3*time.Second)
	body, _ := resp.Body.(map[string]any)
	bps, _ := body["breakpoints"].([]any)

	if len(bps) != 2 {
		t.Fatalf("want 2 breakpoints (union), got %d: %+v", len(bps), bps)
	}

	sendReq(t, ide, 3, "disconnect", nil)
	waitResponse(t, out, "disconnect", 3*time.Second)
	closeHarness(t, ide, done)
}

func TestContinueRoutesByThreadID(t *testing.T) {
	frontHits := &atomic.Int32{}
	backHits := &atomic.Int32{}

	ide, out, done := runHarness(t,
		recordingChild(frontHits, "continue"),
		recordingChild(backHits, "continue"),
	)

	sendReq(t, ide, 1, "initialize", map[string]any{})
	waitResponse(t, out, "initialize", 3*time.Second)

	sendReq(t, ide, 2, "continue", map[string]any{"threadId": 1})
	waitResponseSeq(t, out, "continue", 2, 3*time.Second)

	sendReq(t, ide, 3, "continue", map[string]any{"threadId": 4 + BackendThreadOffset})
	waitResponseSeq(t, out, "continue", 3, 3*time.Second)

	if frontHits.Load() != 1 {
		t.Errorf("frontend continue hits = %d; want 1", frontHits.Load())
	}

	if backHits.Load() != 1 {
		t.Errorf("backend continue hits = %d; want 1", backHits.Load())
	}

	sendReq(t, ide, 4, "disconnect", nil)
	waitResponse(t, out, "disconnect", 3*time.Second)
	closeHarness(t, ide, done)
}

func recordingChild(counter *atomic.Int32, watchCmd string) ChildFactory {
	return func(ctx context.Context, r io.Reader, w io.Writer) error {
		reader := bufio.NewReader(r)
		for {
			payload, err := dap.ReadMessage(reader)
			if err != nil {
				return err
			}

			var req dap.Request
			if err := json.Unmarshal(payload, &req); err != nil {
				continue
			}

			if req.Command == watchCmd {
				counter.Add(1)
			}

			resp := dap.Response{Seq: req.Seq + 100, Type: "response", RequestSeq: req.Seq, Success: true, Command: req.Command}
			payload, _ = json.Marshal(resp)
			_ = dap.WriteMessage(w, payload)

			if req.Command == "disconnect" {
				return nil
			}
		}
	}
}
