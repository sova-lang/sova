package mux

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"sova/internal/debug/dap"
)

func TestMuxCorrelatesWireTraceFromBothSides(t *testing.T) {
	front, frontFire := wireTraceEmitter()
	back, backFire := wireTraceEmitter()

	ide, out, done := runHarness(t, front, back)

	sendReq(t, ide, 1, "initialize", map[string]any{})
	waitResponse(t, out, "initialize", 3*time.Second)

	frontFire(t, "trace-42", 1)
	backFire(t, "trace-42", 7)

	output := waitOutputEvent(t, out, "trace-42", 3*time.Second)
	if output == nil {
		t.Fatal("no correlated output event when both sides emitted the same wire trace")
	}

	line, _ := output["output"].(string)
	if !strings.Contains(line, "trace-42") {
		t.Errorf("output line missing trace id: %s", line)
	}

	if !strings.Contains(line, "thread 1 ") {
		t.Errorf("output line missing frontend thread id: %s", line)
	}

	if !strings.Contains(line, "thread 10007") {
		t.Errorf("output line missing backend thread id (7 + offset): %s", line)
	}

	if ev := drainSovaWireTraceEvents(out); ev != 0 {
		t.Errorf("mux forwarded %d sova-wire-trace events to IDE; expected 0 (mux-internal only)", ev)
	}

	sendReq(t, ide, 2, "disconnect", nil)
	waitResponse(t, out, "disconnect", 3*time.Second)
	closeHarness(t, ide, done)
}

func TestMuxOnlyAnnouncesOnceEvenWithRepeatedEvents(t *testing.T) {
	front, frontFire := wireTraceEmitter()
	back, backFire := wireTraceEmitter()

	ide, out, done := runHarness(t, front, back)

	sendReq(t, ide, 1, "initialize", map[string]any{})
	waitResponse(t, out, "initialize", 3*time.Second)

	frontFire(t, "abc", 1)
	backFire(t, "abc", 2)

	if ev := waitOutputEvent(t, out, "abc", 2*time.Second); ev == nil {
		t.Fatal("no correlated output for first pair")
	}

	backFire(t, "abc", 2)
	backFire(t, "abc", 2)
	frontFire(t, "abc", 1)

	time.Sleep(200 * time.Millisecond)

	if got := countOutputEventsFor(out, "abc"); got != 1 {
		t.Errorf("expected 1 correlated output for trace abc, got %d", got)
	}

	sendReq(t, ide, 2, "disconnect", nil)
	waitResponse(t, out, "disconnect", 3*time.Second)
	closeHarness(t, ide, done)
}

func TestMuxNoCorrelationOnlyOneSideSeen(t *testing.T) {
	front, frontFire := wireTraceEmitter()
	back, _ := wireTraceEmitter()

	ide, out, done := runHarness(t, front, back)

	sendReq(t, ide, 1, "initialize", map[string]any{})
	waitResponse(t, out, "initialize", 3*time.Second)

	frontFire(t, "only-front", 1)

	time.Sleep(200 * time.Millisecond)

	if ev := waitOutputEvent(t, out, "only-front", 200*time.Millisecond); ev != nil {
		t.Errorf("mux announced correlation for trace with only one side reporting: %+v", ev)
	}

	sendReq(t, ide, 2, "disconnect", nil)
	waitResponse(t, out, "disconnect", 3*time.Second)
	closeHarness(t, ide, done)
}

func wireTraceEmitter() (ChildFactory, func(*testing.T, string, int)) {
	inC := make(chan struct {
		trace string
		tid   int
	}, 4)

	fire := func(t *testing.T, trace string, tid int) {
		t.Helper()
		select {
		case inC <- struct {
			trace string
			tid   int
		}{trace, tid}:
		default:
			t.Fatalf("wire-trace emitter buffer full - test bug")
		}
	}

	factory := ChildFactory(func(ctx context.Context, r io.Reader, w io.Writer) error {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case req, ok := <-inC:
					if !ok {
						return
					}

					ev := map[string]any{
						"seq":   999999,
						"type":  "event",
						"event": "sova-wire-trace",
						"body": map[string]any{
							"trace":    req.trace,
							"threadId": req.tid,
						},
					}

					payload, _ := json.Marshal(ev)
					_ = dap.WriteMessage(w, payload)
				}
			}
		}()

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

			resp := dap.Response{Seq: req.Seq + 100, Type: "response", RequestSeq: req.Seq, Success: true, Command: req.Command}
			payload, _ = json.Marshal(resp)
			_ = dap.WriteMessage(w, payload)

			if req.Command == "disconnect" {
				return nil
			}
		}
	})

	return factory, fire
}

func waitOutputEvent(t *testing.T, out *syncBuffer, containsTrace string, timeout time.Duration) map[string]any {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		data := out.Bytes()
		r := bufio.NewReader(bytes.NewReader(data))
		for {
			payload, err := dap.ReadMessage(r)
			if err != nil {
				break
			}

			var msg map[string]any
			_ = json.Unmarshal(payload, &msg)
			if msg["type"] != "event" || msg["event"] != "output" {
				continue
			}

			body, _ := msg["body"].(map[string]any)
			line, _ := body["output"].(string)
			if strings.Contains(line, containsTrace) {
				return body
			}
		}

		time.Sleep(20 * time.Millisecond)
	}

	return nil
}

func countOutputEventsFor(out *syncBuffer, containsTrace string) int {
	data := out.Bytes()
	r := bufio.NewReader(bytes.NewReader(data))
	n := 0
	for {
		payload, err := dap.ReadMessage(r)
		if err != nil {
			break
		}

		var msg map[string]any
		_ = json.Unmarshal(payload, &msg)
		if msg["type"] != "event" || msg["event"] != "output" {
			continue
		}

		body, _ := msg["body"].(map[string]any)
		line, _ := body["output"].(string)
		if strings.Contains(line, containsTrace) {
			n++
		}
	}

	return n
}

func drainSovaWireTraceEvents(out *syncBuffer) int {
	data := out.Bytes()
	r := bufio.NewReader(bytes.NewReader(data))
	n := 0
	for {
		payload, err := dap.ReadMessage(r)
		if err != nil {
			break
		}

		var msg map[string]any
		_ = json.Unmarshal(payload, &msg)
		if msg["type"] == "event" && msg["event"] == "sova-wire-trace" {
			n++
		}
	}

	return n
}
