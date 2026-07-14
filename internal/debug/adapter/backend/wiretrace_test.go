package backend

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"sova/internal/debug/dap"
)

func TestBackendProbesWireTraceAndEmitsEventOnStopped(t *testing.T) {
	idePR, ideToAdapter := io.Pipe()
	adapterOut := &syncBuffer{}

	dlvPR, dlvSideWrite := io.Pipe()
	dlvSideBuf := &syncBuffer{}

	delve := &rwPair{r: dlvPR, w: dlvSideBuf}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			Reader: idePR,
			Writer: adapterOut,
			Delve:  delve,
			Logger: func(f string, a ...any) { t.Logf(f, a...) },
		})
	}()

	dap.WriteMessage(ideToAdapter, payload(t, map[string]any{
		"seq": 1, "type": "request", "command": "initialize",
		"arguments": map[string]any{"adapterID": "dlv"},
	}))

	dlvFrame := readFrameFrom(t, dlvSideBuf, 2*time.Second)
	_ = dlvFrame

	dap.WriteMessage(dlvSideWrite, payload(t, map[string]any{
		"seq": 100, "type": "response", "request_seq": 1,
		"success": true, "command": "initialize",
		"body": map[string]any{"supportsConfigurationDoneRequest": true},
	}))

	waitFrameFor(t, adapterOut, "initialize", 2*time.Second)

	dap.WriteMessage(dlvSideWrite, payload(t, map[string]any{
		"seq":   200,
		"type":  "event",
		"event": "stopped",
		"body": map[string]any{
			"reason":            "breakpoint",
			"threadId":          7,
			"allThreadsStopped": true,
		},
	}))

	stackReq := readFrameFrom(t, dlvSideBuf, 3*time.Second)

	var stackReqMsg map[string]any
	_ = json.Unmarshal(stackReq, &stackReqMsg)
	if stackReqMsg["command"] != "stackTrace" {
		t.Fatalf("expected internal stackTrace probe, got: %s", stackReq)
	}

	stackSeq := intAt(stackReqMsg, "seq")
	if stackSeq < probeSeqBase {
		t.Errorf("probe seq should be >= %d, got %d", probeSeqBase, stackSeq)
	}

	dap.WriteMessage(dlvSideWrite, payload(t, map[string]any{
		"seq": 300, "type": "response", "request_seq": stackSeq,
		"success": true, "command": "stackTrace",
		"body": map[string]any{
			"stackFrames": []any{
				map[string]any{"id": 1000, "name": "hello", "line": 4},
			},
		},
	}))

	evalReq := readFrameFrom(t, dlvSideBuf, 3*time.Second)

	var evalReqMsg map[string]any
	_ = json.Unmarshal(evalReq, &evalReqMsg)
	if evalReqMsg["command"] != "evaluate" {
		t.Fatalf("expected internal evaluate probe, got: %s", evalReq)
	}

	args, _ := evalReqMsg["arguments"].(map[string]any)
	if args["expression"] != "__sovaCurrentWireTrace()" {
		t.Errorf("evaluate expression = %v; want __sovaCurrentWireTrace()", args["expression"])
	}

	if intAt(args, "frameId") != 1000 {
		t.Errorf("evaluate frameId = %v; want 1000 (top frame)", args["frameId"])
	}

	evalSeq := intAt(evalReqMsg, "seq")

	dap.WriteMessage(dlvSideWrite, payload(t, map[string]any{
		"seq": 400, "type": "response", "request_seq": evalSeq,
		"success": true, "command": "evaluate",
		"body": map[string]any{
			"result": `"trace-abc-123"`,
			"type":   "string",
		},
	}))

	wireEvent := waitForSovaWireTrace(t, adapterOut, 3*time.Second)
	if wireEvent == nil {
		t.Fatal("no sova-wire-trace event emitted to IDE")
	}

	body, _ := wireEvent["body"].(map[string]any)
	if body["side"] != "backend" {
		t.Errorf("side = %v; want backend", body["side"])
	}

	if body["trace"] != "trace-abc-123" {
		t.Errorf("trace = %v; want trace-abc-123", body["trace"])
	}

	if intAt(body, "threadId") != 7 {
		t.Errorf("threadId = %v; want 7 (from stopped event)", body["threadId"])
	}

	dap.WriteMessage(ideToAdapter, payload(t, map[string]any{
		"seq": 2, "type": "request", "command": "disconnect", "arguments": map[string]any{},
	}))

	_ = readFrameFrom(t, dlvSideBuf, 2*time.Second)

	dap.WriteMessage(dlvSideWrite, payload(t, map[string]any{
		"seq": 500, "type": "response", "request_seq": 2,
		"success": true, "command": "disconnect",
	}))

	_ = ideToAdapter.Close()
	_ = dlvSideWrite.Close()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("adapter did not shut down")
	}
}

