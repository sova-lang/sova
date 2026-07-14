package mux

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"sync"
	"testing"
	"time"

	"sova/internal/debug/dap"
)

func TestInitializeMergesCapabilities(t *testing.T) {
	ide, out, done := runHarness(t,
		echoChild(map[string]any{
			"supportsConfigurationDoneRequest": true,
			"supportsFunctionBreakpoints":      true,
		}, nil),
		echoChild(map[string]any{
			"supportsConfigurationDoneRequest": true,
			"supportsTerminateRequest":         true,
		}, nil),
	)

	sendReq(t, ide, 1, "initialize", map[string]any{"adapterID": "sova"})

	resp := waitResponse(t, out, "initialize", 3*time.Second)
	if !resp.Success {
		t.Fatalf("initialize failed: %s", resp.Message)
	}

	body, _ := resp.Body.(map[string]any)
	if body["supportsConfigurationDoneRequest"] != true {
		t.Errorf("expected intersected cap true; got %+v", body)
	}

	if _, ok := body["supportsFunctionBreakpoints"]; ok {
		t.Errorf("cap only on frontend leaked into intersection: %+v", body)
	}

	sendReq(t, ide, 2, "disconnect", map[string]any{})
	waitResponse(t, out, "disconnect", 3*time.Second)

	closeHarness(t, ide, done)
}

func TestLaunchSplitsIntoFrontAndBack(t *testing.T) {
	var (
		mu           sync.Mutex
		frontArgs    map[string]any
		backArgs     map[string]any
	)

	ide, out, done := runHarness(t,
		inspectLaunch(&mu, &frontArgs),
		inspectLaunch(&mu, &backArgs),
	)

	sendReq(t, ide, 1, "initialize", map[string]any{})
	waitResponse(t, out, "initialize", 3*time.Second)

	sendReq(t, ide, 2, "launch", map[string]any{
		"frontend": map[string]any{"url": "http://localhost:8080/"},
		"backend":  map[string]any{"program": "/tmp/binary"},
	})

	resp := waitResponse(t, out, "launch", 3*time.Second)
	if !resp.Success {
		t.Fatalf("launch failed: %s", resp.Message)
	}

	mu.Lock()
	if frontArgs["url"] != "http://localhost:8080/" {
		t.Errorf("frontend launch args wrong: %+v", frontArgs)
	}

	if backArgs["program"] != "/tmp/binary" {
		t.Errorf("backend launch args wrong: %+v", backArgs)
	}

	mu.Unlock()

	sendReq(t, ide, 3, "disconnect", map[string]any{})
	waitResponse(t, out, "disconnect", 3*time.Second)

	closeHarness(t, ide, done)
}

func TestThreadsMergesAndNamespacesBackend(t *testing.T) {
	ide, out, done := runHarness(t,
		threadsChild([]any{
			map[string]any{"id": 1, "name": "Frontend"},
		}),
		threadsChild([]any{
			map[string]any{"id": 1, "name": "goroutine 1"},
			map[string]any{"id": 2, "name": "goroutine 2"},
		}),
	)

	sendReq(t, ide, 1, "initialize", map[string]any{})
	waitResponse(t, out, "initialize", 3*time.Second)

	sendReq(t, ide, 2, "threads", nil)

	resp := waitResponse(t, out, "threads", 3*time.Second)

	body, _ := resp.Body.(map[string]any)
	threads, _ := body["threads"].([]any)
	if len(threads) != 3 {
		t.Fatalf("want 3 threads (1 front + 2 back), got %d: %+v", len(threads), threads)
	}

	ids := map[int]string{}
	for _, t := range threads {
		tm := t.(map[string]any)
		id := 0
		switch v := tm["id"].(type) {
		case float64:
			id = int(v)
		case int:
			id = v
		}

		ids[id] = tm["name"].(string)
	}

	if _, ok := ids[1]; !ok {
		t.Errorf("no frontend thread id=1: %+v", ids)
	}

	if _, ok := ids[1+BackendThreadOffset]; !ok {
		t.Errorf("no backend thread id=%d (offset): %+v", 1+BackendThreadOffset, ids)
	}

	if _, ok := ids[2+BackendThreadOffset]; !ok {
		t.Errorf("no backend thread id=%d (offset): %+v", 2+BackendThreadOffset, ids)
	}

	sendReq(t, ide, 3, "disconnect", map[string]any{})
	waitResponse(t, out, "disconnect", 3*time.Second)

	closeHarness(t, ide, done)
}

func TestBackendStoppedEventGetsThreadOffset(t *testing.T) {
	ide, out, done := runHarness(t,
		respOnlyChild(),
		stoppedEventChild(map[string]any{
			"reason":            "breakpoint",
			"threadId":          7,
			"allThreadsStopped": true,
		}),
	)

	sendReq(t, ide, 1, "initialize", map[string]any{})
	waitResponse(t, out, "initialize", 3*time.Second)

	ev := waitEvent(t, out, "stopped", 3*time.Second)
	body, _ := ev.Body.(map[string]any)
	if tid := intAtVal(body["threadId"]); tid != 7+BackendThreadOffset {
		t.Errorf("stopped.threadId = %v; want %d (7 + offset)", body["threadId"], 7+BackendThreadOffset)
	}

	sendReq(t, ide, 2, "disconnect", map[string]any{})
	waitResponse(t, out, "disconnect", 3*time.Second)

	closeHarness(t, ide, done)
}