func TestBackendSkipsSovaWireTraceWhenEvaluateEmpty(t *testing.T) {
	idePR, ideToAdapter := io.Pipe()
	adapterOut := &syncBuffer{}
	dlvPR, dlvSideWrite := io.Pipe()
	dlvSideBuf := &syncBuffer{}
	delve := &rwPair{r: dlvPR, w: dlvSideBuf}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{Reader: idePR, Writer: adapterOut, Delve: delve})
	}()

	dap.WriteMessage(dlvSideWrite, payload(t, map[string]any{
		"seq": 200, "type": "event", "event": "stopped",
		"body": map[string]any{"reason": "breakpoint", "threadId": 5},
	}))

	stackReq := readFrameFrom(t, dlvSideBuf, 3*time.Second)

	var stackReqMsg map[string]any
	_ = json.Unmarshal(stackReq, &stackReqMsg)
	stackSeq := intAt(stackReqMsg, "seq")

	dap.WriteMessage(dlvSideWrite, payload(t, map[string]any{
		"seq": 300, "type": "response", "request_seq": stackSeq,
		"success": true, "command": "stackTrace",
		"body":    map[string]any{"stackFrames": []any{map[string]any{"id": 99}}},
	}))

	evalReq := readFrameFrom(t, dlvSideBuf, 3*time.Second)

	var evalReqMsg map[string]any
	_ = json.Unmarshal(evalReq, &evalReqMsg)
	evalSeq := intAt(evalReqMsg, "seq")

	dap.WriteMessage(dlvSideWrite, payload(t, map[string]any{
		"seq": 400, "type": "response", "request_seq": evalSeq,
		"success": true, "command": "evaluate",
		"body":    map[string]any{"result": `""`, "type": "string"},
	}))

	if ev := waitForSovaWireTrace(t, adapterOut, 500*time.Millisecond); ev != nil {
		t.Errorf("unexpected sova-wire-trace event when trace is empty: %+v", ev)
	}

	dap.WriteMessage(ideToAdapter, payload(t, map[string]any{
		"seq": 1, "type": "request", "command": "disconnect", "arguments": map[string]any{},
	}))
	_ = readFrameFrom(t, dlvSideBuf, 2*time.Second)
	dap.WriteMessage(dlvSideWrite, payload(t, map[string]any{
		"seq": 500, "type": "response", "request_seq": 1,
		"success": true, "command": "disconnect",
	}))

	_ = ideToAdapter.Close()
	_ = dlvSideWrite.Close()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("adapter did not shut down")
	}
}

func readFrameFrom(t *testing.T, buf *syncBuffer, timeout time.Duration) []byte {
	t.Helper()

	deadline := time.Now().Add(timeout)
	consumedAt := 0
	for time.Now().Before(deadline) {
		data := buf.Bytes()
		if len(data) > consumedAt {
			r := bufio.NewReader(bytes.NewReader(data[consumedAt:]))
			payload, err := dap.ReadMessage(r)
			if err == nil {
				buf.consume(consumedAt + (len(data) - consumedAt) - r.Buffered())
				return payload
			}
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("timeout waiting for frame")
	return nil
}

func waitFrameFor(t *testing.T, buf *syncBuffer, command string, timeout time.Duration) []byte {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		data := buf.Bytes()
		r := bufio.NewReader(bytes.NewReader(data))
		for {
			payload, err := dap.ReadMessage(r)
			if err != nil {
				break
			}

			var msg map[string]any
			_ = json.Unmarshal(payload, &msg)
			if msg["command"] == command {
				return payload
			}
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("timeout waiting for %s frame", command)
	return nil
}

func waitForSovaWireTrace(t *testing.T, buf *syncBuffer, timeout time.Duration) map[string]any {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		data := buf.Bytes()
		r := bufio.NewReader(bytes.NewReader(data))
		for {
			payload, err := dap.ReadMessage(r)
			if err != nil {
				break
			}

			var msg map[string]any
			_ = json.Unmarshal(payload, &msg)
			if msg["type"] == "event" && msg["event"] == "sova-wire-trace" {
				return msg
			}
		}

		time.Sleep(10 * time.Millisecond)
	}

	return nil
}