type harnessIDE struct {
	toMux   *io.PipeWriter
	toMuxR  *io.PipeReader
}

func closeHarness(t *testing.T, ide harnessIDE, done chan error) {
	t.Helper()
	_ = ide.toMux.Close()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("mux did not shut down")
	}
}

func runHarness(t *testing.T, front, back ChildFactory) (harnessIDE, *syncBuffer, chan error) {
	t.Helper()

	outBuf := &syncBuffer{}

	pr, pw := io.Pipe()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			Reader:   pr,
			Writer:   outBuf,
			Frontend: front,
			Backend:  back,
			Logger:   func(f string, a ...any) { t.Logf(f, a...) },
		})
	}()

	return harnessIDE{toMux: pw, toMuxR: pr}, outBuf, done
}

func echoChild(caps map[string]any, extra any) ChildFactory {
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

			respBody := any(caps)
			if req.Command != "initialize" {
				respBody = extra
			}

			resp := dap.Response{
				Seq:        req.Seq + 100,
				Type:       "response",
				RequestSeq: req.Seq,
				Success:    true,
				Command:    req.Command,
				Body:       respBody,
			}

			payload, err = json.Marshal(resp)
			if err != nil {
				continue
			}

			if err := dap.WriteMessage(w, payload); err != nil {
				return err
			}

			if req.Command == "disconnect" {
				return nil
			}
		}
	}
}

func inspectLaunch(mu *sync.Mutex, dest *map[string]any) ChildFactory {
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

			if req.Command == "launch" {
				var args map[string]any
				_ = json.Unmarshal(req.Arguments, &args)

				mu.Lock()
				*dest = args
				mu.Unlock()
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

func threadsChild(threads []any) ChildFactory {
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

			var body any
			if req.Command == "threads" {
				body = map[string]any{"threads": threads}
			}

			resp := dap.Response{Seq: req.Seq + 100, Type: "response", RequestSeq: req.Seq, Success: true, Command: req.Command, Body: body}

			payload, _ = json.Marshal(resp)
			_ = dap.WriteMessage(w, payload)

			if req.Command == "disconnect" {
				return nil
			}
		}
	}
}

func respOnlyChild() ChildFactory {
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

			resp := dap.Response{Seq: req.Seq + 100, Type: "response", RequestSeq: req.Seq, Success: true, Command: req.Command}
			payload, _ = json.Marshal(resp)
			_ = dap.WriteMessage(w, payload)

			if req.Command == "disconnect" {
				return nil
			}
		}
	}
}

func stoppedEventChild(body map[string]any) ChildFactory {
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

			resp := dap.Response{Seq: req.Seq + 100, Type: "response", RequestSeq: req.Seq, Success: true, Command: req.Command}
			payload, _ = json.Marshal(resp)
			_ = dap.WriteMessage(w, payload)

			if req.Command == "initialize" {
				ev := dap.Event{
					Message: dap.Message{Seq: req.Seq + 200, Type: "event"},
					Event:   "stopped",
					Body:    body,
				}
				payload, _ = json.Marshal(ev)
				_ = dap.WriteMessage(w, payload)
			}

			if req.Command == "disconnect" {
				return nil
			}
		}
	}
}

func sendReq(t *testing.T, ide harnessIDE, seq int, command string, args any) {
	t.Helper()

	req := map[string]any{"seq": seq, "type": "request", "command": command}
	if args != nil {
		req["arguments"] = args
	}

	payload, _ := json.Marshal(req)
	if err := dap.WriteMessage(ide.toMux, payload); err != nil {
		t.Fatalf("write %s: %v", command, err)
	}
}

func waitResponse(t *testing.T, out *syncBuffer, command string, timeout time.Duration) dap.Response {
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
			if msg["type"] == "response" && msg["command"] == command {
				var resp dap.Response
				_ = json.Unmarshal(payload, &resp)
				return resp
			}
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("timeout waiting for response %s", command)
	return dap.Response{}
}

// waitResponseSeq is waitResponse with a specific request_seq
// filter — required when the test issues multiple requests with
// the same command and the buffer holds prior responses that
// would falsely match.
func waitResponseSeq(t *testing.T, out *syncBuffer, command string, requestSeq int, timeout time.Duration) dap.Response {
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
			if msg["type"] == "response" && msg["command"] == command && intAtVal(msg["request_seq"]) == requestSeq {
				var resp dap.Response
				_ = json.Unmarshal(payload, &resp)
				return resp
			}
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("timeout waiting for response %s (request_seq=%d)", command, requestSeq)
	return dap.Response{}
}

func waitEvent(t *testing.T, out *syncBuffer, event string, timeout time.Duration) dap.Event {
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
			if msg["type"] == "event" && msg["event"] == event {
				var ev dap.Event
				_ = json.Unmarshal(payload, &ev)
				return ev
			}
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("timeout waiting for event %s", event)
	return dap.Event{}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]byte, b.buf.Len())
	copy(out, b.buf.Bytes())
	return out
}
